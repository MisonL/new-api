package oaichat

import (
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
)

func TestGeminiStreamStateEmitsUsageBeforeChoiceCompletion(t *testing.T) {
	state := NewChatToGeminiStreamState()
	usage := &dto.Usage{PromptTokens: 7, CompletionTokens: 3, TotalTokens: 10}
	frames, err := state.ConvertChunk(&dto.ChatCompletionsStreamResponse{Usage: usage}, nil)
	require.NoError(t, err)
	require.Len(t, frames, 1)
	require.Empty(t, frames[0].Candidates)
	require.Equal(t, 10, frames[0].UsageMetadata.TotalTokenCount)

	stillStreaming := "still streaming"
	frames, err = state.ConvertChunk(&dto.ChatCompletionsStreamResponse{
		Choices: []dto.ChatCompletionsStreamResponseChoice{{Delta: dto.ChatCompletionsStreamResponseChoiceDelta{Content: &stillStreaming}}},
	}, nil)
	require.NoError(t, err)
	require.Len(t, frames, 1)
	require.Equal(t, "still streaming", frames[0].Candidates[0].Content.Parts[0].Text)
}

func TestGeminiStreamStateRejectsIncompleteAccumulatedArguments(t *testing.T) {
	state := NewChatToGeminiStreamState()
	_, err := state.ConvertChunk(&dto.ChatCompletionsStreamResponse{
		Choices: []dto.ChatCompletionsStreamResponseChoice{{Delta: dto.ChatCompletionsStreamResponseChoiceDelta{
			ToolCalls: []dto.ToolCallResponse{{ID: "call_1", Function: dto.FunctionResponse{Name: "read", Arguments: `{"path":`}}},
		}}},
	}, nil)
	require.NoError(t, err)
	finish := "tool_calls"
	_, err = state.ConvertChunk(&dto.ChatCompletionsStreamResponse{
		Choices: []dto.ChatCompletionsStreamResponseChoice{{FinishReason: &finish}},
	}, nil)
	require.ErrorContains(t, err, "complete JSON object")
}
