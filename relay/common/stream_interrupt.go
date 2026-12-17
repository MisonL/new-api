package common

import (
	"errors"
	"io"
	"net/http"

	commonutils "github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

// streamAbortReasonMatches 判定结束原因是否属于「上游侧中断」：传输被打断、
// 空闲超时、扫描器错误。三者对客户端是同一件事——流在半截处终止，没有
// 终止帧。心跳失败（PingFail）不在此列：它是向下游写 ping 失败，等价于
// 客户端断开，不属于上游故障。
func streamAbortReasonMatches(reason StreamEndReason) bool {
	switch reason {
	case StreamEndReasonUpstreamInterrupted, StreamEndReasonTimeout, StreamEndReasonScannerErr:
		return true
	}
	return false
}

// streamAbortEndError 返回中断的底层错误。空闲超时由 ticker 触发，没有
// 底层错误，单独给一条可读文案。
func streamAbortEndError(info *RelayInfo) error {
	if err := info.StreamStatus.EndError; err != nil {
		return err
	}
	if info.StreamStatus.EndReason == StreamEndReasonTimeout {
		return errors.New("upstream stream idle timeout")
	}
	return io.ErrUnexpectedEOF
}

// RetryableUpstreamStreamInterruptedError turns an upstream transport
// interruption into a retryable error, but only while the downstream client
// has not committed to a partial answer.
//
// The prelude flag is set by stream handlers while only lifecycle frames
// (message_start / pings) have been forwarded; once the first content frame
// goes out they clear it, because replaying after that would duplicate content.
//
// 空闲超时与扫描错误与传输中断同口径处理：此前它们不产生任何错误，截断流
// 被成功收尾并补发 [DONE]，客户端把半截回复当成完整，计费按估算而不是
// 上游 usage。
func RetryableUpstreamStreamInterruptedError(c *gin.Context, info *RelayInfo) *types.NewAPIError {
	if info == nil || info.StreamStatus == nil {
		return nil
	}
	if !streamAbortReasonMatches(info.StreamStatus.EndReason) {
		return nil
	}
	if info.ReceivedResponseCount > 0 &&
		(c == nil || !commonutils.GetContextKeyBool(c, constant.ContextKeyResponsesStreamPreludeRetrySafe)) {
		return nil
	}
	return types.NewOpenAIError(streamAbortEndError(info), types.ErrorCodeUpstreamTransportInterrupted, http.StatusBadGateway)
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
	if !streamAbortReasonMatches(info.StreamStatus.EndReason) {
		return nil
	}
	return types.NewOpenAIError(streamAbortEndError(info), types.ErrorCodeUpstreamTransportInterrupted,
		http.StatusBadGateway, types.ErrOptionWithSkipRetry())
}
