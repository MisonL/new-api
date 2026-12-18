package gemini

import (
	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestGeminiAdaptorNormalizesToolDefinitionsWithoutMutatingRequest(t *testing.T) {
	request := &dto.GeneralOpenAIRequest{Model: "gemini-2.5-flash", Tools: []dto.ToolCallRequest{{Type: " function ", Function: dto.FunctionRequest{Name: " lookup ", Parameters: map[string]any{"type": "object"}}}}, Messages: []dto.Message{{Role: "user", Content: "hello"}}}
	result, err := (&Adaptor{}).ConvertOpenAIRequest(nil, &relaycommon.RelayInfo{}, request)
	require.NoError(t, err)
	converted := result.(*dto.GeminiChatRequest)
	declarations, err := common.Any2Type[[]dto.FunctionRequest](converted.GetTools()[0].FunctionDeclarations)
	require.NoError(t, err)
	require.Equal(t, "lookup", declarations[0].Name)
	require.Equal(t, " function ", request.Tools[0].Type)
	require.Equal(t, " lookup ", request.Tools[0].Function.Name)
}

func TestGeminiAdaptorBackfillsEmptyToolResponseName(t *testing.T) {
	empty := ""
	request := &dto.GeneralOpenAIRequest{Model: "gemini-2.5-flash", Messages: []dto.Message{
		{Role: "assistant", ToolCalls: common.RawMessage(`[{"id":" call_1 ","type":"function","function":{"name":"lookup","arguments":"{}"}}]`)},
		{Role: "tool", ToolCallId: " call_1 ", Name: &empty, Content: "ok"},
	}}
	result, err := (&Adaptor{}).ConvertOpenAIRequest(nil, &relaycommon.RelayInfo{}, request)
	require.NoError(t, err)
	converted := result.(*dto.GeminiChatRequest)
	require.Len(t, converted.Contents, 2)
	response := converted.Contents[1].Parts[0].FunctionResponse
	require.NotNil(t, response)
	require.Equal(t, "lookup", response.Name)
	require.Equal(t, `"call_1"`, string(response.ID))
}

func TestGeminiAdaptorRejectsInvalidRequestMatrix(t *testing.T) {
	cases := []struct {
		name    string
		request dto.GeneralOpenAIRequest
	}{
		{"stop_limit", dto.GeneralOpenAIRequest{Stop: []string{"1", "2", "3", "4", "5", "6"}}},
		{"tool_type", dto.GeneralOpenAIRequest{Tools: []dto.ToolCallRequest{{Type: "custom", Function: dto.FunctionRequest{Name: "f"}}}}},
		{"unknown_role", dto.GeneralOpenAIRequest{Messages: []dto.Message{{Role: "developer_tool", Content: "hi"}}}},
		{"missing_name", dto.GeneralOpenAIRequest{Tools: []dto.ToolCallRequest{{Type: "function"}}}},
		{"duplicate_name", dto.GeneralOpenAIRequest{Tools: []dto.ToolCallRequest{{Function: dto.FunctionRequest{Name: "f"}}, {Function: dto.FunctionRequest{Name: "f"}}}}},
		{"non_object_schema", dto.GeneralOpenAIRequest{Tools: []dto.ToolCallRequest{{Function: dto.FunctionRequest{Name: "f", Parameters: []any{1}}}}}},
		{"tool_call_type", dto.GeneralOpenAIRequest{Messages: []dto.Message{{Role: "assistant", ToolCalls: common.RawMessage(`[{"id":"c","type":"custom","function":{"name":"f"}}]`)}}}},
		{"tool_call_name", dto.GeneralOpenAIRequest{Messages: []dto.Message{{Role: "assistant", ToolCalls: common.RawMessage(`[{"id":"c","type":"function","function":{"name":""}}]`)}}}},
		{"empty_file", dto.GeneralOpenAIRequest{Messages: []dto.Message{{Role: "user", Content: []dto.MediaContent{{Type: dto.ContentTypeFile, File: &dto.MessageFile{}}}}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := (&Adaptor{}).ConvertOpenAIRequest(nil, &relaycommon.RelayInfo{}, &tc.request)
			require.Error(t, err)
		})
	}
}
