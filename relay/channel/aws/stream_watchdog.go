package aws

import (
	"context"
	"time"

	"github.com/QuantumNous/new-api/relay/helper"
)

// awsStreamIdleTimeoutError 表示看门狗在 StreamingTimeout 内没有收到任何事件，
// 主动关闭了上游流。与客户端断开区分开，便于上层映射成不同的错误。
type awsStreamIdleTimeoutError struct{ limit time.Duration }

func (e *awsStreamIdleTimeoutError) Error() string {
	return "bedrock event stream idle for more than " + e.limit.String()
}

// awsStreamWatchdog 给自管读取的 Bedrock 事件流补上 StreamScannerHandler 提供
// 的两个退出条件：客户端断开（父 context 取消）与流空闲超过 StreamingTimeout。
// SDK 的事件流不感知外部 context，只认 Close，所以看门狗必须在超时或取消时
// 主动关闭上游流，否则 provider 不再发事件时 for-range 会一直阻塞，
// goroutine、上游连接和渠道并发槽都不会释放。
type awsStreamWatchdog struct {
	timer  *time.Timer
	done   chan struct{}
	fired  chan struct{} // 看门狗主动关闭流时关闭，在关闭流之前
	reason func() error
}

func newAwsStreamWatchdog(parent context.Context, closeFn func()) *awsStreamWatchdog {
	if parent == nil {
		parent = context.Background()
	}
	if closeFn == nil {
		closeFn = func() {}
	}
	limit := helper.StreamingTimeoutDuration()
	w := &awsStreamWatchdog{
		timer:  time.NewTimer(limit),
		done:   make(chan struct{}),
		fired:  make(chan struct{}),
		reason: func() error { return nil },
	}
	arm := func(reason func() error) {
		w.reason = reason
		close(w.fired)
		closeFn()
	}
	go func() {
		select {
		case <-parent.Done():
			arm(func() error { return parent.Err() })
		case <-w.timer.C:
			arm(func() error { return &awsStreamIdleTimeoutError{limit: limit} })
		case <-w.done:
		}
	}()
	return w
}

// touch 在收到事件后延长空闲超时。
func (w *awsStreamWatchdog) touch() {
	if !w.timer.Stop() {
		select {
		case <-w.timer.C:
		default:
		}
	}
	w.timer.Reset(helper.StreamingTimeoutDuration())
}

// stop 结束看门狗，返回看门狗主动关闭流的原因；nil 表示流是自己结束的。
// 已触发时要等 arm 写完 reason，这里用 fired 与 reason 的先后保证可见性。
func (w *awsStreamWatchdog) stop() error {
	close(w.done)
	w.timer.Stop()
	select {
	case <-w.fired:
		// arm 先写 reason 再关闭 fired。
		return w.reason()
	default:
		return nil
	}
}
