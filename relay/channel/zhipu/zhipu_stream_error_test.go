package zhipu

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type zhipuErrAfterDataReader struct {
	data []byte
	err  error
}

func (r *zhipuErrAfterDataReader) Read(p []byte) (int, error) {
	if len(r.data) > 0 {
		n := copy(p, r.data)
		r.data = r.data[n:]
		return n, nil
	}
	return 0, r.err
}

// 智谱流式的读取协程此前不检查 scanner.Err：连接在数据帧后被截断时它只把
// stopChan 当作正常结束发出去，handler 返回 nil usage、nil 错误，客户端收到
// [DONE] 以为流已正常完成，渠道健康也记成恢复。与腾讯/Cloudflare 的处理对齐：
// 读取失败必须返回错误，且不得以 [DONE] 收尾。
func TestZhipuStreamReadErrorIsNotReportedAsSuccess(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := &closeNotifyRecorder{ResponseRecorder: httptest.NewRecorder(), closeChan: make(chan bool)}
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(&zhipuErrAfterDataReader{data: []byte("data: hi\n"), err: io.ErrUnexpectedEOF}),
	}
	info := &relaycommon.RelayInfo{
		IsStream:     true,
		StreamStatus: relaycommon.NewStreamStatus(),
		ChannelMeta:  &relaycommon.ChannelMeta{UpstreamModelName: "glm-4"},
	}

	_, apiErr := zhipuStreamHandler(c, info, resp)

	require.NotNil(t, apiErr, "上游传输中断不能被吞成成功响应")
	require.False(t, info.StreamStatus.IsSuccessfulEnd(),
		"读取失败的流不得记为成功结束，实际 EndReason=%q", info.StreamStatus.EndReason)
	require.NotContains(t, recorder.Body.String(), "[DONE]",
		"中断的流不能以 [DONE] 收尾，否则客户端会以为已正常完成")
}
