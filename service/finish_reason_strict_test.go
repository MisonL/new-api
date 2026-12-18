package service

import (
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/stretchr/testify/require"
)

// finish_reason 的严格语义由宿主在调 relaykit 之前保证（设计稿 12.11.3 定案 B）。
// 这些用例把「归一后 relaykit 的输出与本地严格函数逐字一致」钉住——
// 单独测归一函数只能证明它改了什么，证明不了改完之后的输出。

func textResponse(finishReason string) *dto.OpenAITextResponse {
	return &dto.OpenAITextResponse{
		Choices: []dto.OpenAITextResponseChoice{
			{Index: 0, FinishReason: finishReason},
		},
	}
}

func streamResponse(finishReason *string) *dto.ChatCompletionsStreamResponse {
	return &dto.ChatCompletionsStreamResponse{
		Choices: []dto.ChatCompletionsStreamResponseChoice{
			{Index: 0, FinishReason: finishReason},
		},
	}
}

func TestNormalizeOpenAIFinishReasonsForClaudeMatchesLocalStrictOutput(t *testing.T) {
	cases := []struct {
		name   string
		reason string
	}{
		{"空串", ""},
		{"带首尾空白", " stop "},
		{"function_call", "function_call"},
		{"stop", "stop"},
		{"length", "length"},
		{"content_filter", "content_filter"},
		{"tool_calls", "tool_calls"},
		{"stop_sequence", "stop_sequence"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			response := textResponse(c.reason)
			require.NoError(t, NormalizeOpenAIFinishReasonsForClaude(response))

			want, err := stopReasonOpenAI2ClaudeStrict(c.reason)
			require.NoError(t, err)

			claudeResponse := relayconvert.ResponseOpenAI2Claude(response, nil)
			require.Equal(t, want, claudeResponse.StopReason)
		})
	}
}

func TestNormalizeOpenAIFinishReasonsForClaudeRejectsUnknownReason(t *testing.T) {
	response := textResponse("unknown_reason")
	err := NormalizeOpenAIFinishReasonsForClaude(response)
	require.Error(t, err)
	require.Contains(t, err.Error(), "unknown_reason")
}

func TestNormalizeOpenAIFinishReasonsForClaudeStreamKeepsEmptyReasonUntouched(t *testing.T) {
	empty := ""
	response := streamResponse(&empty)
	require.NoError(t, NormalizeOpenAIFinishReasonsForClaudeStream(response))
	// 空串不得改写成非空：流式的终止判定依赖 FinishReason != ""。
	require.Equal(t, "", *response.Choices[0].FinishReason)

	nilReason := streamResponse(nil)
	require.NoError(t, NormalizeOpenAIFinishReasonsForClaudeStream(nilReason))
	require.Nil(t, nilReason.Choices[0].FinishReason)
}

func TestNormalizeOpenAIFinishReasonsForClaudeStreamNormalizesNonEmptyReasons(t *testing.T) {
	functionCall := "function_call"
	response := streamResponse(&functionCall)
	require.NoError(t, NormalizeOpenAIFinishReasonsForClaudeStream(response))
	require.Equal(t, "tool_calls", *response.Choices[0].FinishReason)

	blanked := " stop "
	blankedResponse := streamResponse(&blanked)
	require.NoError(t, NormalizeOpenAIFinishReasonsForClaudeStream(blankedResponse))
	require.Equal(t, "stop", *blankedResponse.Choices[0].FinishReason)
}

func TestNormalizeOpenAIFinishReasonsForClaudeStreamRejectsUnknownReason(t *testing.T) {
	unknown := "unknown_reason"
	response := streamResponse(&unknown)
	err := NormalizeOpenAIFinishReasonsForClaudeStream(response)
	require.Error(t, err)
	require.Contains(t, err.Error(), "unknown_reason")
}

func TestNormalizeOpenAIFinishReasonsForGeminiValidatesWithoutRewriting(t *testing.T) {
	for _, reason := range []string{"", "stop", "tool_calls", "function_call", "length", "content_filter"} {
		response := textResponse(reason)
		require.NoError(t, NormalizeOpenAIFinishReasonsForGemini(response))
		// 除 TrimSpace 外不改写：改写成 Gemini 词汇会被 relaykit 再映射一次而丢语义。
		require.Equal(t, reason, response.Choices[0].FinishReason)
	}
	// 批 3 裁定：首尾空白归一（relaykit 非流式开关按原串匹配，空白值会落 default -> STOP）。
	blanked := textResponse(" length ")
	require.NoError(t, NormalizeOpenAIFinishReasonsForGemini(blanked))
	require.Equal(t, "length", blanked.Choices[0].FinishReason)
}

