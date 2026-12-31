package helper

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 保活 ping 只是 SSE 注释帧，不含任何模型输出。判定"响应里除了心跳没有别的字节"
// 必须为真，中继才允许在心跳之后换渠道重试；一旦写过真实帧就必须为假，否则换渠道
// 会把两条上游的输出拼进同一个响应流。
func TestOnlyStreamKeepAliveWrittenTracksPingThenPayload(t *testing.T) {
	gin.SetMode(gin.TestMode)

	newCtx := func() *gin.Context {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
		return c
	}

	// 只设了 SSE 头、没写任何帧：没有字节可论，返回 false（shouldRetry 的
	// Written() 门本身此时也不会拦住重试）。
	headersOnly := newCtx()
	SetEventStreamHeaders(headersOnly)
	require.False(t, OnlyStreamKeepAliveWritten(headersOnly), "未写任何字节时不应判为心跳独占")

	pinged := newCtx()
	SetEventStreamHeaders(pinged)
	require.NoError(t, PingData(pinged))
	require.True(t, pinged.Writer.Written(), "心跳已写入，响应视为已开始")
	require.True(t, OnlyStreamKeepAliveWritten(pinged), "仅有保活心跳时必须允许换渠道重试")

	secondPing := newCtx()
	SetEventStreamHeaders(secondPing)
	require.NoError(t, PingData(secondPing))
	require.NoError(t, PingData(secondPing))
	require.True(t, OnlyStreamKeepAliveWritten(secondPing), "多个心跳仍是心跳独占")

	payload := newCtx()
	SetEventStreamHeaders(payload)
	require.NoError(t, StringData(payload, `{"type":"content_block_start"}`))
	require.False(t, OnlyStreamKeepAliveWritten(payload), "写过真实帧后不得判为心跳独占")

	payloadAfterPing := newCtx()
	SetEventStreamHeaders(payloadAfterPing)
	require.NoError(t, PingData(payloadAfterPing))
	require.NoError(t, StringData(payloadAfterPing, `{"type":"content_block_start"}`))
	require.False(t, OnlyStreamKeepAliveWritten(payloadAfterPing), "心跳之后的真实帧要压过心跳判定")

	// 未经 SetEventStreamHeaders 的普通 JSON 响应不参与该判定。
	plain := newCtx()
	require.NoError(t, StringData(plain, "data: x\n\n"))
	require.False(t, OnlyStreamKeepAliveWritten(plain), "未登记心跳的响应不能判为心跳独占")
}

// 换渠道后"响应头还能不能送到客户端"必须能判定，copyCodexResponsesHeaders 用它把
// 丢头变成可见日志。注意 c.Writer.Written() 不行：只 flush 头也会让它为真。
func TestStreamHeadersAlreadyCommittedTracksFirstByte(t *testing.T) {
	gin.SetMode(gin.TestMode)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/v1/responses", nil)
	SetEventStreamHeaders(c)
	require.False(t, StreamHeadersAlreadyCommitted(c), "只设头不算已上线")

	// 只 flush 头、零 body 字节：头块同样已经上线，这是"还能不能加响应头"的正确信号。
	flushed, _ := gin.CreateTestContext(httptest.NewRecorder())
	flushed.Request = httptest.NewRequest(http.MethodGet, "/v1/responses", nil)
	SetEventStreamHeaders(flushed)
	flushed.Writer.Flush()
	require.Zero(t, flushed.Writer.Size(), "前提：flush 头不产生 body 字节")
	require.True(t, StreamHeadersAlreadyCommitted(flushed), "只 flush 头也算头块已上线")

	require.NoError(t, PingData(c))
	require.True(t, StreamHeadersAlreadyCommitted(c), "心跳字节已上线，后续加头送不到客户端")
}
