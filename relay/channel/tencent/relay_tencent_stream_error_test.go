package tencent

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// errAfterDataReader 先吐出一段完整数据，再在后续读取返回传输错误，
// 用来模拟「尾包已解析、连接随后被 RST / unexpected EOF 截断」。
type errAfterDataReader struct {
	data []byte
	err  error
}

func (r *errAfterDataReader) Read(p []byte) (int, error) {
	if len(r.data) > 0 {
		n := copy(p, r.data)
		r.data = r.data[n:]
		return n, nil
	}
	return 0, r.err
}

// 腾讯流式：scanner 读取失败时此前只记一行日志，随后照常发送 [DONE] 并返回
// nil 错误，客户端以为流正常结束、请求按成功计费，渠道健康探针也会记成恢复。
// 与 cloudflare/coze/ollama 的处理不一致（它们返回错误帧/可重试错误）。
func TestTencentStreamReadErrorIsNotReportedAsSuccess(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	body := &errAfterDataReader{
		// 先给出一个带 FinishReason=stop 的尾包，再让读取失败。
		data: []byte("data: {\"Choices\":[{\"FinishReason\":\"stop\",\"Delta\":{\"Content\":\"hi\"}}]}\n"),
		err:  io.ErrUnexpectedEOF,
	}
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(body),
	}
	info := &relaycommon.RelayInfo{
		IsStream:     true,
		StreamStatus: relaycommon.NewStreamStatus(),
		ChannelMeta:  &relaycommon.ChannelMeta{UpstreamModelName: "hunyuan-lite"},
	}

	_, apiErr := tencentStreamHandler(c, info, resp)

	require.NotNil(t, apiErr, "上游传输中断不能被吞成成功响应")
	require.False(t, info.StreamStatus.IsSuccessfulEnd(),
		"读取失败的流不得记为成功结束，实际 EndReason=%q", info.StreamStatus.EndReason)
	require.NotContains(t, recorder.Body.String(), "[DONE]",
		"中断的流不能以 [DONE] 收尾，否则客户端会以为已正常完成")
}
