package common

import (
	"errors"
	"fmt"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// ToolHistoryRepairAlgorithm identifies the drop-only repair semantics. Bump it
// whenever the pairing rules change so log readers can tell which version
// produced a row.
const ToolHistoryRepairAlgorithm = 1

// ToolHistoryRepairStats is the per-attempt audit of the tool-history repair.
// Only counts and status are recorded; dropped content is never echoed.
type ToolHistoryRepairStats struct {
	Algorithm           int    `json:"algorithm"`
	Entry               string `json:"entry,omitempty"`
	Status              string `json:"status,omitempty"`
	Reason              string `json:"reason,omitempty"`
	DroppedToolCalls    int    `json:"dropped_tool_calls"`
	DroppedToolMessages int    `json:"dropped_tool_messages"`
	DroppedMessages     int    `json:"dropped_messages"`
	AmbiguousCallIDs    int    `json:"ambiguous_call_ids"`
}

const (
	ToolHistoryRepairStatusChanged   = "changed"
	ToolHistoryRepairStatusUnchanged = "unchanged"
	ToolHistoryRepairStatusSkipped   = "skipped"
	ToolHistoryRepairStatusError     = "error"

	ToolHistoryRepairReasonPassthrough  = "passthrough"
	ToolHistoryRepairReasonClaudeShape  = "claude_shape"
	ToolHistoryRepairReasonNoToolFields = "no_tool_fields"
)

// ToolHistoryRepairSkipReason explains why a body without OpenAI tool markers
// was left alone: a Claude Messages request (content blocks instead of
// tool_calls), or a plain OpenAI body that never mentioned tools at all.
func ToolHistoryRepairSkipReason(body []byte) string {
	if LooksLikeClaudeMessagesBody(body) {
		return ToolHistoryRepairReasonClaudeShape
	}
	return ToolHistoryRepairReasonNoToolFields
}

// ErrToolHistoryRepairEmptyHistory reports that the repair removed every
// message. Sending an empty history would be a new invalid request, so the
// caller must fail the attempt instead.
var ErrToolHistoryRepairEmptyHistory = errors.New("tool history repair left no messages")

// HasOpenAIToolHistoryMarkers reports whether the body carries OpenAI-style
// message-level tool fields (tool_calls / tool_call_id). Claude-native bodies
// describe tools with content blocks (tool_use / tool_result) and must be left
// alone.
func HasOpenAIToolHistoryMarkers(body []byte) bool {
	messages := gjson.GetBytes(body, "messages")
	if !messages.IsArray() {
		return false
	}
	for _, message := range messages.Array() {
		if !message.IsObject() {
			continue
		}
		if message.Get("tool_calls").Exists() || message.Get("tool_call_id").Exists() {
			return true
		}
	}
	return false
}

// LooksLikeClaudeMessagesBody reports whether the body is a Claude Messages
// request: a top-level system field or content blocks typed tool_use /
// tool_result / thinking. Used only to explain skip reasons in the audit.
func LooksLikeClaudeMessagesBody(body []byte) bool {
	if gjson.GetBytes(body, "system").Exists() {
		return true
	}
	for _, message := range gjson.GetBytes(body, "messages").Array() {
		for _, block := range message.Get("content").Array() {
			switch block.Get("type").String() {
			case "tool_use", "tool_result", "thinking", "redacted_thinking":
				return true
			}
		}
	}
	return false
}

// ScanOutboundToolMarkers 在一次 messages 遍历内得出两个标记位，供审计
// 挂载路径（mountOutboundBodyForAudit）合并扫描。等价性契约：
//   - openAIMarkers 与 HasOpenAIToolHistoryMarkers 逐位等价；
//   - claudeLike 仅在 openAIMarkers == false 时与 LooksLikeClaudeMessagesBody
//     等价——openAIMarkers 命中后立即停止扫描（claude 位不会被 mount 使用），
//     不再计算。旧实现此时也提前返回、从不调用 Claude 判定。
//
// 旧两函数保持原实现不动，避免让 applyToolHistoryRepair 等其它调用方变重。
// needClaudeBit 为 false 时不遍历 content 块、claudeLike 恒为 false。
// 两个标记都用 Exists() 语义（tool_calls:null、system:null 也算存在）。
func ScanOutboundToolMarkers(body []byte, needClaudeBit bool) (openAIMarkers bool, claudeLike bool) {
	if needClaudeBit && gjson.GetBytes(body, "system").Exists() {
		claudeLike = true
	}
	messages := gjson.GetBytes(body, "messages")
	if !messages.IsArray() {
		return openAIMarkers, claudeLike
	}
	for _, message := range messages.Array() {
		if !message.IsObject() {
			continue
		}
		if !openAIMarkers && (message.Get("tool_calls").Exists() || message.Get("tool_call_id").Exists()) {
			openAIMarkers = true
		}
		if needClaudeBit && !claudeLike {
			for _, block := range message.Get("content").Array() {
				switch block.Get("type").String() {
				case "tool_use", "tool_result", "thinking", "redacted_thinking":
					claudeLike = true
				}
				if claudeLike {
					break
				}
			}
		}
		// openAIMarkers 命中即无需继续：mount 只在 markers 为 false 时才会
		// 使用 claudeLike（openAIMarkers=true 直接挂载返回）。此时 claudeLike
		// 不保证与独立调用等价——这是接口契约的一部分，见函数注释。
		if openAIMarkers {
			break
		}
	}
	return openAIMarkers, claudeLike
}

type repairMessage struct {
	raw  string // original raw JSON, byte-for-byte
	drop bool
	raw2 string // rewritten raw JSON when tool_calls were filtered
}

// RepairOpenAIToolHistory drops tool references that the upstream cannot
// accept: assistant tool_calls without an adjacent tool reply, and tool replies
// that do not answer an adjacent call. It never fabricates results, reorders
// messages or rewrites surviving values; surviving calls are filtered as raw
// JSON elements so fields this repository does not model survive intact.
//
// The input slice is not modified. changed=false means the returned body is the
// input unchanged. Malformed tool_calls (wrong types, null elements, empty or
// non-string ids) are reported as errors instead of being read as "no calls".
func RepairOpenAIToolHistory(body []byte) ([]byte, ToolHistoryRepairStats, bool, error) {
	stats := ToolHistoryRepairStats{Algorithm: ToolHistoryRepairAlgorithm}
	messages := gjson.GetBytes(body, "messages")
	if !messages.Exists() {
		stats.Status = ToolHistoryRepairStatusUnchanged
		return body, stats, false, nil
	}
	if !messages.IsArray() {
		return body, stats, false, errors.New("messages must be an array to repair tool history")
	}

	items := messages.Array()
	repaired := make([]repairMessage, len(items))
	for i, item := range items {
		if !item.IsObject() {
			return body, stats, false, fmt.Errorf("messages[%d] must be a JSON object", i)
		}
		repaired[i] = repairMessage{raw: item.Raw}
	}

	changed := false
	for i := 0; i < len(repaired); i++ {
		if repaired[i].drop {
			continue
		}
		message := gjson.Parse(repaired[i].raw)
		role := message.Get("role")
		if !role.Exists() || role.Type != gjson.String {
			return body, stats, false, fmt.Errorf("messages[%d] role must be a string", i)
		}

		toolCallsField := message.Get("tool_calls")
		// JSON null 也算 Exists：{"tool_calls":null} 在非 assistant 消息上是
		// 无害的空值，parseRepairToolCalls 同样把 null 当「没有调用」。
		// 只有真正携带调用（非 null）时才要求 assistant 角色，否则一个
		// 无意义的 null 会把整个请求打成 400。
		if toolCallsField.Exists() && toolCallsField.Type != gjson.Null && role.String() != "assistant" {
			return body, stats, false, fmt.Errorf("messages[%d] carries tool_calls but role is %q", i, role.String())
		}

		if toolCallsField.Exists() {
			calls, err := parseRepairToolCalls(toolCallsField, i)
			if err != nil {
				return body, stats, false, err
			}
			if len(calls) == 0 {
				// null / [] carry no call: drop the empty field itself but
				// keep the message. Treating an empty list as "lost every
				// call" would delete a plain assistant turn.
				rewritten, err := sjson.DeleteBytes([]byte(repaired[i].raw), "tool_calls")
				if err != nil {
					return body, stats, false, fmt.Errorf("messages[%d]: cannot remove empty tool_calls: %w", i, err)
				}
				repaired[i].raw2 = string(rewritten)
				changed = true
				continue
			}
			// The reply segment is the run of tool messages immediately after
			// this assistant message; any other role ends it. Replies outside
			// the segment are orphans and are dropped in the standalone pass.
			segmentEnd := i + 1
			for segmentEnd < len(repaired) && !repaired[segmentEnd].drop {
				next := gjson.Parse(repaired[segmentEnd].raw)
				if next.Get("role").String() != "tool" {
					break
				}
				segmentEnd++
			}

			idCounts := make(map[string]int, len(calls))
			for _, call := range calls {
				if strings.TrimSpace(call.ID) == "" {
					continue
				}
				idCounts[call.ID]++
			}
			ambiguous := make(map[string]bool)
			for id, count := range idCounts {
				if count > 1 {
					ambiguous[id] = true
					stats.AmbiguousCallIDs++
				}
			}

			firstReply := make(map[string]int, len(calls))
			for j := i + 1; j < segmentEnd; j++ {
				reply := gjson.Parse(repaired[j].raw)
				replyID := reply.Get("tool_call_id")
				if !replyID.Exists() || replyID.Type != gjson.String || strings.TrimSpace(replyID.String()) == "" {
					repaired[j].drop = true
					stats.DroppedToolMessages++
					changed = true
					continue
				}
				if _, seen := firstReply[replyID.String()]; seen {
					// Keep the first reply only.
					repaired[j].drop = true
					stats.DroppedToolMessages++
					changed = true
					continue
				}
				firstReply[replyID.String()] = j
			}

			keptCalls := make([]string, 0, len(calls))
			for _, call := range calls {
				if strings.TrimSpace(call.ID) == "" {
					continue
				}
				if ambiguous[call.ID] {
					continue
				}
				if _, answered := firstReply[call.ID]; !answered {
					continue
				}
				keptCalls = append(keptCalls, call.Raw)
			}
			stats.DroppedToolCalls += len(calls) - len(keptCalls)

			keptIDs := make(map[string]bool, len(keptCalls))
			for _, call := range calls {
				if strings.TrimSpace(call.ID) == "" || ambiguous[call.ID] {
					continue
				}
				if _, answered := firstReply[call.ID]; answered {
					keptIDs[call.ID] = true
				}
			}
			for j := i + 1; j < segmentEnd; j++ {
				if repaired[j].drop {
					continue
				}
				reply := gjson.Parse(repaired[j].raw)
				replyID := reply.Get("tool_call_id").String()
				if !keptIDs[replyID] {
					repaired[j].drop = true
					stats.DroppedToolMessages++
					changed = true
				}
			}

			if len(keptCalls) == 0 {
				// No usable call survives. Keep the message only when it
				// still carries meaningful visible or reasoning content;
				// otherwise the message itself is dropped.
				if hasMeaningfulToolMessageContent(message) {
					rewritten, err := sjson.DeleteBytes([]byte(repaired[i].raw), "tool_calls")
					if err != nil {
						return body, stats, false, fmt.Errorf("messages[%d]: cannot remove tool_calls: %w", i, err)
					}
					repaired[i].raw2 = string(rewritten)
					changed = true
				} else {
					repaired[i].drop = true
					stats.DroppedMessages++
				}
				// Every reply in the segment belonged to dropped calls and
				// was already marked above; nothing else to do.
				i = segmentEnd - 1
				changed = true
				continue
			}

			if len(keptCalls) != len(calls) {
				filtered := "[" + strings.Join(keptCalls, ",") + "]"
				rewritten, err := sjson.SetRawBytes([]byte(repaired[i].raw), "tool_calls", []byte(filtered))
				if err != nil {
					return body, stats, false, fmt.Errorf("messages[%d]: cannot rewrite tool_calls: %w", i, err)
				}
				repaired[i].raw2 = string(rewritten)
				changed = true
			}
			i = segmentEnd - 1
			continue
		}

		if role.String() == "tool" {
			// A tool message that no adjacent assistant batch claimed.
			repaired[i].drop = true
			stats.DroppedToolMessages++
			changed = true
		}
	}

	if !changed {
		stats.Status = ToolHistoryRepairStatusUnchanged
		return body, stats, false, nil
	}

	finalMessages := make([]string, 0, len(repaired))
	for _, message := range repaired {
		if message.drop {
			continue
		}
		if message.raw2 != "" {
			finalMessages = append(finalMessages, message.raw2)
			continue
		}
		finalMessages = append(finalMessages, message.raw)
	}
	if len(finalMessages) == 0 {
		stats.Status = ToolHistoryRepairStatusError
		return body, stats, false, ErrToolHistoryRepairEmptyHistory
	}

	payload := "[" + strings.Join(finalMessages, ",") + "]"
	out, err := sjson.SetRawBytes(body, "messages", []byte(payload))
	if err != nil {
		stats.Status = ToolHistoryRepairStatusError
		return body, stats, false, fmt.Errorf("cannot rewrite messages: %w", err)
	}
	stats.Status = ToolHistoryRepairStatusChanged
	return out, stats, true, nil
}

type repairToolCall struct {
	ID  string
	Raw string
}

func parseRepairToolCalls(field gjson.Result, messageIndex int) ([]repairToolCall, error) {
	if field.Type == gjson.Null {
		return nil, nil
	}
	if !field.IsArray() {
		return nil, fmt.Errorf("messages[%d] tool_calls must be an array", messageIndex)
	}
	elements := field.Array()
	calls := make([]repairToolCall, 0, len(elements))
	for callIndex, element := range elements {
		if !element.IsObject() {
			return nil, fmt.Errorf("messages[%d] tool_calls[%d] must be a JSON object", messageIndex, callIndex)
		}
		id := element.Get("id")
		if !id.Exists() || id.Type != gjson.String {
			return nil, fmt.Errorf("messages[%d] tool_calls[%d] id must be a string", messageIndex, callIndex)
		}
		// 空/空白 id 永远匹配不到回复；按丢弃计数而不是报错：报错只是把上游
		// 的 400 换个来源，丢弃是确定性结果，与"重复 id 整组丢弃"同一口径。
		calls = append(calls, repairToolCall{ID: id.String(), Raw: element.Raw})
	}
	return calls, nil
}

// hasMeaningfulToolMessageContent reports whether an assistant message that
// lost all of its tool_calls still carries content worth sending: visible
// content (non-blank string or any non-empty content array, including media)
// or non-blank reasoning text.
func hasMeaningfulToolMessageContent(message gjson.Result) bool {
	content := message.Get("content")
	switch {
	case !content.Exists():
	case content.Type == gjson.String:
		if strings.TrimSpace(content.String()) != "" {
			return true
		}
	case content.IsArray():
		if len(content.Array()) > 0 {
			return true
		}
	}
	for _, field := range []string{"reasoning_content", "thinking_content", "reasoning"} {
		value := message.Get(field)
		if value.Type == gjson.String && strings.TrimSpace(value.String()) != "" {
			return true
		}
	}
	return false
}
