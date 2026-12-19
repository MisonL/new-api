package service

import (
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// §9.1 第 2 条与批 3 补充裁定=保留本地严格性：OpenAI→Claude 非流式响应在
// 调 relaykit 之前由宿主校验。这些用例同时钉住 ValidateOpenAITextResponseForClaude
// 本身与它在 ConvertResponse 包装层里的接线。

func claudeTextResponse(message dto.Message, finishReason string) *dto.OpenAITextResponse {
	return &dto.OpenAITextResponse{
		Choices: []dto.OpenAITextResponseChoice{
			{Index: 0, Message: message, FinishReason: finishReason},
		},
	}
}

func TestValidateOpenAITextResponseForClaudeAcceptsNormalResponse(t *testing.T) {
	response := claudeTextResponse(dto.Message{Role: "assistant", Content: "hello"}, "stop")
	require.NoError(t, ValidateOpenAITextResponseForClaude(response))

	result, err := ConvertResponse(nil, &relaycommon.RelayInfo{}, types.RelayFormatClaude, response)
	require.NoError(t, err)
	require.NotNil(t, result)
}

func TestValidateOpenAITextResponseForClaudeRejectsMultipleChoices(t *testing.T) {
	response := &dto.OpenAITextResponse{
		Choices: []dto.OpenAITextResponseChoice{
			{Index: 0, Message: dto.Message{Role: "assistant", Content: "a"}, FinishReason: "stop"},
			{Index: 1, Message: dto.Message{Role: "assistant", Content: "b"}, FinishReason: "stop"},
		},
	}
	err := ValidateOpenAITextResponseForClaude(response)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "multiple choices")

	// 包装层接线：多 choice 必须在这个入口就报错，而不是在 relaykit 里被静默拼接。
	_, err = ConvertResponse(nil, &relaycommon.RelayInfo{}, types.RelayFormatClaude, response)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "multiple choices")
}

func TestValidateOpenAITextResponseForClaudeRejectsNonTextContentParts(t *testing.T) {
	message := dto.Message{Role: "assistant"}
	message.SetMediaContent([]dto.MediaContent{
		{Type: dto.ContentTypeText, Text: "text part"},
		{Type: dto.ContentTypeImageURL, ImageUrl: &dto.MessageImageUrl{Url: "data:image/png;base64,AAAA"}},
	})
	err := ValidateOpenAITextResponseForClaude(claudeTextResponse(message, "stop"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not supported by Claude")
}

func TestValidateOpenAITextResponseForClaudeAcceptsTextOnlyContentParts(t *testing.T) {
	message := dto.Message{Role: "assistant"}
	message.SetMediaContent([]dto.MediaContent{
		{Type: dto.ContentTypeText, Text: "first"},
		{Type: dto.ContentTypeText, Text: "second"},
	})
	require.NoError(t, ValidateOpenAITextResponseForClaude(claudeTextResponse(message, "stop")))
}

func TestValidateOpenAITextResponseForClaudeRejectsIncompleteToolCalls(t *testing.T) {
	message := dto.Message{Role: "assistant"}
	message.SetToolCalls([]dto.ToolCallRequest{
		{ID: "call_1", Type: "function", Function: dto.FunctionRequest{Name: "lookup", Arguments: "{}"}},
		{ID: "", Type: "function", Function: dto.FunctionRequest{Name: "read", Arguments: "{}"}},
	})
	err := ValidateOpenAITextResponseForClaude(claudeTextResponse(message, "tool_calls"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "requires id and function name")
}

func TestValidateOpenAITextResponseForClaudeRejectsMalformedToolArguments(t *testing.T) {
	message := dto.Message{Role: "assistant"}
	message.SetToolCalls([]dto.ToolCallRequest{
		{ID: "call_1", Type: "function", Function: dto.FunctionRequest{Name: "lookup", Arguments: "{not-json"}},
	})
	err := ValidateOpenAITextResponseForClaude(claudeTextResponse(message, "tool_calls"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "must be a JSON object")
}

// 值形态的响应在 relaykit 的格式推断里同样被识别为 OpenAI 响应（见
// relaykit/relayconvert/response_registry.go 的 inferResponseRelayFormat），
// 因此包装层的严格校验不能只认指针：值传参的调用点以前会因为类型断言失败
// 而绕过校验，多 choice 的响应会被静默转换。
func TestValidateOpenAITextResponseForClaudeRejectsMultipleChoicesInValueForm(t *testing.T) {
	response := dto.OpenAITextResponse{
		Choices: []dto.OpenAITextResponseChoice{
			{Index: 0, Message: dto.Message{Role: "assistant", Content: "a"}, FinishReason: "stop"},
			{Index: 1, Message: dto.Message{Role: "assistant", Content: "b"}, FinishReason: "stop"},
		},
	}
	_, err := ConvertResponse(nil, &relaycommon.RelayInfo{}, types.RelayFormatClaude, response)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "multiple choices")
}
