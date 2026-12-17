package claudemessages

import (
	"context"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	"github.com/samber/lo"
	"github.com/stretchr/testify/require"
)

func deepSeekMeta(model string) *convmeta.Values {
	return &convmeta.Values{
		OriginModelName: model,
		Options: &convmeta.Options{
			IsDeepSeekModel: func(modelName string) bool {
				return strings.Contains(modelName, "deepseek")
			},
		},
	}
}

func claudeRequestWithContent(model string, role string, blocks ...dto.ClaudeMediaMessage) dto.ClaudeRequest {
	return dto.ClaudeRequest{
		Model: model,
		Messages: []dto.ClaudeMessage{
			{Role: role, Content: blocks},
		},
	}
}

func TestClaudeMessagesRequestToOpenAIChatMapsThinkingToReasoningContent(t *testing.T) {
	request := claudeRequestWithContent("claude-x",
		"assistant",
		dto.ClaudeMediaMessage{Type: "thinking", Thinking: lo.ToPtr("step one")},
		dto.ClaudeMediaMessage{Type: "thinking", Thinking: lo.ToPtr("step two")},
		dto.ClaudeMediaMessage{Type: "text", Text: lo.ToPtr("answer")},
	)

	got, err := ClaudeMessagesRequestToOpenAIChat(context.Background(), request, nil)
	require.NoError(t, err)
	require.Len(t, got.Messages, 1)
	require.Equal(t, "step one\nstep two", got.Messages[0].GetReasoningContent())
	require.Equal(t, "answer", got.Messages[0].StringContent())
}

func TestClaudeMessagesRequestToOpenAIChatSkipsNonAssistantThinking(t *testing.T) {
	request := claudeRequestWithContent("claude-x",
		"user",
		dto.ClaudeMediaMessage{Type: "thinking", Thinking: lo.ToPtr("user text")},
		dto.ClaudeMediaMessage{Type: "redacted_thinking", Data: "cipher"},
		dto.ClaudeMediaMessage{Type: "text", Text: lo.ToPtr("hello")},
	)

	got, err := ClaudeMessagesRequestToOpenAIChat(context.Background(), request, nil)
	require.NoError(t, err)
	require.Len(t, got.Messages, 1)
	require.Empty(t, got.Messages[0].GetReasoningContent())
	require.Equal(t, "hello", got.Messages[0].StringContent())
}

func TestClaudeMessagesRequestToOpenAIChatRejectsOpaqueThinking(t *testing.T) {
	request := claudeRequestWithContent("claude-x",
		"assistant",
		dto.ClaudeMediaMessage{Type: "thinking", Signature: "opaque-signature"},
	)

	_, err := ClaudeMessagesRequestToOpenAIChat(context.Background(), request, nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), "opaque thinking state")
	require.Contains(t, err.Error(), "messages[0].content[0]")
}

func TestClaudeMessagesRequestToOpenAIChatAllowsDeepSeekOpaqueSignature(t *testing.T) {
	request := claudeRequestWithContent("deepseek-v4-flash",
		"assistant",
		dto.ClaudeMediaMessage{Type: "thinking", Signature: "uuid-like-signature"},
		dto.ClaudeMediaMessage{Type: "text", Text: lo.ToPtr("answer")},
	)

	got, err := ClaudeMessagesRequestToOpenAIChat(context.Background(), request, deepSeekMeta("deepseek-v4-flash"))
	require.NoError(t, err)
	require.Len(t, got.Messages, 1)
	require.Equal(t, "answer", got.Messages[0].StringContent())
}

func TestClaudeMessagesRequestToOpenAIChatRejectsRedactedThinking(t *testing.T) {
	request := claudeRequestWithContent("claude-x",
		"assistant",
		dto.ClaudeMediaMessage{Type: "redacted_thinking", Data: "cipher"},
	)

	_, err := ClaudeMessagesRequestToOpenAIChat(context.Background(), request, nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), "redacted_thinking")
}

func TestClaudeMessagesRequestToOpenAIChatRejectsUnknownBlockType(t *testing.T) {
	request := claudeRequestWithContent("claude-x",
		"assistant",
		dto.ClaudeMediaMessage{Type: "mystery_block"},
	)

	_, err := ClaudeMessagesRequestToOpenAIChat(context.Background(), request, nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), `unsupported type "mystery_block"`)
}

func TestClaudeMessagesRequestToOpenAIChatSplitsThinkTagsForDeepSeek(t *testing.T) {
	request := claudeRequestWithContent("deepseek-v4-flash",
		"assistant",
		dto.ClaudeMediaMessage{Type: "text", Text: lo.ToPtr("<think>hidden step</think>visible answer")},
	)

	got, err := ClaudeMessagesRequestToOpenAIChat(context.Background(), request, deepSeekMeta("deepseek-v4-flash"))
	require.NoError(t, err)
	require.Len(t, got.Messages, 1)
	require.Equal(t, "hidden step", got.Messages[0].GetReasoningContent())
	require.Equal(t, "visible answer", got.Messages[0].StringContent())
}

func TestClaudeMessagesRequestToOpenAIChatKeepsThinkTagsForNonDeepSeek(t *testing.T) {
	request := claudeRequestWithContent("claude-x",
		"assistant",
		dto.ClaudeMediaMessage{Type: "text", Text: lo.ToPtr("<think>visible</think>answer")},
	)

	got, err := ClaudeMessagesRequestToOpenAIChat(context.Background(), request, deepSeekMeta("claude-x"))
	require.NoError(t, err)
	require.Len(t, got.Messages, 1)
	require.Empty(t, got.Messages[0].GetReasoningContent())
	require.Equal(t, "<think>visible</think>answer", got.Messages[0].StringContent())
}

func TestClaudeMessagesRequestToOpenAIResponsesMapsThinkingToReasoningItem(t *testing.T) {
	request := claudeRequestWithContent("claude-x",
		"assistant",
		dto.ClaudeMediaMessage{Type: "thinking", Thinking: lo.ToPtr("step one")},
		dto.ClaudeMediaMessage{Type: "text", Text: lo.ToPtr("answer")},
	)

	got, err := ClaudeMessagesRequestToOpenAIResponses(context.Background(), request, nil)
	require.NoError(t, err)
	require.NotEmpty(t, got.Input)
	require.Contains(t, string(got.Input), `"reasoning_text"`)
	require.Contains(t, string(got.Input), "step one")
}

func TestClaudeMessagesRequestToOpenAIResponsesRejectsOpaqueThinking(t *testing.T) {
	request := claudeRequestWithContent("claude-x",
		"assistant",
		dto.ClaudeMediaMessage{Type: "thinking", Signature: "opaque-signature"},
	)

	_, err := ClaudeMessagesRequestToOpenAIResponses(context.Background(), request, nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), "opaque thinking state")
}
