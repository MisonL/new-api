package service

import (
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/relay/reasonmap"
	"github.com/QuantumNous/new-api/relaykit/dto"
)

// 本文件承载 finish_reason 的严格语义（设计稿 12.11.3 定案 B、处置清单第 9 项）。
//
// 两个严格函数原先住在 service/convert.go 的转换主体里。阶段 4 的 C1 会把该文件
// 改写为 facade，主体随之删除，因此严格语义必须在切换前迁到宿主共享助手，
// 并在 12 个生产调用点（Claude 方向 7 处、Gemini 方向 5 处）调 relaykit 之前调用。
//
// 为什么是「前置校验 + 归一」而不是改 relaykit：relaykit 作为通用套件保留宽松
// default（未知值透传），`reasonmap.OpenAIFinishReasonToClaudeStopReason` 与
// `geminiFinishReason` 都不返回 error，宿主无法经它拿到「未知值报错」。前置归一
// 让 relaykit 的映射结果与本地严格函数逐字一致，同时不在宿主复制 OpenAI→Claude
// 的映射表本身。

// stopReasonOpenAI2ClaudeStrict 从 service/convert.go 原样迁入，覆盖三条与
// relaykit 不同的分支：a) 未知值报错，b) 空串 -> end_turn，c) TrimSpace 归一，
// d) function_call -> tool_use。e) content_filter 两侧同值。
func stopReasonOpenAI2ClaudeStrict(reason string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(reason))
	switch normalized {
	case "":
		return "end_turn", nil
	case "stop", "stop_sequence", "length", "max_tokens", "content_filter", "tool_calls":
		return reasonmap.OpenAIFinishReasonToClaudeStopReason(normalized), nil
	case "function_call":
		return "tool_use", nil
	default:
		return "", fmt.Errorf("OpenAI finish_reason %q is not supported by Claude Messages", reason)
	}
}

// openAIFinishReasonToGemini 从 service/convert.go 原样迁入。
func openAIFinishReasonToGemini(reason string) (string, error) {
	switch strings.TrimSpace(reason) {
	case "", "stop", "tool_calls", "function_call":
		return "STOP", nil
	case "length":
		return "MAX_TOKENS", nil
	case "content_filter":
		return "SAFETY", nil
	default:
		return "", fmt.Errorf("finish_reason %q is not supported by Gemini", reason)
	}
}

// NormalizeOpenAIFinishReasonsForClaude 在非流式响应交给 relaykit 之前，逐个校验并
// 归一 Choices[].FinishReason：未知值直接报错，其余归一到 OpenAI 词汇表
// （"" -> stop、function_call -> tool_calls、TrimSpace+ToLower）。
// 归一后 relaykit 的 reasonmap 映射与本地严格函数逐字一致
// （stop -> end_turn、tool_calls -> tool_use）。
func NormalizeOpenAIFinishReasonsForClaude(openAIResponse *dto.OpenAITextResponse) error {
	if openAIResponse == nil {
		return nil
	}
	for choiceIndex := range openAIResponse.Choices {
		choice := &openAIResponse.Choices[choiceIndex]
		if _, err := stopReasonOpenAI2ClaudeStrict(choice.FinishReason); err != nil {
			return fmt.Errorf("choice[%d]: %w", choiceIndex, err)
		}
		choice.FinishReason = openAIFinishReasonForClaudeMapping(choice.FinishReason)
	}
	return nil
}

// NormalizeOpenAIFinishReasonsForClaudeStream 是流式版本。与
// NormalizeOpenAIFinishReasonsForClaude 的差别只有一处：空串不得改写为非空——
// 流式的终止判定依赖 `FinishReason != nil && *FinishReason != ""`
// （relaykit 的 oai_chat/to_claude_messages_resp.go 同样按这个条件推进状态），
// 把空串填成 "stop" 会让未结束的分片被误判为终止块。
func NormalizeOpenAIFinishReasonsForClaudeStream(openAIResponse *dto.ChatCompletionsStreamResponse) error {
	if openAIResponse == nil {
		return nil
	}
	for choiceIndex := range openAIResponse.Choices {
		choice := &openAIResponse.Choices[choiceIndex]
		if choice.FinishReason == nil {
			continue
		}
		if _, err := stopReasonOpenAI2ClaudeStrict(*choice.FinishReason); err != nil {
			return fmt.Errorf("choice[%d]: %w", choiceIndex, err)
		}
		if strings.TrimSpace(*choice.FinishReason) == "" {
			// 空串保持原样，交给 relaykit 的空串 guard 下发 end_turn。
			continue
		}
		normalized := openAIFinishReasonForClaudeMapping(*choice.FinishReason)
		choice.FinishReason = &normalized
	}
	return nil
}

