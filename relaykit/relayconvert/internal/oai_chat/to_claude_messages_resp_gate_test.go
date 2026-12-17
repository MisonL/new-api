package oaichat

import (
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	"github.com/samber/lo"
	"github.com/stretchr/testify/require"
)

func gatedMeta(hook func(string) bool) *convmeta.Values {
	return &convmeta.Values{
		Options: &convmeta.Options{
			RetainReasoningInClaudeResponse: hook,
		},
	}
}

func TestResponseOpenAI2ClaudeSuppressesReasoningWhenGateClosed(t *testing.T) {
	response := &dto.OpenAITextResponse{
		Model: "gpt-test",
		Choices: []dto.OpenAITextResponseChoice{{
			Message: dto.Message{
				Role:             "assistant",
				Content:          "hello",
				ReasoningContent: lo.ToPtr("private reasoning"),
			},
			FinishReason: "stop",
		}},
	}

	meta := gatedMeta(func(string) bool { return false })
	converted := ResponseOpenAI2Claude(response, meta)

	for _, block := range converted.Content {
		require.NotEqual(t, "thinking", block.Type, "reasoning must be suppressed when the gate is closed")
	}
	require.Len(t, converted.Content, 1)
	require.Equal(t, "text", converted.Content[0].Type)
	require.Equal(t, "hello", converted.Content[0].GetText())
}

func TestResponseOpenAI2ClaudeRetainsReasoningWhenGateOpen(t *testing.T) {
	response := &dto.OpenAITextResponse{
		Model: "deepseek-v4-flash",
		Choices: []dto.OpenAITextResponseChoice{{
			Message: dto.Message{
				Role:             "assistant",
				Content:          "hello",
				ReasoningContent: lo.ToPtr("private reasoning"),
			},
			FinishReason: "stop",
		}},
	}

	meta := gatedMeta(func(modelName string) bool { return modelName == "deepseek-v4-flash" })
	converted := ResponseOpenAI2Claude(response, meta)

	require.Len(t, converted.Content, 2)
	require.Equal(t, "thinking", converted.Content[0].Type)
	require.NotNil(t, converted.Content[0].Thinking)
	require.Equal(t, "private reasoning", *converted.Content[0].Thinking)
	require.Equal(t, "text", converted.Content[1].Type)
}

func TestResponseOpenAI2ClaudeNilHookRetainsReasoning(t *testing.T) {
	response := &dto.OpenAITextResponse{
		Model: "gpt-test",
		Choices: []dto.OpenAITextResponseChoice{{
			Message: dto.Message{
				Role:             "assistant",
				Content:          "hello",
				ReasoningContent: lo.ToPtr("private reasoning"),
			},
			FinishReason: "stop",
		}},
	}

	converted := ResponseOpenAI2Claude(response, &convmeta.Values{})

	require.Len(t, converted.Content, 2)
	require.Equal(t, "thinking", converted.Content[0].Type)
}

func TestStreamResponseOpenAI2ClaudeSuppressesReasoningBeforeIndexAllocation(t *testing.T) {
	meta := gatedMeta(func(string) bool { return false })

	first := &dto.ChatCompletionsStreamResponse{
		Id:    "chatcmpl-1",
		Model: "gpt-test",
		Choices: []dto.ChatCompletionsStreamResponseChoice{{
			Delta: dto.ChatCompletionsStreamResponseChoiceDelta{
				ReasoningContent: lo.ToPtr("private reasoning"),
			},
		}},
	}
	events := StreamResponseOpenAI2Claude(first, meta)
	for _, event := range events {
		require.NotEqual(t, "content_block_start", event.Type, "no block may start for suppressed reasoning")
	}

	// A following text chunk must still be emitted at index 0: the suppressed
	// reasoning must not have consumed an index.
	second := &dto.ChatCompletionsStreamResponse{
		Choices: []dto.ChatCompletionsStreamResponseChoice{{
			Delta: dto.ChatCompletionsStreamResponseChoiceDelta{
				Content: lo.ToPtr("hello"),
			},
		}},
	}
	events = StreamResponseOpenAI2Claude(second, meta)
	require.NotEmpty(t, events)
	started := false
	for _, event := range events {
		if event.Type == "content_block_start" {
			started = true
			require.NotNil(t, event.Index)
			require.Equal(t, 0, *event.Index)
			require.Equal(t, "text", event.ContentBlock.Type)
		}
	}
	require.True(t, started, "text block must start after suppressed reasoning")
}

func TestStreamResponseOpenAI2ClaudeKeepsTextInSameChunkWhenReasoningSuppressed(t *testing.T) {
	meta := gatedMeta(func(string) bool { return false })

	chunk := &dto.ChatCompletionsStreamResponse{
		Id:    "chatcmpl-1",
		Model: "gpt-test",
		Choices: []dto.ChatCompletionsStreamResponseChoice{{
			Delta: dto.ChatCompletionsStreamResponseChoiceDelta{
				ReasoningContent: lo.ToPtr("private reasoning"),
				Content:          lo.ToPtr("visible text"),
			},
		}},
	}
	events := StreamResponseOpenAI2Claude(chunk, meta)

	sawText := false
	for _, event := range events {
		if event.Type == "content_block_delta" && event.Delta != nil && event.Delta.Type == "text_delta" {
			sawText = true
			require.Equal(t, "visible text", event.Delta.GetText())
		}
		require.NotEqual(t, "thinking", event.Type)
	}
	require.True(t, sawText, "text sharing the chunk with suppressed reasoning must not be dropped")
}
