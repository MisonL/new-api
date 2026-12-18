package service

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
)

func TestGeminiRequestConversionRejectsUnknownRoleAndMixedParts(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content dto.GeminiChatContent
		want    string
	}{
		{"unknown_role", dto.GeminiChatContent{Role: "system2", Parts: []dto.GeminiPart{{Text: "hello"}}}, "role"},
		{"mixed_fields", dto.GeminiChatContent{Role: "user", Parts: []dto.GeminiPart{{Text: "hello", InlineData: &dto.GeminiInlineData{MimeType: "image/png", Data: "AA=="}}}}, "multiple content fields"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := GeminiToOpenAIRequest(&dto.GeminiChatRequest{Contents: []dto.GeminiChatContent{tc.content}}, &relaycommon.RelayInfo{})
			require.Error(t, err)
			require.Contains(t, err.Error(), tc.want)
		})
	}
}

func TestGeminiRequestConversionPreservesNormalizedHistory(t *testing.T) {
	req := &dto.GeminiChatRequest{Contents: []dto.GeminiChatContent{
		{Role: " model ", Parts: []dto.GeminiPart{{FunctionCall: &dto.FunctionCall{ID: " call_1 ", FunctionName: " lookup "}}}},
		{Role: " function ", Parts: []dto.GeminiPart{{FunctionResponse: &dto.GeminiFunctionResponse{ID: common.RawMessage(`"call_1"`), Response: map[string]any{"ok": true}}}}},
	}}
	got, err := GeminiToOpenAIRequest(req, &relaycommon.RelayInfo{})
	require.NoError(t, err)
	require.Len(t, got.Messages, 2)
	require.Equal(t, "assistant", got.Messages[0].Role)
	calls := got.Messages[0].ParseToolCalls()
	require.Len(t, calls, 1)
	require.Equal(t, "call_1", calls[0].ID)
	require.Equal(t, "lookup", calls[0].Function.Name)
	require.Equal(t, "{}", calls[0].Function.Arguments)
	require.Equal(t, "call_1", got.Messages[1].ToolCallId)
	require.Equal(t, " model ", req.Contents[0].Role)
	require.Equal(t, " call_1 ", req.Contents[0].Parts[0].FunctionCall.ID)
}

func TestGeminiRequestConversionRejectsUnmatchedOrRepeatedResults(t *testing.T) {
	for _, repeated := range []bool{false, true} {
		t.Run(map[bool]string{false: "unknown_name", true: "repeated_result"}[repeated], func(t *testing.T) {
			result := dto.GeminiPart{FunctionResponse: &dto.GeminiFunctionResponse{Name: "unknown", Response: map[string]any{}}}
			req := &dto.GeminiChatRequest{Contents: []dto.GeminiChatContent{
				{Role: "model", Parts: []dto.GeminiPart{{FunctionCall: &dto.FunctionCall{ID: "call_1", FunctionName: "lookup"}}}},
				{Role: "user", Parts: []dto.GeminiPart{result}},
			}}
			if repeated {
				result.FunctionResponse.Name = "lookup"
				result.FunctionResponse.ID = common.RawMessage(`"call_1"`)
				req.Contents[1].Parts = []dto.GeminiPart{result, result}
			}
			_, err := GeminiToOpenAIRequest(req, &relaycommon.RelayInfo{})
			require.Error(t, err)
		})
	}
}

func TestGeminiRequestConversionPreservesResponseFormat(t *testing.T) {
	for _, schema := range []bool{false, true} {
		req := &dto.GeminiChatRequest{}
		req.GenerationConfig.ResponseMimeType = "application/json"
		if schema {
			req.GenerationConfig.ResponseJsonSchema = common.RawMessage(`{"type":"object","properties":{"answer":{"type":"string"}}}`)
		}
		got, err := GeminiToOpenAIRequest(req, &relaycommon.RelayInfo{})
		require.NoError(t, err)
		require.NotNil(t, got.ResponseFormat)
		if schema {
			require.Equal(t, "json_schema", got.ResponseFormat.Type)
			var format map[string]any
			require.NoError(t, common.Unmarshal(got.ResponseFormat.JsonSchema, &format))
			require.Equal(t, "response", format["name"])
			require.Equal(t, "object", format["schema"].(map[string]any)["type"])
		} else {
			require.Equal(t, "json_object", got.ResponseFormat.Type)
		}
	}
}

