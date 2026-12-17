package openai

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// stream_format=sse 的 TTS 响应是 SSE 事件流（speech.audio.delta 的 data
// 字段是 base64 音频）。网关必须逐字节透传；按 chat chunk 重包或按行重组
// 都会改坏事件结构与帧内容。
func TestOpenaiTTSHandlerForwardsSSEStreamVerbatim(t *testing.T) {
	gin.SetMode(gin.TestMode)

	frame := "event: speech.audio.delta\ndata: {\"type\":\"speech.audio.delta\",\"audio\":\"" + strings.Repeat("QUJD", 20000) + "\"}\n\n"
	upstreamBody := frame + "event: speech.audio.done\ndata: {\"type\":\"speech.audio.done\"}\n\n"

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/speech", nil)

	info := &relaycommon.RelayInfo{
		IsStream: true,
		Request:  &dto.AudioRequest{Model: "gpt-4o-mini-tts", StreamFormat: "sse"},
	}
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(upstreamBody)),
	}
	OpenaiTTSHandler(c, resp, info)

	require.Equal(t, upstreamBody, recorder.Body.String(), "SSE audio events must be forwarded byte for byte")
}