func TestNormalizeOpenAIFinishReasonsForGeminiRejectsUnknownReason(t *testing.T) {
	response := textResponse("unknown_reason")
	err := NormalizeOpenAIFinishReasonsForGemini(response)
	require.Error(t, err)
	require.Contains(t, err.Error(), "unknown_reason")

	unknown := "unknown_reason"
	stream := streamResponse(&unknown)
	err = NormalizeOpenAIFinishReasonsForGeminiStream(stream)
	require.Error(t, err)
	require.Contains(t, err.Error(), "unknown_reason")
}

func TestGeminiNormalizedReasonsKeepRelaykitMapping(t *testing.T) {
	// 归一后 relaykit 的 Gemini 映射结果必须与本地严格函数逐值相同。
	for _, reason := range []string{"", "stop", "tool_calls", "function_call", "length", "content_filter", " length ", " content_filter "} {
		response := textResponse(reason)
		require.NoError(t, NormalizeOpenAIFinishReasonsForGemini(response))

		want, err := openAIFinishReasonToGemini(reason)
		require.NoError(t, err)

		geminiResponse := relayconvert.ResponseOpenAI2Gemini(response, nil)
		require.NotNil(t, geminiResponse.Candidates[0].FinishReason)
		require.Equal(t, want, *geminiResponse.Candidates[0].FinishReason)
	}
}

// ---- Claude→OpenAI 方向（处置清单第 17 项，9.2.2 的 a–e 裁定=保留本地严格语义） ----

func TestStopReasonClaude2OpenAIStrictKeepsLocalSemantics(t *testing.T) {
	// a) 未知值报错；b) 空串 -> stop；c) TrimSpace+ToLower；d) model_context_window_exceeded
	// -> length；e) pause_turn -> stop（本地语义，非 relaykit 的 length）。
	valid := map[string]string{
		"":                              "stop",
		"  ":                            "stop",
		" END_TURN ":                    "stop",
		"end_turn":                      "stop",
		"stop_sequence":                 "stop",
		"max_tokens":                    "length",
		"tool_use":                      "tool_calls",
		"refusal":                       "content_filter",
		"model_context_window_exceeded": "length",
		"pause_turn":                    "stop",
		"PAUSE_TURN":                    "stop",
	}
	for input, want := range valid {
		got, err := StopReasonClaude2OpenAIStrict(input)
		require.NoError(t, err, "input %q", input)
		require.Equal(t, want, got, "input %q", input)
	}

	_, err := StopReasonClaude2OpenAIStrict("future_stop_reason")
	require.Error(t, err)
	require.Contains(t, err.Error(), "future_stop_reason")
}

func TestNormalizeClaudeStopReasonForOpenAIMatchesLocalStrictOutput(t *testing.T) {
	// 归一后 relaykit 的映射结果必须与本地严格函数逐字一致。
	for _, reason := range []string{
		"", " ", " END_TURN ", "end_turn", "stop_sequence", "max_tokens",
		"tool_use", "refusal", "model_context_window_exceeded", "pause_turn", "PAUSE_TURN",
	} {
		want, strictErr := StopReasonClaude2OpenAIStrict(reason)
		require.NoError(t, strictErr, "input %q", reason)

		normalized, normalizeErr := NormalizeClaudeStopReasonForOpenAI(reason)
		require.NoError(t, normalizeErr, "input %q", reason)

		claudeResponse := &dto.ClaudeResponse{
			Id:         "msg_1",
			Type:       "message",
			Role:       "assistant",
			StopReason: normalized,
		}
		converted := relayconvert.ResponseClaude2OpenAI(claudeResponse)
		require.Len(t, converted.Choices, 1)
		require.Equal(t, want, converted.Choices[0].FinishReason, "input %q", reason)

		messageDelta := &dto.ClaudeResponse{
			Type:  "message_delta",
			Delta: &dto.ClaudeMediaMessage{StopReason: &normalized},
		}
		streamConverted := relayconvert.StreamResponseClaude2OpenAI(messageDelta)
		require.NotNil(t, streamConverted, "input %q", reason)
		require.Len(t, streamConverted.Choices, 1)
		require.NotNil(t, streamConverted.Choices[0].FinishReason, "input %q", reason)
		require.Equal(t, want, *streamConverted.Choices[0].FinishReason, "input %q", reason)
	}

	_, err := NormalizeClaudeStopReasonForOpenAI("future_stop_reason")
	require.Error(t, err)
	require.Contains(t, err.Error(), "future_stop_reason")
}
