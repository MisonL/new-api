package common

import (
	"io"
	"net/http"

	commonutils "github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
)

// RetryableUpstreamStreamInterruptedError turns an upstream transport
// interruption into a retryable error, but only while the downstream client
// has not committed to a partial answer.
//
// The prelude flag is set by stream handlers while only lifecycle frames
// (message_start / pings) have been forwarded; once the first content frame
// goes out they clear it, because replaying after that would duplicate content.
func RetryableUpstreamStreamInterruptedError(c *gin.Context, info *RelayInfo) *types.NewAPIError {
	if info == nil || info.StreamStatus == nil {
		return nil
	}
	if info.StreamStatus.EndReason != StreamEndReasonUpstreamInterrupted {
		return nil
	}
	if info.ReceivedResponseCount > 0 &&
		(c == nil || !commonutils.GetContextKeyBool(c, constant.ContextKeyResponsesStreamPreludeRetrySafe)) {
		return nil
	}
	err := info.StreamStatus.EndError
	if err == nil {
		err = io.ErrUnexpectedEOF
	}
	return types.NewOpenAIError(err, types.ErrorCodeUpstreamTransportInterrupted, http.StatusBadGateway)
}

// UpstreamStreamInterruptedError 是 RetryableUpstreamStreamInterruptedError 的
// 完整版：首帧前的中断保持可重试（控制器可以安全换渠道），内容已下发后的
// 中断返回不可重试的 502。没有这个区分时，自管扫描器的渠道会把截断流当
// 成功收尾并补发 [DONE]，客户端拿到半截回复却以为完整。
func UpstreamStreamInterruptedError(c *gin.Context, info *RelayInfo) *types.NewAPIError {
	if retryable := RetryableUpstreamStreamInterruptedError(c, info); retryable != nil {
		return retryable
	}
	if info == nil || info.StreamStatus == nil {
		return nil
	}
	if info.StreamStatus.EndReason != StreamEndReasonUpstreamInterrupted {
		return nil
	}
	err := info.StreamStatus.EndError
	if err == nil {
		err = io.ErrUnexpectedEOF
	}
	return types.NewOpenAIError(err, types.ErrorCodeUpstreamTransportInterrupted,
		http.StatusBadGateway, types.ErrOptionWithSkipRetry())
}
