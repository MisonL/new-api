package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 正式网关 2026-12-29 最近 100 条错误日志里，80 条的尝试耗时超过
// general_setting.ping_interval_seconds=60 且全部流式，这 80 条的
// other.admin_info.use_channel 长度都是 1，即上游失败前网关已向客户端写过保活心跳、
// 之后一次备选渠道都没试。
// shouldRetry 把"写过任何字节"当成"响应已交给客户端"，这些请求因此一个备选渠道都不换。
// 心跳是 SSE 注释帧，不含模型输出，换渠道仍然安全，必须放行。
func TestShouldRetryAllowsFailoverAfterKeepAlivePingOnly(t *testing.T) {
	gin.SetMode(gin.TestMode)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	helper.SetEventStreamHeaders(c)
	require.NoError(t, helper.PingData(c))
	require.True(t, c.Writer.Written(), "前提：心跳已让响应进入已写状态")

	err := types.WithOpenAIError(types.OpenAIError{
		Message: `Qoder CN: unknown or disabled model "Efficient"`,
		Type:    "api_error",
		Code:    "api_error",
	}, http.StatusInternalServerError)

	require.True(t, shouldRetry(c, err, 3),
		"仅有保活心跳时上游 5xx 必须允许换渠道重试")
}

// 反向钉：真实帧一旦写出，换渠道会把两条上游的输出拼进同一个流，必须继续禁止。
func TestShouldRetryStopsFailoverAfterStreamPayload(t *testing.T) {
	gin.SetMode(gin.TestMode)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	helper.SetEventStreamHeaders(c)
	require.NoError(t, helper.PingData(c))
	require.NoError(t, helper.StringData(c, `{"type":"content_block_delta"}`))

	err := types.WithOpenAIError(types.OpenAIError{
		Message: "Qoder: connection lost mid-reply (ECONNRESET)",
		Type:    "api_error",
		Code:    "api_error",
	}, http.StatusInternalServerError)

	require.False(t, shouldRetry(c, err, 3),
		"已转发真实帧后不得换渠道重放")
}
