package service

import (
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
)

// 本文件承载 OpenAI→Claude 非流式响应方向的入口前置校验（设计稿 §9.1 第 2 条
// 裁定=保留本地严格性；第 3 节的补充裁定见批 3 记录）。本地
// ResponseOpenAI2ClaudeWithError 在切换前做了四类校验，relaykit 的
// ResponseOpenAI2Claude 全部静默化：
//   - nil 响应（上游直接解引用）；
//   - 多 choice（本地报错，上游把所有 choice 的内容拼进同一条消息）；
//   - content 数组的解析与 text-only 白名单（本地报错，上游静默丢弃非文本
//     part 并拼接 text part）；
//   - tool_calls 的解析、id/name 必填与 arguments 必须是 JSON object
//     （本地报错，上游静默降级为空 Input）。
//
// finish_reason 的严格校验不在此函数：它由
// NormalizeOpenAIFinishReasonsForClaude[Stream] 在生产调用点先行完成。

// ValidateOpenAITextResponseForClaude 在把 OpenAI 非流式响应交给 relaykit 的
// Claude 转换器之前恢复本地严格语义。
func ValidateOpenAITextResponseForClaude(openAIResponse *dto.OpenAITextResponse) error {
	if openAIResponse == nil {
		return fmt.Errorf("OpenAI response is nil")
	}
	if len(openAIResponse.Choices) > 1 {
		return fmt.Errorf("multiple choices are not supported by Claude")
	}
	for _, choice := range openAIResponse.Choices {
		if choice.Message.Content != nil && !choice.Message.IsStringContent() {
			parts, parseErr := choice.Message.ParseContentStrict()
			if parseErr != nil {
				return fmt.Errorf("choice[%d]: %w", choice.Index, parseErr)
			}
			for contentIndex, part := range parts {
				if part.Type != dto.ContentTypeText {
					return fmt.Errorf("choice[%d] content[%d] type %q is not supported by Claude", choice.Index, contentIndex, part.Type)
				}
			}
		}
		toolCalls, parseErr := choice.Message.ParseToolCallsStrict()
		if parseErr != nil {
			return fmt.Errorf("choice[%d]: %w", choice.Index, parseErr)
		}
		for _, toolUse := range toolCalls {
			if strings.TrimSpace(toolUse.ID) == "" || strings.TrimSpace(toolUse.Function.Name) == "" {
				return fmt.Errorf("choice[%d] tool call requires id and function name", choice.Index)
			}
			if arguments := strings.TrimSpace(toolUse.Function.Arguments); arguments != "" {
				var params map[string]any
				if err := common.Unmarshal([]byte(arguments), &params); err != nil {
					return fmt.Errorf("choice[%d] tool %q arguments must be a JSON object: %w", choice.Index, toolUse.Function.Name, err)
				}
			}
		}
	}
	return nil
}
