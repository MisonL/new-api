package service

import (
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
)

// 本文件保留 oai→gemini 响应方向（9.1 流式严格性族）中可按帧/按响应判定的
// 本地严格语义：relaykit 的转换器对 tool call 更宽容（缺 name 只在 finish
// 时查、缺 id 产出空 ID、不完整参数包成 {"arguments": <raw>} 静默降级）。
// 裁定=保留本地严格性（批 3 已落定）；跨 chunk 累积参数的完整性由
// relaykit 状态机在 finishChoice 校验（P-4.24，报错而非降级）。

// ValidateOpenAIStreamToolCallsForGemini 校验流式 chunk 的 tool call：
//   - 每个 (choice, tool index) 的**首帧**必须携带 id 与 function name
//     （基线的 "requires id and function name in the first stream chunk"）；
//     后续帧是参数增量，允许只带 arguments。
//
// 累积参数的完整性由 relaykit 状态机在 finishChoice 处校验（报错而非降级），
// 不在此按帧复查：finish 帧可能只携带最后一个参数片段，逐帧判全会误拒。
//
// 首帧判定按请求累计（info.ChatToGeminiToolCallSeen），换渠道重试时由
// InitChannelMeta 清空。
func ValidateOpenAIStreamToolCallsForGemini(info *relaycommon.RelayInfo, frame *dto.ChatCompletionsStreamResponse) error {
	if frame == nil {
		return nil
	}
	for _, choice := range frame.Choices {
		var seen map[int]struct{}
		if info != nil {
			if info.ChatToGeminiToolCallSeen == nil {
				info.ChatToGeminiToolCallSeen = make(map[int]map[int]struct{})
			}
			seen = info.ChatToGeminiToolCallSeen[choice.Index]
			if seen == nil {
				seen = make(map[int]struct{})
				info.ChatToGeminiToolCallSeen[choice.Index] = seen
			}
		}
		for _, toolCall := range choice.Delta.ToolCalls {
			toolIndex := 0
			if toolCall.Index != nil {
				toolIndex = *toolCall.Index
				if toolIndex < 0 {
					return fmt.Errorf("choice[%d] tool call index must not be negative", choice.Index)
				}
			} else if len(choice.Delta.ToolCalls) > 1 {
				// 基线语义：并行工具调用要求每一帧都带 index，否则无法把
				// 参数增量归到正确的调用上。
				return fmt.Errorf("choice[%d] parallel tool calls require an index in every stream chunk", choice.Index)
			}
			if toolCall.Type != nil {
				declaredType, ok := toolCall.Type.(string)
				if !ok {
					return fmt.Errorf("choice[%d] tool call type must be a string, got %T", choice.Index, toolCall.Type)
				}
				declaredType = strings.TrimSpace(declaredType)
				if declaredType != "" && declaredType != "function" {
					return fmt.Errorf("choice[%d] tool call type %q is not supported by Gemini", choice.Index, declaredType)
				}
			}
			if _, exists := seen[toolIndex]; !exists {
				if strings.TrimSpace(toolCall.ID) == "" || strings.TrimSpace(toolCall.Function.Name) == "" {
					return fmt.Errorf("choice[%d] tool call requires id and function name", choice.Index)
				}
				if seen != nil {
					seen[toolIndex] = struct{}{}
				}
			}
		}
	}
	return nil
}

// ValidateOpenAITextToolCallsForGemini 校验非流式响应的 tool call，语义与
// 基线 ResponseOpenAI2GeminiWithState 一致：id/name 必填、type 只允许
// function、arguments 必须是完整 JSON object。
func ValidateOpenAITextToolCallsForGemini(openAIResponse *dto.OpenAITextResponse) error {
	if openAIResponse == nil {
		return fmt.Errorf("OpenAI response is nil")
	}
	for _, choice := range openAIResponse.Choices {
		toolCalls, err := choice.Message.ParseToolCallsStrict()
		if err != nil {
			return fmt.Errorf("choice[%d] %w", choice.Index, err)
		}
		for _, toolCall := range toolCalls {
			if strings.TrimSpace(toolCall.ID) == "" || strings.TrimSpace(toolCall.Function.Name) == "" {
				return fmt.Errorf("choice[%d] tool call requires id and function name", choice.Index)
			}
			if toolCall.Type != "" && toolCall.Type != "function" {
				return fmt.Errorf("choice[%d] tool call type %q is not supported by Gemini", choice.Index, toolCall.Type)
			}
			if strings.TrimSpace(toolCall.Function.Arguments) != "" {
				var args map[string]any
				if err := common.Unmarshal([]byte(toolCall.Function.Arguments), &args); err != nil || args == nil {
					return fmt.Errorf("choice[%d] tool %q arguments must be a JSON object: %w", choice.Index, toolCall.Function.Name, err)
				}
			}
		}
	}
	return nil
}
