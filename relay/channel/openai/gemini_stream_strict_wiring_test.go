package openai

import (
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/require"
)

// These tests pin the handler-level wiring of the OpenAI->Gemini stream
// strictness layer (helper.go convertChatChunkToGemini): HandleStreamFormat
// must reject the frames before relaykit converts them. Removing either call
// must fail here.

func newGeminiStreamFormatInfo() *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		RelayFormat: types.RelayFormatGemini,
		ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "m"},
	}
}

func TestHandleStreamFormatGeminiRejectsToolCallWithoutName(t *testing.T) {
	c, _ := newStreamRecorder(t)
	info := newGeminiStreamFormatInfo()

	err := HandleStreamFormat(c, info,
		`{"id":"x","model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"arguments":"{}"}}]}}]}`,
		false, false)

	require.Error(t, err, "缺 function name 的流式 tool call 必须报错")
}

func TestHandleStreamFormatGeminiRejectsUnknownFinishReason(t *testing.T) {
	c, _ := newStreamRecorder(t)
	info := newGeminiStreamFormatInfo()

	err := HandleStreamFormat(c, info,
		`{"id":"x","model":"m","choices":[{"index":0,"delta":{"content":"A"},"finish_reason":"future_reason"}]}`,
		false, false)

	require.Error(t, err, "未知 finish_reason 必须按本地严格语义报错")
}

func TestHandleStreamFormatGeminiRejectsUnsupportedToolCallType(t *testing.T) {
	c, _ := newStreamRecorder(t)
	info := newGeminiStreamFormatInfo()

	err := HandleStreamFormat(c, info,
		`{"id":"x","model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"custom","function":{"name":"lookup","arguments":"{}"}}]}}]}`,
		false, false)

	require.Error(t, err, "非 function 的流式 tool call type 必须报错")
}

func TestHandleStreamFormatGeminiAcceptsNormalFrame(t *testing.T) {
	c, _ := newStreamRecorder(t)
	info := newGeminiStreamFormatInfo()

	err := HandleStreamFormat(c, info,
		`{"id":"x","model":"m","choices":[{"index":0,"delta":{"content":"A"}}]}`,
		false, false)

	require.NoError(t, err, "正常内容帧不得被严格校验误拒")
}
