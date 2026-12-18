package oaichat

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 阶段 6 Gemini 方向语义对齐补丁（LOCAL_PATCHES P-4.35..P-4.38）：
// 删除 host 旧转换器 CovertOpenAI2Gemini 后，这四组行为由上游转换器承接，
// 其中与旧基线不一致的细节在此钉死。

func geminiConversionInfo() *convmeta.Values {
	return &convmeta.Values{
		UpstreamModelName:   "gemini-2.5-flash",
		ChannelMetaAttached: true,
	}
}

func TestGeminiRequestDerivesIncludeThoughtsFromThinkingBudget(t *testing.T) {
	tests := []struct {
		name  string
		extra string
		want  bool
	}{
		{"positive budget enables thoughts", `{"google":{"thinking_config":{"thinking_budget":2048}}}`, true},
		{"zero budget disables thoughts", `{"google":{"thinking_config":{"thinking_budget":0}}}`, false},
		{"negative budget disables thoughts", `{"google":{"thinking_config":{"thinking_budget":-1}}}`, false},
		{"explicit include_thoughts overrides budget derivation", `{"google":{"thinking_config":{"thinking_budget":2048,"include_thoughts":false}}}`, false},
		{"explicit include_thoughts true with zero budget", `{"google":{"thinking_config":{"thinking_budget":0,"include_thoughts":true}}}`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := OpenAIChatRequestToGeminiGenerateContent(context.Background(), dto.GeneralOpenAIRequest{
				Model:     "gemini-2.5-flash",
				ExtraBody: json.RawMessage(tt.extra),
				Messages:  []dto.Message{{Role: "user", Content: "hi"}},
			}, geminiConversionInfo())
			require.NoError(t, err)
			require.NotNil(t, got.GenerationConfig.ThinkingConfig)
			require.NotNil(t, got.GenerationConfig.ThinkingConfig.IncludeThoughts)
			assert.Equal(t, tt.want, *got.GenerationConfig.ThinkingConfig.IncludeThoughts)
		})
	}
}

func TestGeminiRequestSkipsNonPositiveMaxTokens(t *testing.T) {
	zero := uint(0)
	hundred := uint(100)
	positive := uint(256)
	tests := []struct {
		name        string
		maxComplete *uint
		maxTokens   *uint
		want        *uint
	}{
		{"zero max_completion_tokens falls back to max_tokens", &zero, &hundred, &hundred},
		{"zero max_tokens is omitted", nil, &zero, nil},
		{"positive max_completion_tokens wins", &positive, &hundred, &positive},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := OpenAIChatRequestToGeminiGenerateContent(context.Background(), dto.GeneralOpenAIRequest{
				Model:               "gemini-2.5-flash",
				MaxCompletionTokens: tt.maxComplete,
				MaxTokens:           tt.maxTokens,
				Messages:            []dto.Message{{Role: "user", Content: "hi"}},
			}, geminiConversionInfo())
			require.NoError(t, err)
			if tt.want == nil {
				assert.Nil(t, got.GenerationConfig.MaxOutputTokens)
				return
			}
			require.NotNil(t, got.GenerationConfig.MaxOutputTokens)
			assert.Equal(t, *tt.want, *got.GenerationConfig.MaxOutputTokens)
		})
	}
}

func TestGeminiRequestJoinsSystemTextPartsWithNewline(t *testing.T) {
	got, err := OpenAIChatRequestToGeminiGenerateContent(context.Background(), dto.GeneralOpenAIRequest{
		Model: "gemini-2.5-flash",
		Messages: []dto.Message{
			{Role: "system", Content: []dto.MediaContent{
				{Type: dto.ContentTypeText, Text: "rule1"},
				{Type: dto.ContentTypeText, Text: "rule2"},
			}},
			{Role: "developer", Content: "rule3"},
			{Role: "user", Content: "hi"},
		},
	}, geminiConversionInfo())
	require.NoError(t, err)
	require.NotNil(t, got.SystemInstructions)
	require.Len(t, got.SystemInstructions.Parts, 1)
	assert.Equal(t, "rule1\nrule2\nrule3", got.SystemInstructions.Parts[0].Text)
}

func TestGeminiRequestSkipsSystemMessageWithoutContent(t *testing.T) {
	got, err := OpenAIChatRequestToGeminiGenerateContent(context.Background(), dto.GeneralOpenAIRequest{
		Model: "gemini-2.5-flash",
		Messages: []dto.Message{
			{Role: "system"},
			{Role: "user", Content: "hi"},
		},
	}, geminiConversionInfo())
	require.NoError(t, err)
	assert.Nil(t, got.SystemInstructions)
}

func TestGeminiRequestKeepsContentKeyForNullToolResponse(t *testing.T) {
	toolName := "lookup"
	got, err := OpenAIChatRequestToGeminiGenerateContent(context.Background(), dto.GeneralOpenAIRequest{
		Model: "gemini-2.5-flash",
		Messages: []dto.Message{
			{Role: "assistant", ToolCalls: json.RawMessage(`[{"id":"call_1","type":"function","function":{"name":"lookup","arguments":"{}"}}]`)},
			{Role: "tool", ToolCallId: "call_1", Name: &toolName, Content: "null"},
		},
	}, geminiConversionInfo())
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
	assert.Equal(t, map[string]any{"content": nil}, response.Response)
}
