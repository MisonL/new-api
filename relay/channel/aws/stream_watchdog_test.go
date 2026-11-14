package aws

import (
	"context"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/constant"
	"github.com/stretchr/testify/require"
)

func setStreamingTimeoutForTest(t *testing.T, seconds int) {
	t.Helper()
	old := constant.StreamingTimeout
	constant.StreamingTimeout = seconds
	t.Cleanup(func() { constant.StreamingTimeout = old })
}

// 自管流读取（Converse 与 InvokeModelWithResponseStream）不经过
// StreamScannerHandler，客户端断开与流空闲超时都不会通过它生效。
// 看门狗必须在父 context 取消或空闲超时后关闭上游流，让 for-range 退出。
func TestAwsStreamWatchdogClosesOnParentCancel(t *testing.T) {
	setStreamingTimeoutForTest(t, 3600) // 只看取消，不看空闲超时

	parent, cancelParent := context.WithCancel(context.Background())
	closed := make(chan struct{})
	w := newAwsStreamWatchdog(parent, func() { close(closed) })

	cancelParent()
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("watchdog did not close the upstream stream after the client went away")
	}
	require.ErrorIs(t, w.stop(), context.Canceled)
}

func TestAwsStreamWatchdogClosesIdleStreamAfterStreamingTimeout(t *testing.T) {
	setStreamingTimeoutForTest(t, 1)

	closed := make(chan struct{})
	w := newAwsStreamWatchdog(context.Background(), func() { close(closed) })

	select {
	case <-closed:
	case <-time.After(3 * time.Second):
		t.Fatal("watchdog did not close a stream that stopped producing events")
	}
	var idle *awsStreamIdleTimeoutError
	require.ErrorAs(t, w.stop(), &idle)
}

// 有事件到达时只能延长空闲超时，不能在空闲超时到点前关闭。
func TestAwsStreamWatchdogTouchKeepsStreamOpen(t *testing.T) {
	setStreamingTimeoutForTest(t, 1)

	closed := make(chan struct{})
	w := newAwsStreamWatchdog(context.Background(), func() { close(closed) })

	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		select {
		case <-closed:
			t.Fatal("watchdog closed a stream that was still producing events")
		default:
		}
		w.touch()
		time.Sleep(300 * time.Millisecond)
	}
	require.NoError(t, w.stop(), "a stream stopped by the reader itself must not report a watchdog reason")
}

// 流自己正常结束时 stop 不报告原因，且不能再触发关闭。
func TestAwsStreamWatchdogStopBeforeTimeout(t *testing.T) {
	setStreamingTimeoutForTest(t, 3600)

	closed := make(chan struct{})
	w := newAwsStreamWatchdog(context.Background(), func() { close(closed) })
	require.NoError(t, w.stop())

	select {
	case <-closed:
		t.Fatal("stop must prevent a later watchdog close")
	case <-time.After(100 * time.Millisecond):
	}
}
