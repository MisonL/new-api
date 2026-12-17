package xai

import (
	"github.com/QuantumNous/new-api/relaykit/types"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// xAI 上游以 `data: null` 帧收尾时，StreamScannerHandler 会把它原样送进
// 回调：字符串 "null" 非空、也不是 [DONE]。UnmarshalJsonStr 把指针目标
// 置成 nil 且不报错，随后 xAIResp.Usage 直接解引用 panic，中断整条流并
// 让请求进程内崩溃。null 帧必须跳过。

func newXAIStreamTestInfo() *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		IsStream:     true,
		StreamStatus: relaycommon.NewStreamStatus(),
		ChannelMeta:  &relaycommon.ChannelMeta{UpstreamModelName: "grok-model", ChannelId: 1},
	}
}

func TestXAIStreamHandlerSkipsNullFrame(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	stream := "data: {\"id\":\"1\",\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n" +
		"data: null\n\n" +
		"data: {\"id\":\"2\",\"choices\":[{\"delta\":{\"content\":\"tail\"}}]}\n\n" +
		"data: [DONE]\n\n"
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(stream)),
	}

	info := newXAIStreamTestInfo()
	usage, apiErr := xAIStreamHandler(c, info, resp)

	require.Nil(t, apiErr, "null 帧之后的健康流不得被判为错误")
	require.NotNil(t, usage)
	require.Contains(t, recorder.Body.String(), "hi",
		"null 帧前的内容必须照常下发")
	require.Contains(t, recorder.Body.String(), "tail",
		"null 帧只能跳过一帧：处理器不得因它 panic 而丢掉后续内容")
	require.Contains(t, recorder.Body.String(), "[DONE]",
		"健康流必须正常收尾")
	require.True(t, info.StreamStatus.IsSuccessfulEnd(),
		"null 帧不得把整条流记成 panic 结束")
}

// 上游干净 EOF 但没发 [DONE] 时，流实际是截断的。补发 [DONE] 并按成功
// 结算会让客户端把半截回复当完整答案；内容已下发后必须返回 502 且不再
// 补 [DONE]。
func TestXAIStreamHandlerErrorsOnInterruptedStreamAfterContent(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	// 有内容帧、无 [DONE]。
	stream := "data: {\"id\":\"1\",\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n"
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(stream)),
	}

	info := newXAIStreamTestInfo()
	_, apiErr := xAIStreamHandler(c, info, resp)

	require.NotNil(t, apiErr, "缺 [DONE] 的流不得按成功返回")
	require.NotContains(t, recorder.Body.String(), "[DONE]",
		"截断流不得补发 [DONE] 伪装正常收尾")
	require.Equal(t, relaycommon.StreamEndReasonUpstreamInterrupted, info.StreamStatus.EndReason)
}

// 首帧之前就断开（EOF、零帧）时，控制器仍可安全换渠道重放：错误必须
// 保持可重试，与已下发内容后的不可重试区分开。
func TestXAIStreamHandlerInterruptedBeforeFirstFrameIsRetryable(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader("")),
	}

	info := newXAIStreamTestInfo()
	_, apiErr := xAIStreamHandler(c, info, resp)

	require.NotNil(t, apiErr, "零帧 EOF 不得按成功返回")
	require.False(t, types.IsSkipRetryError(apiErr), "首帧前中断必须允许换渠道重试")
}
