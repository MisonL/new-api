package gemini

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func runGeminiStreamRaw(t *testing.T, body string) (*relaycommon.RelayInfo, *types.NewAPIError) {
	t.Helper()

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/g:streamGenerateContent", nil)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
	info := &relaycommon.RelayInfo{
		IsStream:    true,
		RelayFormat: types.RelayFormatOpenAI,
		ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gemini-2.5-pro"},
	}

	_, apiErr := GeminiChatStreamHandler(c, info, resp)
	return info, apiErr
}

// 内容已下发后上游直接断开（没有 finishReason 终止分片）：这是截断流，
// 不能按成功结算，否则客户端拿到半截回复却以为完整。
func TestGeminiStreamTruncatedAfterContentFails(t *testing.T) {
	info, apiErr := runGeminiStreamRaw(t, geminiChunk("hi", "", ""))
	require.NotNil(t, apiErr, "内容后截断的 Gemini 流不得按成功返回")
	require.False(t, info.StreamStatus.IsNormalEnd(),
		"缺少 finishReason 的流必须记为中断，实际 EndReason=%q", info.StreamStatus.EndReason)
	require.Equal(t, relaycommon.StreamEndReasonUpstreamInterrupted, info.StreamStatus.EndReason)
}

// Gemini 在流中途可以用 {"error":{...}} 通知失败。不识别这个对象会把错误帧
// 当空分片吞掉，客户端拿到静默截断的流和丢失的上游错误信息。
func TestGeminiStreamErrorFrameMidStreamFails(t *testing.T) {
	body := geminiChunk("hi", "", "") +
		"data: {\"error\":{\"code\":500,\"message\":\"internal failure\",\"status\":\"INTERNAL\"}}\n\n"
	_, apiErr := runGeminiStreamRaw(t, body)
	require.NotNil(t, apiErr, "错误帧必须结束流并返回错误")
	require.Contains(t, apiErr.Error(), "internal failure", "必须保留上游错误信息")
}

// 首帧前就收到错误帧：还没有内容下发，可以交给控制器换渠道重试。
func TestGeminiStreamErrorFrameBeforeContentIsRetryable(t *testing.T) {
	_, apiErr := runGeminiStreamRaw(t,
		"data: {\"error\":{\"code\":429,\"message\":\"quota exceeded\",\"status\":\"RESOURCE_EXHAUSTED\"}}\n\n")
	require.NotNil(t, apiErr)
	require.Contains(t, apiErr.Error(), "quota exceeded")
	require.False(t, types.IsSkipRetryError(apiErr), "首帧前的上游错误应当允许换渠道重试")
}

// 内容已下发后收到错误帧：不能再换渠道重放，否则客户端会看到重复内容。
func TestGeminiStreamErrorFrameAfterContentIsNotRetryable(t *testing.T) {
	body := geminiChunk("hi", "", "") +
		"data: {\"error\":{\"code\":500,\"message\":\"internal failure\"}}\n\n"
	_, apiErr := runGeminiStreamRaw(t, body)
	require.NotNil(t, apiErr)
	require.True(t, types.IsSkipRetryError(apiErr), "内容已下发后的错误帧不得重试")
}
