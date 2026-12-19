package geminichat

import (
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
)

func geminiCandidate(index int64, finishReason string, parts ...dto.GeminiPart) dto.GeminiChatCandidate {
	candidate := dto.GeminiChatCandidate{
		Index: index,
		Content: dto.GeminiChatContent{
			Role:  "model",
			Parts: parts,
		},
	}
	if finishReason != "" {
		candidate.FinishReason = &finishReason
	}
	return candidate
}

// TestResponseGeminiChat2OpenAIKeepsToolCallFinishReasonPerCandidate keeps the
// tool-call finish reason scoped to the candidate that actually carries a tool
// call. A shared flag would label every later candidate as tool_calls.
func TestResponseGeminiChat2OpenAIKeepsToolCallFinishReasonPerCandidate(t *testing.T) {
	response := &dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{
			geminiCandidate(0, "STOP", dto.GeminiPart{
				FunctionCall: &dto.FunctionCall{
					ID:           "call_1",
					FunctionName: "lookup",
					Arguments:    map[string]any{"q": "x"},
				},
			}),
			geminiCandidate(1, "STOP", dto.GeminiPart{Text: "plain answer"}),
		},
	}

	converted := ResponseGeminiChat2OpenAI("resp_1", 1, response)

	require.NotNil(t, converted)
	require.Len(t, converted.Choices, 2)
	require.Equal(t, "tool_calls", converted.Choices[0].FinishReason)
	require.Equal(t, "stop", converted.Choices[1].FinishReason)
}

// TestGeminiResponseToolCallKeepsEmptyArgumentsObject keeps a tool call whose
// arguments are missing representable: the client has to receive "{}" rather
// than "null".
func TestGeminiResponseToolCallKeepsEmptyArgumentsObject(t *testing.T) {
	call := geminiResponseToolCall(&dto.GeminiPart{
		FunctionCall: &dto.FunctionCall{
			ID:           "call_1",
			FunctionName: "lookup",
		},
	})

	require.NotNil(t, call)
	require.Equal(t, "{}", call.Function.Arguments)
}

// TestUsageFromGeminiMetadataCountsVideoModality keeps the modality
// breakdown consistent with the host builder: VIDEO belongs to the image
// bucket and a prompt made only of images must not be backfilled as text.
func TestUsageFromGeminiMetadataCountsVideoModality(t *testing.T) {
	metadata := &dto.GeminiUsageMetadata{
		PromptTokenCount: 100,
		PromptTokensDetails: []dto.GeminiPromptTokensDetails{
			{Modality: "VIDEO", TokenCount: 60},
			{Modality: "IMAGE", TokenCount: 40},
		},
	}

	usage := UsageFromGeminiMetadata(metadata, 0)

	require.NotNil(t, usage)
	require.Equal(t, 100, usage.PromptTokens)
	require.Equal(t, 100, usage.PromptTokensDetails.ImageTokens)
	require.Equal(t, 0, usage.PromptTokensDetails.TextTokens)
}
