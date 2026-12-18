package gemini

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 阶段 6 评审补丁（LOCAL_PATCHES P-4.34..P-4.38）在生产入口
// （guard + service.ConvertRequest）上钉住的 Gemini 方向语义；这些行为来自
// 被删除的旧 CovertOpenAI2Gemini 基线，与上游转换器的默认形态不同。

func TestConvertOpenAIRequestRejectsOpaqueChatToolChoice(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())

	for _, choice := range []any{"sometimes", map[string]any{"type": "message"}} {
		request := dto.GeneralOpenAIRequest{
			Model:      "gemini-test",
			ToolChoice: choice,
			Messages:   []dto.Message{{Role: "user", Content: "hi"}},
		}
		_, err := convertOpenAIRequestUsingAdaptor(c, request, nil)
		require.Error(t, err)
		require.Contains(t, err.Error(), "tool_choice")
	}
}

func TestConvertOpenAIRequestDerivesIncludeThoughtsFromThinkingBudget(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())

	request := dto.GeneralOpenAIRequest{
		Model:     "gemini-test",
		ExtraBody: json.RawMessage(`{"google":{"thinking_config":{"thinking_budget":2048}}}`),
		Messages:  []dto.Message{{Role: "user", Content: "hi"}},
	}
	got, err := convertOpenAIRequestUsingAdaptor(c, request, nil)
	require.NoError(t, err)
	require.NotNil(t, got.GenerationConfig.ThinkingConfig)
	require.NotNil(t, got.GenerationConfig.ThinkingConfig.IncludeThoughts)
	require.True(t, *got.GenerationConfig.ThinkingConfig.IncludeThoughts)
}

func TestConvertOpenAIRequestSkipsZeroMaxTokens(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())

	zero := uint(0)
	request := dto.GeneralOpenAIRequest{
		Model:     "gemini-test",
		MaxTokens: &zero,
		Messages:  []dto.Message{{Role: "user", Content: "hi"}},
	}
	got, err := convertOpenAIRequestUsingAdaptor(c, request, nil)
	require.NoError(t, err)
	require.Nil(t, got.GenerationConfig.MaxOutputTokens)

	hundred := uint(100)
	request = dto.GeneralOpenAIRequest{
		Model:               "gemini-test",
		MaxCompletionTokens: &zero,
		MaxTokens:           &hundred,
		Messages:            []dto.Message{{Role: "user", Content: "hi"}},
	}
	got, err = convertOpenAIRequestUsingAdaptor(c, request, nil)
	require.NoError(t, err)
	require.NotNil(t, got.GenerationConfig.MaxOutputTokens)
	require.Equal(t, hundred, *got.GenerationConfig.MaxOutputTokens)
}

func TestConvertOpenAIRequestJoinsSystemTextPartsWithNewline(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())

	request := dto.GeneralOpenAIRequest{
		Model: "gemini-test",
		Messages: []dto.Message{
			{Role: "system", Content: []dto.MediaContent{
				{Type: dto.ContentTypeText, Text: "rule1"},
				{Type: dto.ContentTypeText, Text: "rule2"},
			}},
			{Role: "user", Content: "hi"},
		},
	}
	got, err := convertOpenAIRequestUsingAdaptor(c, request, nil)
	require.NoError(t, err)
	require.NotNil(t, got.SystemInstructions)
	require.Len(t, got.SystemInstructions.Parts, 1)
	require.Equal(t, "rule1\nrule2", got.SystemInstructions.Parts[0].Text)
}

func TestConvertOpenAIRequestKeepsContentKeyForNullToolResponse(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())

	toolName := "lookup"
	request := dto.GeneralOpenAIRequest{
		Model: "gemini-test",
		Messages: []dto.Message{
			{Role: "assistant", ToolCalls: json.RawMessage(`[{"id":"call_1","type":"function","function":{"name":"lookup","arguments":"{}"}}]`)},
			{Role: "tool", ToolCallId: "call_1", Name: &toolName, Content: "null"},
		},
	}
	got, err := convertOpenAIRequestUsingAdaptor(c, request, nil)
	require.NoError(t, err)
	var response *dto.GeminiFunctionResponse
	for _, content := range got.Contents {
		for _, part := range content.Parts {
			if part.FunctionResponse != nil {
				response = part.FunctionResponse
			}
		}
	}
	require.NotNil(t, response)
	require.Equal(t, map[string]any{"content": nil}, response.Response)
}
