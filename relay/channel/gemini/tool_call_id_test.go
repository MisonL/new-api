package gemini

import (
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	relayconvert "github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/stretchr/testify/require"
)

// When Gemini omits functionCall.id, the converter synthesises one from the
// candidate index, a per-call ordinal and a content fingerprint. The stream
// handler then keys its index map by that ID (GeminiChatStreamHandler,
// toolCallIndexByChoice) and treats the second call as a continuation of the
// first -- the client sees one tool call where the model made two, and the
// second call's arguments overwrite the first's.
//
// 9.2.3 第 8 条裁定=保留本地确定性：relaykit 在 ID 为空时生成随机 UUID，会让
// 重放/重试的调用 ID 漂移；生产路径先经 assignGeminiResponseToolCallIDs 预填
// 确定性 ID，relaykit 对已有 ID 原样透传。

func geminiChunkWithCall(name string, args map[string]any) *dto.GeminiChatResponse {
	return &dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{{
			Index: 0,
			Content: dto.GeminiChatContent{
				Role: "model",
				Parts: []dto.GeminiPart{
					{FunctionCall: &dto.FunctionCall{FunctionName: name, Arguments: args}},
				},
			},
		}},
	}
}

// convertGeminiStreamChunkForOpenAI 镜像生产回调（GeminiChatStreamHandler）
// 的批 2 落地形态：严格校验 → 预填确定性 ID → relaykit 转换。
func convertGeminiStreamChunkForOpenAI(response *dto.GeminiChatResponse) (*dto.ChatCompletionsStreamResponse, error) {
	if err := validateGeminiChatResponseForOpenAI(response); err != nil {
		return nil, err
	}
	assignGeminiResponseToolCallIDs(response, true)
	converted, _ := relayconvert.StreamResponseGeminiChat2OpenAI(response)
	return converted, nil
}

// TestStreamGeminiToolCallIDsAreUniqueAcrossChunks is the regression: distinct
// tool calls in distinct chunks must get distinct IDs.
func TestStreamGeminiToolCallIDsAreUniqueAcrossChunks(t *testing.T) {
	first, err := convertGeminiStreamChunkForOpenAI(
		geminiChunkWithCall("lookup", map[string]any{"q": "first"}))
	require.NoError(t, err)
	second, err := convertGeminiStreamChunkForOpenAI(
		geminiChunkWithCall("submit", map[string]any{"q": "second"}))
	require.NoError(t, err)

	require.Len(t, first.Choices, 1)
	require.Len(t, second.Choices, 1)
	require.Len(t, first.Choices[0].Delta.ToolCalls, 1)
	require.Len(t, second.Choices[0].Delta.ToolCalls, 1)

	firstID := first.Choices[0].Delta.ToolCalls[0].ID
	secondID := second.Choices[0].Delta.ToolCalls[0].ID

	require.NotEmpty(t, firstID)
	require.NotEmpty(t, secondID)
	require.NotEqual(t, firstID, secondID,
		"不同 chunk 的两个 functionCall 不得共用同一个合成 ID")
}

// TestStreamGeminiToolCallsWithinOneChunkStayDistinct is the reverse check: the
// ordinal must still separate two calls inside a single chunk.
func TestStreamGeminiToolCallsWithinOneChunkStayDistinct(t *testing.T) {
	response := &dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{{
			Index: 0,
			Content: dto.GeminiChatContent{
				Role: "model",
				Parts: []dto.GeminiPart{
					{FunctionCall: &dto.FunctionCall{FunctionName: "a", Arguments: map[string]any{}}},
					{FunctionCall: &dto.FunctionCall{FunctionName: "b", Arguments: map[string]any{}}},
				},
			},
		}},
	}

	converted, err := convertGeminiStreamChunkForOpenAI(response)
	require.NoError(t, err)
	require.Len(t, converted.Choices[0].Delta.ToolCalls, 2)

	first := converted.Choices[0].Delta.ToolCalls[0]
	second := converted.Choices[0].Delta.ToolCalls[1]
	require.NotEqual(t, first.ID, second.ID, "同一 chunk 内的两个调用必须有不同 ID")
	require.NotNil(t, first.Index)
	require.NotNil(t, second.Index)
	require.Equal(t, 0, *first.Index)
	require.Equal(t, 1, *second.Index)
}

// TestStreamGeminiToolCallKeepsUpstreamID pins that an ID the upstream did send
// is still passed through untouched.
func TestStreamGeminiToolCallKeepsUpstreamID(t *testing.T) {
	response := &dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{{
			Index: 0,
			Content: dto.GeminiChatContent{
				Role: "model",
				Parts: []dto.GeminiPart{
					{FunctionCall: &dto.FunctionCall{
						ID: "call_upstream_given", FunctionName: "lookup", Arguments: map[string]any{},
					}},
				},
			},
		}},
	}

	converted, err := convertGeminiStreamChunkForOpenAI(response)
	require.NoError(t, err)
	require.Equal(t, "call_upstream_given", converted.Choices[0].Delta.ToolCalls[0].ID)
}

// TestStreamGeminiToolCallIDIsDeterministic pins 9.2.3 #8's core property: the
// same input yields the same synthesized ID on repeated conversion, so retries
// and replays see stable tool-call identity.
func TestStreamGeminiToolCallIDIsDeterministic(t *testing.T) {
	chunk := geminiChunkWithCall("lookup", map[string]any{"q": "same"})
	first, err := convertGeminiStreamChunkForOpenAI(chunk)
	require.NoError(t, err)
	second, err := convertGeminiStreamChunkForOpenAI(chunk)
	require.NoError(t, err)

	require.Equal(t,
		first.Choices[0].Delta.ToolCalls[0].ID,
		second.Choices[0].Delta.ToolCalls[0].ID,
		"同一输入两次转换必须得到同一 ID")
}