// NormalizeOpenAIFinishReasonsForGemini 校验非流式响应的 finish_reason。
// 本方向与 relaykit 的差异有两条：未知值报错（本地严格函数）与首尾空白
// （relaykit 的非流式开关按原串匹配，" length " 会落 default -> STOP）。
// 这里只做 TrimSpace 归一，不写 Gemini 词汇：把 STOP/MAX_TOKENS 写回
// Choices[].FinishReason 会被 relaykit 再映射一次，MAX_TOKENS 反而落 default。
func NormalizeOpenAIFinishReasonsForGemini(openAIResponse *dto.OpenAITextResponse) error {
	if openAIResponse == nil {
		return nil
	}
	for choiceIndex := range openAIResponse.Choices {
		choice := &openAIResponse.Choices[choiceIndex]
		if _, err := openAIFinishReasonToGemini(choice.FinishReason); err != nil {
			return fmt.Errorf("choice[%d]: %w", choiceIndex, err)
		}
		choice.FinishReason = strings.TrimSpace(choice.FinishReason)
	}
	return nil
}

// NormalizeOpenAIFinishReasonsForGeminiStream 是流式版本，同样只校验不改写。
func NormalizeOpenAIFinishReasonsForGeminiStream(openAIResponse *dto.ChatCompletionsStreamResponse) error {
	if openAIResponse == nil {
		return nil
	}
	for choiceIndex := range openAIResponse.Choices {
		choice := &openAIResponse.Choices[choiceIndex]
		if choice.FinishReason == nil {
			continue
		}
		if _, err := openAIFinishReasonToGemini(*choice.FinishReason); err != nil {
			return fmt.Errorf("choice[%d]: %w", choiceIndex, err)
		}
	}
	return nil
}

// openAIFinishReasonForClaudeMapping 返回交给 relaykit 的 finish_reason：
// 空串给 "stop"、function_call 给 "tool_calls"，其余一律 TrimSpace+ToLower 后
// 原样交给 relaykit 的 reasonmap。
func openAIFinishReasonForClaudeMapping(reason string) string {
	normalized := strings.ToLower(strings.TrimSpace(reason))
	switch normalized {
	case "":
		return "stop"
	case "function_call":
		return "tool_calls"
	default:
		return normalized
	}
}

// ---- Claude→OpenAI 方向（处置清单第 17 项，批 2 落地形态：反方向共享助手） ----
//
// 9.2.2 的 a–e 裁定（批 3）= 全部保留本地语义：a 未知值报错、b 空串 -> stop、
// c TrimSpace+ToLower、d model_context_window_exceeded -> length、e pause_turn
// -> stop（e 的分歧按设计稿「不能默认采用 relaykit 的 length」保留本地 stop）。
// 批 2 先把 stopReasonClaude2OpenAIStrict 从
// relay/channel/claude/relay-claude.go 迁到本文件，并在调 relaykit 之前校验
// 与归一，使 relaykit 的 ClaudeStopReasonToOpenAIFinishReason 输出与本地严格
// 函数逐字一致。

// StopReasonClaude2OpenAIStrict 从 relay/channel/claude/relay-claude.go 原样
// 迁入。覆盖：a) 未知值报错，b) 空串 -> stop，c) TrimSpace+ToLower 归一，
// d) model_context_window_exceeded -> length，e) pause_turn -> stop（本地保留）。
func StopReasonClaude2OpenAIStrict(reason string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(reason))
	switch normalized {
	case "":
		return "stop", nil
	case "end_turn", "stop_sequence", "max_tokens", "tool_use", "refusal":
		return reasonmap.ClaudeStopReasonToOpenAIFinishReason(normalized), nil
	case "pause_turn":
		// Anthropic uses pause_turn for a resumable agent turn. Chat Completions
		// has no equivalent lifecycle state; stop is the least lossy terminal
		// representation and lets the client decide whether to continue.
		return "stop", nil
	case "model_context_window_exceeded":
		return "length", nil
	default:
		return "", fmt.Errorf("Claude stop_reason %q is not supported by OpenAI Chat Completions", reason)
	}
}

// NormalizeClaudeStopReasonForOpenAI 在把 Claude 响应交给 relaykit 之前校验并
// 归一 stop_reason：返回一个 Claude 词汇值，使 relaykit 的
// ClaudeStopReasonToOpenAIFinishReason 对它映射出的结果与
// StopReasonClaude2OpenAIStrict 的本地输出逐字一致：
//   - 未知值报错（a）；
//   - "" 与 pause_turn 喂 "end_turn"（relaykit 映射为 stop，对应 b 与 e 的本地语义）；
//   - model_context_window_exceeded 喂 "max_tokens"（relaykit 映射为 length，对应 d）；
//   - 其余已知值 TrimSpace+ToLower 后原样喂入（对应 c）。
func NormalizeClaudeStopReasonForOpenAI(reason string) (string, error) {
	if _, err := StopReasonClaude2OpenAIStrict(reason); err != nil {
		return "", err
	}
	normalized := strings.ToLower(strings.TrimSpace(reason))
	switch normalized {
	case "", "pause_turn":
		return "end_turn", nil
	case "model_context_window_exceeded":
		return "max_tokens", nil
	default:
		return normalized, nil
	}
}
