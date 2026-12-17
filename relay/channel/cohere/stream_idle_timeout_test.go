package cohere

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 上游发完响应头后保持 TCP 连接但不再发送任何字节：自建 scanner 渠道此前
// 没有空闲上限，handler 永久阻塞，goroutine、上游连接与渠道并发租约都不
// 释放。修复后应在 StreamingTimeout 内以「流中断」错误收尾。
//
// 回归点：本轮为首批自建 scanner（cohere/zhipu/tencent/cloudflare）与两个
// WS 循环接入了空闲超时。
func TestCohereStreamStalledUpstreamTimesOut(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 1
	t.Cleanup(func() { constant.StreamingTimeout = previousTimeout })

	pr, pw := io.Pipe()
	t.Cleanup(func() { _ = pw.Close() })
	resp := &http.Response{Body: pr, Header: http.Header{}}

	c, _ := gin.CreateTestContext(&closeNotifyRecorder{ResponseRecorder: httptest.NewRecorder(), closeChan: make(chan bool)})
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	info := &relaycommon.RelayInfo{
		IsStream:     true,
		StreamStatus: relaycommon.NewStreamStatus(),
		ChannelMeta:  &relaycommon.ChannelMeta{UpstreamModelName: "command-r"},
	}

	type handlerResult struct {
		usage  *dto.Usage
		apiErr *types.NewAPIError
	}
	done := make(chan handlerResult, 1)
	go func() {
		usage, apiErr := cohereStreamHandler(c, info, resp)
		done <- handlerResult{usage: usage, apiErr: apiErr}
	}()

	select {
	case result := <-done:
		require.NotNil(t, result.apiErr, "静默挂死的上游必须以错误收尾（不得按成功空回复结算）")
	case <-time.After(5 * time.Second):
		t.Fatal("stalled upstream must time out instead of blocking forever")
	}
}
