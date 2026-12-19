package relayconvert

import (
	"context"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/require"
)

// TestGeminiChatStreamChunkWithoutUsageMetadataCarriesNoUsage keeps the
// registry path consistent with the stateless converter: a chunk without usage
// metadata must not publish a locally estimated prompt count as usage.
func TestGeminiChatStreamChunkWithoutUsageMetadataCarriesNoUsage(t *testing.T) {
	state, err := NewResponseStreamState(types.RelayFormatGemini, types.RelayFormatOpenAI, ResponseStreamOptions{})
	require.NoError(t, err)
	chunk := &dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{{
			Index: 0,
			Content: dto.GeminiChatContent{
				Role:  "model",
				Parts: []dto.GeminiPart{{Text: "hello"}},
			},
		}},
	}

	info := &convmeta.Values{EstimatePromptTokens: 42}
	results, err := ConvertStreamResponseChunk(context.Background(), info, state, chunk)
	require.NoError(t, err)
	require.NotEmpty(t, results)
	for _, result := range results {
		stream, ok := result.Value.(*dto.ChatCompletionsStreamResponse)
		require.True(t, ok)
		require.Nil(t, stream.Usage, "a chunk without usage metadata must not carry a usage estimate")
	}
}

// TestGeminiChatStreamChunkWithUsageMetadataKeepsReportedUsage pins the other
// half: when the upstream does report usage metadata, the chunk carries it.
func TestGeminiChatStreamChunkWithUsageMetadataKeepsReportedUsage(t *testing.T) {
	state, err := NewResponseStreamState(types.RelayFormatGemini, types.RelayFormatOpenAI, ResponseStreamOptions{})
	require.NoError(t, err)
	chunk := &dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{{
			Index: 0,
			Content: dto.GeminiChatContent{
				Role:  "model",
				Parts: []dto.GeminiPart{{Text: "hello"}},
			},
		}},
		UsageMetadata: dto.GeminiUsageMetadata{
			PromptTokenCount:     10,
			CandidatesTokenCount: 4,
			TotalTokenCount:      14,
		},
	}

	results, err := ConvertStreamResponseChunk(context.Background(), nil, state, chunk)
	require.NoError(t, err)
	var found *dto.ChatCompletionsStreamResponse
	for _, result := range results {
		stream, ok := result.Value.(*dto.ChatCompletionsStreamResponse)
		require.True(t, ok)
		if stream.Usage != nil {
			found = stream
		}
	}
	require.NotNil(t, found, "reported usage metadata must reach the chunk")
	require.Equal(t, 10, found.Usage.PromptTokens)
	require.Equal(t, 4, found.Usage.CompletionTokens)
}
