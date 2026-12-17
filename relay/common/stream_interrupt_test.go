package common

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	commonutils "github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func newStreamInterruptTestContext(t *testing.T) *gin.Context {
	t.Helper()
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	return c
}

func streamInterruptStatus(reason StreamEndReason, endErr error) *RelayInfo {
	return &RelayInfo{StreamStatus: &StreamStatus{EndReason: reason, EndError: endErr}}
}

// 空闲超时、扫描错误与传输中断同口径：首帧前可安全换渠道重试。
// 此前这三类结束里只有 upstream_transport_interrupted 会产生错误，超时与
// 扫描错误让截断流按成功收尾并补发 [DONE]。
func TestStreamInterruptErrorsCoverTimeoutAndScannerError(t *testing.T) {
	for name, info := range map[string]*RelayInfo{
		"timeout":     streamInterruptStatus(StreamEndReasonTimeout, nil),
		"scanner_err": streamInterruptStatus(StreamEndReasonScannerErr, errors.New("read tcp: connection reset")),
		"interrupted": streamInterruptStatus(StreamEndReasonUpstreamInterrupted, errors.New("unexpected EOF")),
	} {
		c := newStreamInterruptTestContext(t)
		info.ReceivedResponseCount = 0

		retryable := RetryableUpstreamStreamInterruptedError(c, info)
		require.NotNil(t, retryable, "%s：首帧前必须可重试", name)
		require.False(t, types.IsSkipRetryError(retryable), "%s：首帧前不应禁止换渠道", name)
		require.Equal(t, http.StatusBadGateway, retryable.StatusCode, name)

		full := UpstreamStreamInterruptedError(c, info)
		require.NotNil(t, full, "%s", name)
		require.False(t, types.IsSkipRetryError(full), "%s：首帧前完整判定也应可重试", name)
	}
}

// 内容已下发后的超时/扫描错误必须返回不可重试 502：截断流不能再补 [DONE]
// 伪装成功，也不能换渠道重放（会重复内容）。
func TestStreamInterruptErrorAfterContentIsTerminal(t *testing.T) {
	for name, info := range map[string]*RelayInfo{
		"timeout":     streamInterruptStatus(StreamEndReasonTimeout, nil),
		"scanner_err": streamInterruptStatus(StreamEndReasonScannerErr, errors.New("read tcp: connection reset")),
	} {
		c := newStreamInterruptTestContext(t)
		info.ReceivedResponseCount = 3

		require.Nil(t, RetryableUpstreamStreamInterruptedError(c, info), "%s：内容已下发不可重试", name)

		full := UpstreamStreamInterruptedError(c, info)
		require.NotNil(t, full, "%s：内容已下发后必须报错", name)
		require.True(t, types.IsSkipRetryError(full), "%s", name)
		require.Equal(t, http.StatusBadGateway, full.StatusCode, name)
	}
}

// Responses 的 prelude 豁免继续生效：仅生命周期帧已下发时，超时仍可重试。
func TestStreamInterruptErrorHonorsResponsesPreludeRetrySafe(t *testing.T) {
	c := newStreamInterruptTestContext(t)
	commonutils.SetContextKey(c, constant.ContextKeyResponsesStreamPreludeRetrySafe, true)
	info := streamInterruptStatus(StreamEndReasonTimeout, nil)
	info.ReceivedResponseCount = 1

	retryable := RetryableUpstreamStreamInterruptedError(c, info)
	require.NotNil(t, retryable)
	require.False(t, types.IsSkipRetryError(retryable))
}

// 心跳失败是向下游写 ping 失败，等价于客户端断开，不能当成上游中断：
// 否则客户端主动断开会触发一次「换渠道重试」，把请求再发一遍上游。
func TestStreamInterruptErrorIgnoresPingFailAndNormalEnds(t *testing.T) {
	c := newStreamInterruptTestContext(t)
	for name, reason := range map[string]StreamEndReason{
		"ping_fail":   StreamEndReasonPingFail,
		"done":        StreamEndReasonDone,
		"eof":         StreamEndReasonEOF,
		"client_gone": StreamEndReasonClientGone,
	} {
		info := streamInterruptStatus(reason, nil)
		info.ReceivedResponseCount = 2
		require.Nil(t, RetryableUpstreamStreamInterruptedError(c, info), name)
		require.Nil(t, UpstreamStreamInterruptedError(c, info), name)
	}
}
