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

// functionCall part 是原子的：参数已聚合完整的工具调用不会单发一帧，而是与
// choice 的 finishReason 同帧下发。宿主基线是「参数完整即单发 functionCall」
// （事件框 6→5，见 docs/reviews/CR-RELAYKIT-STAGE4-BATCH2-2026-12-18.md 的
// golden 重录段），本用例钉住迁移后的帧位，防止回退成基线形态。
func TestGeminiStreamStateEmitsToolCallOnlyInFinishFrame(t *testing.T) {
	state := NewChatToGeminiStreamState()
	frames, err := state.ConvertChunk(&dto.ChatCompletionsStreamResponse{
		Choices: []dto.ChatCompletionsStreamResponseChoice{{Delta: dto.ChatCompletionsStreamResponseChoiceDelta{
			ToolCalls: []dto.ToolCallResponse{{ID: "call_1", Function: dto.FunctionResponse{Name: "read", Arguments: `{"path":"/tmp/a"}`}}},
		}}},
	}, nil)
	require.NoError(t, err)
	require.Empty(t, frames, "参数完整的工具调用不应单发一帧")

	finish := "tool_calls"
	frames, err = state.ConvertChunk(&dto.ChatCompletionsStreamResponse{
		Choices: []dto.ChatCompletionsStreamResponseChoice{{FinishReason: &finish}},
	}, nil)
	require.NoError(t, err)
	require.Len(t, frames, 1)
	require.Len(t, frames[0].Candidates, 1)
	candidate := frames[0].Candidates[0]
	require.NotNil(t, candidate.FinishReason)
	require.Equal(t, "STOP", *candidate.FinishReason)
	require.Len(t, candidate.Content.Parts, 1)
	part := candidate.Content.Parts[0]
	require.NotNil(t, part.FunctionCall)
	require.Equal(t, "call_1", part.FunctionCall.ID)
	require.Equal(t, "read", part.FunctionCall.FunctionName)
	require.Equal(t, map[string]any{"path": "/tmp/a"}, part.FunctionCall.Arguments)
}
