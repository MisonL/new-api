package baidu

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 文心流协议把 mid-stream失败也放在200 SSE里：error_code 非零、error_msg
// 带原因（配额、安全审核等）。baiduStreamHandler原先只看 Result/is_end，
// 错误帧被转成空内容分片照常下发，整条流以[DONE]按成功收尾：客户端拿到
// 200空回复，计费按估算文本结算，渠道健康也记成成功。错误帧必须显式上抛
// 并停止流。

func newBaiduStreamTestInfo() *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		IsStream:     true,
		StreamStatus: relaycommon.NewStreamStatus(),
		ChannelMeta:  &relaycommon.ChannelMeta{UpstreamModelName: "ernie-4.0", ChannelId: 1},
	}
}

func TestBaiduStreamHandlerSurfacesMidStreamErrorFrame(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	stream := "data: {\"id\":\"1\",\"result\":\"部分\",\"is_end\":false}\n\n" +
		"data: {\"id\":\"2\",\"error_code\":18,\"error_msg\":\"QPS limit exceeded\",\"is_end\":true}\n\n"
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(stream)),
	}
	info := newBaiduStreamTestInfo()

	apiErr, _ := baiduStreamHandler(c, info, resp)

	require.NotNil(t, apiErr, "流内 error 帧必须上抛，不能按成功返回")
	require.Contains(t, apiErr.Error(), "QPS limit exceeded")
	body := recorder.Body.String()
	require.NotContains(t, body, "[DONE]",
		"错误流不得以[DONE]收尾（客户端会当成正常完成）")
	require.Contains(t, body, "部分", "错误帧之前的内容不应丢弃")
	require.False(t, info.StreamStatus.IsSuccessfulEnd(),
		"错误流不得记为成功结束，实际 EndReason=%q", info.StreamStatus.EndReason)
}

// 反向对照：健康流（is_end 无 error_code）必须仍然成功收尾。
func TestBaiduStreamHandlerHealthyStillCompletes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	stream := "data: {\"id\":\"1\",\"result\":\"你好\",\"is_end\":false}\n\n" +
		"data: {\"id\":\"2\",\"result\":\"\",\"is_end\":true,\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":2,\"total_tokens\":3}}\n\n"
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(stream)),
	}
	info := newBaiduStreamTestInfo()

	apiErr, usage := baiduStreamHandler(c, info, resp)

	require.Nil(t, apiErr)
	require.EqualValues(t, 3, usage.TotalTokens)
	require.True(t, info.StreamStatus.IsSuccessfulEnd())
}
