package common

import (
	"strings"
	"unicode/utf8"

	"github.com/tidwall/gjson"
)

// ToolHistoryAudit is the read-only diagnostic snapshot of one outbound
// OpenAI request's tool history. It runs on failure paths where the repair
// switch is off (or the body was never rewritten) and explains WHY an upstream
// rejected the request: which calls went unanswered, which replies had no
// call, which ids were duplicated. Like the repair audit, it records ids and
// counts only - message content, function names and arguments never appear.
//
// Pairing follows the exact invariants of RepairOpenAIToolHistory: the reply
// segment is the run of tool messages immediately after the assistant batch,
// only the first reply per call id can answer it, and a call id that repeats
// inside one batch is ambiguous so the whole group is unattributable.
type ToolHistoryAudit struct {
	// HasMessages is true only when the body carries a JSON array under
	// messages; a missing or non-array messages field is not history.
	HasMessages bool `json:"has_messages"`
	// Malformed marks structures the repairer would reject outright (message
	// not an object, non-string role, tool_calls on a non-assistant message,
	// tool_calls not an array, call element without a string id). Pairing
	// stops at the first anomaly; counts before it are kept.
	Malformed bool `json:"malformed,omitempty"`

	MessageCount int `json:"message_count"`

	// Skipped names why the detailed walk did not run (body_too_large,
	// too_many_messages, too_many_tool_calls). The audit is diagnostic only;
	// on pathological bodies it degrades to counts instead of multiplying
	// memory by the message or tool-call count.
	Skipped string `json:"skipped,omitempty"`

	// Capped list fields record how many entries the full body carried, so a
	// reader can tell "no more problems" from "problems beyond the cap".
	RoleSequence              []string `json:"role_sequence,omitempty"`
	RoleSequenceTruncated     bool     `json:"role_sequence_truncated,omitempty"`
	AssistantCallIDs          []string `json:"assistant_call_ids,omitempty"`
	AssistantCallIDsTruncated bool     `json:"assistant_call_ids_truncated,omitempty"`
	ToolReplyIDs              []string `json:"tool_reply_ids,omitempty"`
	ToolReplyIDsTruncated     bool     `json:"tool_reply_ids_truncated,omitempty"`

	UnansweredCallIDs int `json:"unanswered_call_ids"`
	OrphanReplyIDs    int `json:"orphan_reply_ids"`
	DuplicateCallIDs  int `json:"duplicate_call_ids"`
	DuplicateReplyIDs int `json:"duplicate_reply_ids"`
}

const toolHistoryAuditListCap = 50

// The audit walks a request body the request path already buffers, but its
// own working set (the materialized gjson array plus per-message role/id
// string copies) grows with the body size, message count and tool-call count,
// so an authenticated caller can multiply a small request into tens of MiB
// per upstream 4xx. Bodies above these limits keep only counts and the
// reason: the snapshot explains failures, it is not a second payload copy.
const (
	toolHistoryAuditBodyLimit     = 4 << 20
	toolHistoryAuditMessageLimit  = 2048
	toolHistoryAuditToolCallLimit = 1024
	// Per-message and total caps: a single message may carry up to
	// toolHistoryAuditToolCallLimit calls, but the per-message cap alone can
	// be repeated across messages, so the walk also stops at the total.
	toolHistoryAuditTotalToolCallLimit = 4096
)

// toolHistoryAuditValueCap bounds each recorded role/id. Roles and ids are
// copied from the request body verbatim, so without a per-value cap an
// authenticated caller could persist close to the request-body limit into
// logs.other on every upstream 4xx, multiplied by each retry attempt.
const toolHistoryAuditValueCap = 128

