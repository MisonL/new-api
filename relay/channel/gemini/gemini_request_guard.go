package gemini

import (
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
)

// ValidateOpenAIRequestForGeminiConversion 在把 OpenAI 请求交给 relaykit 的
// Gemini 请求转换器之前，按本地 CovertOpenAI2Gemini 的严格语义做入参校验。
// 设计 9.2.5 的 11 条差异中，前 10 条在 relaykit 侧会静默接受、静默截断或
// 静默重解释，本函数把这些情形恢复为显式报错（第 11 条媒体分派由 relaykit
// 保留，不在此重复）。本函数只读不写，不得改动 request。
func ValidateOpenAIRequestForGeminiConversion(request *dto.GeneralOpenAIRequest) error {
	if request == nil {
		return fmt.Errorf("request is nil")
	}

	// 第 1 条：stop 序列超过 5 条必须报错，不得静默截断。
	stopSequences, err := parseStopSequences(request.Stop)
	if err != nil {
		return err
	}
	if len(stopSequences) > 5 {
		return fmt.Errorf("OpenAI stop supports at most 5 sequences for Gemini, got %d", len(stopSequences))
	}

	// 第 2–5 条：tools 的 type、function name 空值/重复、parameters 非 JSON object。
	if request.Tools != nil {
		seenFunctionNames := make(map[string]struct{}, len(request.Tools))
		for toolIndex, tool := range request.Tools {
			toolType := strings.TrimSpace(tool.Type)
			if toolType != "" && toolType != "function" {
				return fmt.Errorf("tools[%d] type %q is not supported by Gemini", toolIndex, tool.Type)
			}
			toolName := strings.TrimSpace(tool.Function.Name)
			if toolName == "" {
				return fmt.Errorf("tools[%d] function name is required", toolIndex)
			}
			if _, exists := seenFunctionNames[toolName]; exists {
				return fmt.Errorf("tools[%d] function name %q is duplicated", toolIndex, toolName)
			}
			seenFunctionNames[toolName] = struct{}{}
			if toolName == "googleSearch" || toolName == "codeExecution" || toolName == "urlContext" {
				continue
			}
			cleanedParams := cleanFunctionParameters(tool.Function.Parameters)
			if cleanedParams != nil {
				encodedParams, marshalErr := common.Marshal(cleanedParams)
				if marshalErr != nil {
					return fmt.Errorf("tools[%d] function %q parameters cannot be encoded: %w", toolIndex, toolName, marshalErr)
				}
				if common.GetJsonType(encodedParams) != "object" {
					return fmt.Errorf("tools[%d] function %q parameters must be a JSON object", toolIndex, toolName)
				}
			}
		}
	}

	// 第 6–10 条：systemInstruction/functionResponse 的 part type、tool response
	// 缺 function name、message.role 白名单、tool_calls 的 type/name。
	toolCallIDs := make(map[string]string)
	toolCallCounter := 0
	for messageIndex, message := range request.Messages {
		role := strings.TrimSpace(message.Role)
		if role == "system" || role == "developer" {
			contentParts, parseErr := message.ParseContentStrict()
			if parseErr != nil {
				return fmt.Errorf("messages[%d]: %w", messageIndex, parseErr)
			}
			for contentIndex, part := range contentParts {
				if part.Type != dto.ContentTypeText {
					return fmt.Errorf("messages[%d].content[%d] type %q is not supported in Gemini systemInstruction", messageIndex, contentIndex, part.Type)
				}
			}
			continue
		}
		if role == "tool" || role == "function" {
			name := ""
			if message.Name != nil {
				name = strings.TrimSpace(*message.Name)
			}
			if name == "" {
				if val, exists := toolCallIDs[strings.TrimSpace(message.ToolCallId)]; exists {
					name = val
				}
			}
			if name == "" {
				return fmt.Errorf("tool response function name is required for tool call %q", message.ToolCallId)
			}
			contentParts, parseErr := message.ParseContentStrict()
			if parseErr != nil {
				return fmt.Errorf("messages[%d]: %w", messageIndex, parseErr)
			}
			for contentIndex, part := range contentParts {
				if part.Type != dto.ContentTypeText {
					return fmt.Errorf("messages[%d].content[%d] type %q is not supported in Gemini functionResponse", messageIndex, contentIndex, part.Type)
				}
			}
			continue
		}
		if role != "user" && role != "assistant" && role != "model" {
			return fmt.Errorf("messages[%d] role %q is not supported by Gemini", messageIndex, message.Role)
		}
		toolCalls, parseToolErr := message.ParseToolCallsStrict()
		if parseToolErr != nil {
			return fmt.Errorf("messages[%d]: %w", messageIndex, parseToolErr)
		}
		for callIndex, call := range toolCalls {
			if strings.TrimSpace(call.Type) != "" && strings.TrimSpace(call.Type) != "function" {
				return fmt.Errorf("messages[%d].tool_calls[%d] type %q is not supported by Gemini", messageIndex, callIndex, call.Type)
			}
			callName := strings.TrimSpace(call.Function.Name)
			if callName == "" {
				return fmt.Errorf("messages[%d].tool_calls[%d] function name is required", messageIndex, callIndex)
			}
			toolCallCounter++
			callID := strings.TrimSpace(call.ID)
			if callID == "" {
				callID = fmt.Sprintf("call_%d", toolCallCounter)
			}
			toolCallIDs[callID] = callName
		}
		if _, parseContentErr := message.ParseContentStrict(); parseContentErr != nil {
			return fmt.Errorf("messages[%d]: %w", messageIndex, parseContentErr)
		}
	}
	return nil
}
