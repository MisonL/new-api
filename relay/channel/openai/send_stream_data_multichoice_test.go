package openai

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func newSendStreamDataRecorder(t *testing.T) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
	return c, recorder
}

// dataLines 取出 SSE 输出里的每一条 data 负载。
func dataLines(body string) []string {
	var lines []string
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "data: ") {
			lines = append(lines, strings.TrimPrefix(line, "data: "))
		}
	}
	return lines
}

func unmarshalStreamFrame(t *testing.T, payload string) dto.ChatCompletionsStreamResponse {
	t.Helper()
	var frame dto.ChatCompletionsStreamResponse
	require.NoError(t, common.UnmarshalJsonStr(payload, &frame))
	return frame
}

// 一帧可能带多个 choice（n > 1）。每个 choice 的推理必须只写进它自己：
// 此前把所有 choice 的推理拼成一段再写回每一个 choice，同一帧里的
// choice 0 与 choice 1 会互相串写，每条候选都拿到两份推理。
func TestSendStreamDataKeepsPerChoiceReasoningSeparate(t *testing.T) {
	info := &relaycommon.RelayInfo{}
	info.ThinkingContentInfo = relaycommon.ThinkingContentInfo{IsFirstThinkingContent: true}
	c, recorder := newSendStreamDataRecorder(t)

	frame := `{"id":"chatcmpl_multi","object":"chat.completion.chunk","choices":[` +
		`{"index":0,"delta":{"reasoning_content":"alpha"}},` +
		`{"index":1,"delta":{"reasoning_content":"beta"}}]}`
	require.NoError(t, sendStreamData(c, info, frame, false, true))

	lines := dataLines(recorder.Body.String())
	require.Len(t, lines, 1, "one reasoning frame per input frame")

	emitted := unmarshalStreamFrame(t, lines[0])
	require.Len(t, emitted.Choices, 2)
	require.Equal(t, "<think>\nalpha", emitted.Choices[0].Delta.GetContentString())
	require.Equal(t, "beta", emitted.Choices[1].Delta.GetContentString(),
		"choice 1 must carry only its own reasoning")
	for _, choice := range emitted.Choices {
		require.Empty(t, choice.Delta.GetReasoningContent(), "reasoning must not be re-sent on the think frame")
	}
}

// 没有推理的 choice 不该被写入别人的推理，也不该在闭合帧里凭空得到 </think>。
func TestSendStreamDataDoesNotCrossWriteChoicesWithoutReasoning(t *testing.T) {
	info := &relaycommon.RelayInfo{}
	info.ThinkingContentInfo = relaycommon.ThinkingContentInfo{IsFirstThinkingContent: true}
	c, recorder := newSendStreamDataRecorder(t)

	first := `{"id":"chatcmpl_multi","object":"chat.completion.chunk","choices":[` +
		`{"index":0,"delta":{"reasoning_content":"alpha"}},` +
		`{"index":1,"delta":{}}]}`
	require.NoError(t, sendStreamData(c, info, first, false, true))

	second := `{"id":"chatcmpl_multi","object":"chat.completion.chunk","choices":[` +
		`{"index":0,"delta":{"content":"answer"}},` +
		`{"index":1,"finish_reason":"stop"}]}`
	require.NoError(t, sendStreamData(c, info, second, false, true))

	lines := dataLines(recorder.Body.String())
	require.Len(t, lines, 3, "reasoning frame + close frame + main frame")

	reasonFrame := unmarshalStreamFrame(t, lines[0])
	require.Equal(t, "<think>\nalpha", reasonFrame.Choices[0].Delta.GetContentString())
	require.Empty(t, reasonFrame.Choices[1].Delta.GetContentString(),
		"a choice without reasoning must not receive another choice's reasoning")

	closeFrame := unmarshalStreamFrame(t, lines[1])
	require.Equal(t, "\n</think>\n", closeFrame.Choices[0].Delta.GetContentString())
	require.Empty(t, closeFrame.Choices[1].Delta.GetContentString(),
		"a choice without content must not receive a stray close tag")

	mainFrame := unmarshalStreamFrame(t, lines[2])
	require.Equal(t, "answer", mainFrame.Choices[0].Delta.GetContentString())
}