// truncateAuditValue clips a recorded value to the byte cap on a rune
// boundary so the JSON log field stays valid UTF-8. gjson does not validate
// UTF-8, so an invalid byte is replaced with "?" instead of trimming the
// whole value: otherwise one bad byte blanks the entire recorded prefix, and
// dropping bytes could make two distinct ids look identical.
func truncateAuditValue(value string) string {
	if len(value) <= toolHistoryAuditValueCap && utf8.ValidString(value) {
		return value
	}
	var b strings.Builder
	b.Grow(toolHistoryAuditValueCap + len("..."))
	remaining := toolHistoryAuditValueCap
	truncated := false
	for index := 0; index < len(value); {
		r, size := utf8.DecodeRuneInString(value[index:])
		if r == utf8.RuneError && size == 1 {
			// A legitimate U+FFFD decodes with size 3; size 1 is an invalid
			// byte. Mark it rather than drop it so two distinct ids cannot
			// collapse to one value.
			if remaining < 1 {
				truncated = true
				break
			}
			b.WriteByte('?')
			remaining--
		} else if size > remaining {
			truncated = true
			break
		} else {
			b.WriteString(value[index : index+size])
			remaining -= size
		}
		index += size
	}
	if truncated {
		return b.String() + "..."
	}
	return b.String()
}

// appendAuditCapped appends to a capped list field and flips its truncated
// flag once entries overflow the cap. It returns the (possibly unchanged)
// slice plus whether the item was dropped.
func appendAuditCapped(list []string, cap int, value string, truncated *bool) []string {
	if len(list) >= cap {
		*truncated = true
		return list
	}
	return append(list, truncateAuditValue(value))
}

