package oaichat

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/stretchr/testify/require"
)

// Branch coverage for the strict request rules in to_claude_messages_req.go and
// to_claude_messages_req_strict.go (LOCAL_PATCHES P-4.29 … P-4.33). Every case
// here pins a fail-closed behaviour that used to have no test.

func TestOpenAIChatRequestToClaudeWrapsMessageIndexOnBadToolCalls(t *testing.T) {
	bad := dto.Message{Role: "assistant", Content: "calling"}
	bad.ToolCalls = json.RawMessage(`"not-an-array"`)
	_, err := OpenAIChatRequestToClaudeMessages(context.Background(), nil, hostSemanticsRequest([]dto.Message{
		{Role: "user", Content: "hi"}, bad,
	}))
	require.Error(t, err)
	require.Contains(t, err.Error(), "messages[1]:")
	require.Contains(t, err.Error(), "tool_calls must be an array")
}

func TestOpenAIChatRequestToClaudeStopSequences(t *testing.T) {
	request := hostSemanticsRequest([]dto.Message{{Role: "user", Content: "hi"}})
	request.Stop = 42
	_, err := OpenAIChatRequestToClaudeMessages(context.Background(), nil, request)
	require.Error(t, err)
	require.Contains(t, err.Error(), "stop must be a string or an array of strings")

	request.Stop = "END"
	got, err := OpenAIChatRequestToClaudeMessages(context.Background(), nil, request)
	require.NoError(t, err)
	require.Equal(t, []string{"END"}, got.StopSequences)

	request.Stop = []any{"STOP", "END"}
	got, err = OpenAIChatRequestToClaudeMessages(context.Background(), nil, request)
	require.NoError(t, err)
	require.Equal(t, []string{"STOP", "END"}, got.StopSequences)
}

func TestOpenAIChatRequestToClaudeNormalizesLegacyRoles(t *testing.T) {
	// Empty role becomes user.
	got, err := OpenAIChatRequestToClaudeMessages(context.Background(), nil, hostSemanticsRequest([]dto.Message{
		{Role: "", Content: "hello"},
	}))
	require.NoError(t, err)
	require.Len(t, got.Messages, 1)
	require.Equal(t, "user", got.Messages[0].Role)
	require.Equal(t, "hello", got.Messages[0].Content)

	// Legacy function role becomes tool and merges into the preceding user turn.
	got, err = OpenAIChatRequestToClaudeMessages(context.Background(), nil, hostSemanticsRequest([]dto.Message{
		{Role: "user", Content: "check"},
		{Role: "function", ToolCallId: "call_1", Content: "done"},
	}))
	require.NoError(t, err)
	require.Len(t, got.Messages, 1)
	require.Equal(t, "user", got.Messages[0].Role)
	blocks, ok := got.Messages[0].Content.([]dto.ClaudeMediaMessage)
	require.True(t, ok)
	require.Len(t, blocks, 2)
	require.Equal(t, "text", blocks[0].Type)
	require.Equal(t, "check", blocks[0].GetText())
	require.Equal(t, "tool_result", blocks[1].Type)
	require.Equal(t, "call_1", blocks[1].ToolUseId)
}

func TestOpenAIChatRequestToClaudeRejectsNonTextSystemContent(t *testing.T) {
	_, err := OpenAIChatRequestToClaudeMessages(context.Background(), nil, hostSemanticsRequest([]dto.Message{
		{Role: "system", Content: []dto.MediaContent{{Type: "image_url"}}},
		{Role: "user", Content: "hi"},
	}))
	require.Error(t, err)
	require.Contains(t, err.Error(), `Claude system content type "image_url" is not supported`)
}

// TestClaudeUserContentBlocksShapes covers the normalisation used when a tool
// result is appended to the previous user message's content. Only the string
// and []dto.ClaudeMediaMessage shapes are produced by the converter itself;
// nil, []any and the error branch guard against malformed upstream state.
func TestClaudeUserContentBlocksShapes(t *testing.T) {
	blocks, err := claudeUserContentBlocks(nil)
	require.NoError(t, err)
	require.Empty(t, blocks)

	blocks, err = claudeUserContentBlocks("plain")
	require.NoError(t, err)
	require.Len(t, blocks, 1)
	require.Equal(t, "text", blocks[0].Type)
	require.Equal(t, "plain", blocks[0].GetText())

	input := []dto.ClaudeMediaMessage{{Type: "text", Text: kitutil.GetPointer("a")}}
	blocks, err = claudeUserContentBlocks(input)
	require.NoError(t, err)
	require.Equal(t, input, blocks)

	blocks, err = claudeUserContentBlocks([]any{map[string]any{"type": "text", "text": "b"}})
	require.NoError(t, err)
	require.Len(t, blocks, 1)
	require.Equal(t, "b", blocks[0].GetText())

	_, err = claudeUserContentBlocks(42)
	require.Error(t, err)
	require.Contains(t, err.Error(), "unsupported content type")
}

func TestOpenAIChatRequestToClaudeToolCallValidation(t *testing.T) {
	cases := []struct {
		name     string
		toolCall dto.ToolCallRequest
		wantErr  string
	}{
		{
			name:     "missing id",
			toolCall: dto.ToolCallRequest{Type: "function", Function: dto.FunctionRequest{Name: "lookup", Arguments: "{}"}},
			wantErr:  "tool call requires id and function name",
		},
		{
			name:     "missing name",
			toolCall: dto.ToolCallRequest{ID: "call_1", Type: "function", Function: dto.FunctionRequest{Arguments: "{}"}},
			wantErr:  "tool call requires id and function name",
		},
		{
			name:     "non-function type",
			toolCall: dto.ToolCallRequest{ID: "call_1", Type: "custom", Function: dto.FunctionRequest{Name: "lookup", Arguments: "{}"}},
			wantErr:  `tool call type "custom" is not supported by Claude`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			message := dto.Message{Role: "assistant", Content: "calling"}
			message.SetToolCalls([]dto.ToolCallRequest{tc.toolCall})
			_, err := OpenAIChatRequestToClaudeMessages(context.Background(), nil, hostSemanticsRequest([]dto.Message{
				{Role: "user", Content: "hi"}, message,
			}))
			require.Error(t, err)
			require.Contains(t, err.Error(), tc.wantErr)
		})
	}
}

func TestOpenAIChatRequestToClaudeRejectsResponseFormatJsonSchemaWithoutPayload(t *testing.T) {
	request := hostSemanticsRequest([]dto.Message{{Role: "user", Content: "hi"}})
	request.ResponseFormat = &dto.ResponseFormat{Type: "json_schema"}
	_, err := OpenAIChatRequestToClaudeMessages(context.Background(), nil, request)
	require.Error(t, err)
	require.Contains(t, err.Error(), "response_format.json_schema is required")
}