func TestGeminiRequestConversionNullSchemaKeepsJsonObject(t *testing.T) {
	req := &dto.GeminiChatRequest{}
	req.GenerationConfig.ResponseMimeType = "application/json"
	req.GenerationConfig.ResponseJsonSchema = common.RawMessage(`null`)
	got, err := GeminiToOpenAIRequest(req, &relaycommon.RelayInfo{})
	require.NoError(t, err)
	require.NotNil(t, got.ResponseFormat)
	require.Equal(t, "json_object", got.ResponseFormat.Type)
}

func TestGeminiRequestConversionFunctionResponseIDDecoding(t *testing.T) {
	base := func() *dto.GeminiChatRequest {
		return &dto.GeminiChatRequest{Contents: []dto.GeminiChatContent{
			{Role: "model", Parts: []dto.GeminiPart{{FunctionCall: &dto.FunctionCall{ID: "call_1", FunctionName: "lookup"}}}},
			{Role: "user", Parts: []dto.GeminiPart{{FunctionResponse: &dto.GeminiFunctionResponse{Name: "lookup", Response: map[string]any{"ok": true}}}}},
		}}
	}

	t.Run("null_id_falls_back_to_name", func(t *testing.T) {
		req := base()
		req.Contents[1].Parts[0].FunctionResponse.ID = common.RawMessage(`null`)
		got, err := GeminiToOpenAIRequest(req, &relaycommon.RelayInfo{})
		require.NoError(t, err)
		require.Len(t, got.Messages, 2)
		require.Equal(t, "call_1", got.Messages[1].ToolCallId)
	})

	t.Run("empty_string_id_falls_back_to_name", func(t *testing.T) {
		req := base()
		req.Contents[1].Parts[0].FunctionResponse.ID = common.RawMessage(`""`)
		got, err := GeminiToOpenAIRequest(req, &relaycommon.RelayInfo{})
		require.NoError(t, err)
		require.Equal(t, "call_1", got.Messages[1].ToolCallId)
	})

	t.Run("numeric_id_rejected", func(t *testing.T) {
		req := base()
		req.Contents[0].Parts[0].FunctionCall.ID = "7"
		req.Contents[1].Parts[0].FunctionResponse.ID = common.RawMessage(`7`)
		_, err := GeminiToOpenAIRequest(req, &relaycommon.RelayInfo{})
		require.Error(t, err)
		require.Contains(t, err.Error(), "must be a string")
	})
}

func TestGeminiRequestConversionPreservesExplicitEmptyThought(t *testing.T) {
	req := &dto.GeminiChatRequest{Contents: []dto.GeminiChatContent{{
		Role: "model",
		Parts: []dto.GeminiPart{
			{Thought: true, Text: ""},
			{FunctionCall: &dto.FunctionCall{ID: "call_1", FunctionName: "lookup"}},
		},
	}}}
	got, err := GeminiToOpenAIRequest(req, &relaycommon.RelayInfo{})
	require.NoError(t, err)
	require.Len(t, got.Messages, 1)
	require.NotNil(t, got.Messages[0].ReasoningContent)
	require.Equal(t, "", *got.Messages[0].ReasoningContent)
}

func TestGeminiRequestConversionRejectsUnrepresentablePartsAndArguments(t *testing.T) {
	for _, part := range []dto.GeminiPart{
		{},
		{InlineData: &dto.GeminiInlineData{}},
		{FileData: &dto.GeminiFileData{}},
		{FunctionCall: &dto.FunctionCall{FunctionName: "lookup", Arguments: []any{1}}},
		{FunctionCall: &dto.FunctionCall{FunctionName: "lookup", Arguments: "not-json"}},
		{ExecutableCode: &dto.GeminiPartExecutableCode{Code: "x"}},
	} {
		req := &dto.GeminiChatRequest{Contents: []dto.GeminiChatContent{{Role: "user", Parts: []dto.GeminiPart{part}}}}
		_, err := GeminiToOpenAIRequest(req, &relaycommon.RelayInfo{})
		require.Error(t, err)
	}
}