// AnalyzeOpenAIToolHistory walks the outbound body once with gjson (the same
// strict reading the repairer applies) and returns the audit. It never
// rewrites or validates beyond the structural checks that Malformed reports,
// and it is safe to call on any body: absent messages yields a zero audit.
func AnalyzeOpenAIToolHistory(body []byte) ToolHistoryAudit {
	audit := ToolHistoryAudit{}
	if len(body) > toolHistoryAuditBodyLimit {
		audit.Skipped = "body_too_large"
		return audit
	}
	messages := gjson.GetBytes(body, "messages")
	if !messages.Exists() {
		return audit
	}
	if !messages.IsArray() {
		audit.Malformed = true
		return audit
	}
	audit.HasMessages = true
	// Count first; materializing the array is exactly the allocation the
	// message cap exists to avoid.
	if count := messages.Get("#").Int(); count > toolHistoryAuditMessageLimit {
		audit.MessageCount = int(count)
		audit.Skipped = "too_many_messages"
		return audit
	}
	items := messages.Array()
	audit.MessageCount = len(items)

	type batch struct {
		callIDs    []string // non-blank ids in this assistant batch, in order
		ambiguous  map[string]bool
		segmentEnd int // exclusive end of the adjacent tool-run
	}
	// First walk: roles plus per-message tool facts, stopping at the first
	// structural anomaly. Pairing then works on this summary only, so no JSON
	// is re-parsed and content is never retained.
	roles := make([]string, len(items))
	isTool := make([]bool, len(items))
	callIDsAt := make([][]string, len(items))
	ambiguousAt := make([]map[string]bool, len(items))
	replyIDAt := make([]string, len(items))
	hasReplyAt := make([]bool, len(items))

	malformed := false
	parsed := 0
	totalCalls := 0
	for i, item := range items {
		if !item.IsObject() {
			malformed = true
			break
		}
		role := item.Get("role")
		if !role.Exists() || role.Type != gjson.String {
			malformed = true
			break
		}
		roles[i] = role.String()
		isTool[i] = roles[i] == "tool"

		toolCallsField := item.Get("tool_calls")
		if toolCallsField.Exists() {
			if roles[i] != "assistant" {
				malformed = true
				break
			}
			if toolCallsField.Type != gjson.Null && !toolCallsField.IsArray() {
				malformed = true
				break
			}
			// A single message can carry an unbounded number of calls; the
			// message-count cap does not bound this walk. Count before
			// materializing the array.
			if toolCallsField.IsArray() {
				if callCount := toolCallsField.Get("#").Int(); callCount > toolHistoryAuditToolCallLimit {
					audit.MessageCount = len(items)
					audit.Skipped = "too_many_tool_calls"
					return audit
				} else if totalCalls+int(callCount) > toolHistoryAuditTotalToolCallLimit {
					audit.MessageCount = len(items)
					audit.Skipped = "too_many_tool_calls"
					return audit
				} else {
					totalCalls += int(callCount)
				}
			}
			counts := map[string]int{}
			ids := make([]string, 0, 4)
			bad := false
			for _, element := range toolCallsField.Array() {
				if !element.IsObject() {
					bad = true
					break
				}
				id := element.Get("id")
				if !id.Exists() || id.Type != gjson.String {
					bad = true
					break
				}
				if strings.TrimSpace(id.String()) == "" {
					// Blank ids match nothing; the repairer drops the call
					// without error, so the audit ignores it as well.
					continue
				}
				ids = append(ids, id.String())
				counts[id.String()]++
			}
			if bad {
				malformed = true
				break
			}
			ambiguous := map[string]bool{}
			for id, count := range counts {
				if count > 1 {
					ambiguous[id] = true
					audit.DuplicateCallIDs++
				}
			}
			callIDsAt[i] = ids
			ambiguousAt[i] = ambiguous
		}

		if isTool[i] {
			replyID := item.Get("tool_call_id")
			if replyID.Exists() && replyID.Type == gjson.String && strings.TrimSpace(replyID.String()) != "" {
				replyIDAt[i] = replyID.String()
				hasReplyAt[i] = true
			}
			// A missing/blank/non-string tool_call_id cannot answer anything:
			// it is counted as an orphan reply during pairing, matching the
			// repairer dropping that message.
		}
		parsed = i + 1
	}
	if malformed {
		audit.Malformed = true
	}

	// Sequence/id lists reflect every message read before a malformed stop.
	sequenceLimit := len(items)
	if malformed {
		sequenceLimit = parsed
	}
	for i := 0; i < sequenceLimit; i++ {
		audit.RoleSequence = appendAuditCapped(audit.RoleSequence, toolHistoryAuditListCap, roles[i], &audit.RoleSequenceTruncated)
		for _, id := range callIDsAt[i] {
			audit.AssistantCallIDs = appendAuditCapped(audit.AssistantCallIDs, toolHistoryAuditListCap, id, &audit.AssistantCallIDsTruncated)
		}
		if isTool[i] {
			audit.ToolReplyIDs = appendAuditCapped(audit.ToolReplyIDs, toolHistoryAuditListCap, replyIDAt[i], &audit.ToolReplyIDsTruncated)
		}
	}
	if malformed {
		return audit
	}

	// Pairing pass over the summary: consume tool runs as the reply segment of
	// the assistant batch that precedes them; anything unmatched is an orphan.
	consumed := make([]bool, len(items))
	for i := 0; i < len(items); i++ {
		if len(callIDsAt[i]) == 0 {
			continue
		}
		segmentEnd := i + 1
		for segmentEnd < len(items) && isTool[segmentEnd] && !consumed[segmentEnd] {
			segmentEnd++
		}
		// known mirrors the repairer's keptIDs: only non-ambiguous calls of
		// this batch can keep a reply.
		known := map[string]bool{}
		for _, id := range callIDsAt[i] {
			if !ambiguousAt[i][id] {
				known[id] = true
			}
		}
		firstReply := map[string]bool{}
		for j := i + 1; j < segmentEnd; j++ {
			consumed[j] = true
			if !hasReplyAt[j] {
				audit.OrphanReplyIDs++
				continue
			}
			id := replyIDAt[j]
			if firstReply[id] {
				// Only the first reply per id can answer; later ones are
				// duplicates the repairer drops.
				audit.DuplicateReplyIDs++
				continue
			}
			firstReply[id] = true
			if !known[id] {
				// The first reply for an ambiguous or unknown id answers
				// nothing: the repairer drops it along with the batch filter.
				audit.OrphanReplyIDs++
			}
		}
		for _, id := range callIDsAt[i] {
			if ambiguousAt[i][id] {
				continue
			}
			if !firstReply[id] {
				audit.UnansweredCallIDs++
			}
		}
		i = segmentEnd - 1
	}
	for j := 0; j < len(items); j++ {
		if isTool[j] && !consumed[j] {
			audit.OrphanReplyIDs++
		}
	}
	return audit
}
