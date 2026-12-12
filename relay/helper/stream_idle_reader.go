package helper

import (
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"
)

// ErrStreamIdleTimeout 表示上游在超过空闲上限的时间内没有发送任何字节。
// 共享扫描器（StreamScannerHandler）有 ticker 兜底，自建 scanner/WS 读循环
// 的渠道此前没有：上游发完响应头后静默挂死时，请求、上游连接与渠道并发
// 租约会被永久占用。
var ErrStreamIdleTimeout = errors.New("stream idle timeout")

// streamIdleTimeoutBody 在每次成功读到数据后重置计时器；超过 idle 没有
// 任何字节到达就关闭底层 body，让阻塞中的 Read 立刻返回，并把错误标记为
// ErrStreamIdleTimeout。调用方应把 resp.Body 整体替换为本包装器，让既有的
// Close 路径同时停掉计时器。
type streamIdleTimeoutBody struct {
	body     io.ReadCloser
	idle     time.Duration
	timer    *time.Timer
	closeMu  sync.Mutex
	timedOut atomic.Bool
	closed   atomic.Bool
}

// NewStreamIdleTimeoutBody 包装 body 并启动空闲计时器。idle <= 0 或 body
// 为 nil 时原样返回。
func NewStreamIdleTimeoutBody(body io.ReadCloser, idle time.Duration) io.ReadCloser {
	if body == nil || idle <= 0 {
		return body
	}
	wrapped := &streamIdleTimeoutBody{body: body, idle: idle}
	wrapped.timer = time.AfterFunc(idle, wrapped.expire)
	return wrapped
}

func (b *streamIdleTimeoutBody) Read(p []byte) (int, error) {
	n, err := b.body.Read(p)
	if b.timedOut.Load() {
		if err == nil {
			err = fmt.Errorf("downstream closed after idle limit")
		}
		return n, fmt.Errorf("%w: no bytes received for %s: %v", ErrStreamIdleTimeout, b.idle, err)
	}
	if n > 0 {
		b.timer.Reset(b.idle)
	}
	return n, err
}

func (b *streamIdleTimeoutBody) expire() {
	if b.closed.Load() {
		return
	}
	b.timedOut.Store(true)
	// 关闭底层连接/管道让阻塞中的 Read 立刻返回；Read 侧据此返回
	// ErrStreamIdleTimeout，而不是把「连接被关闭」当成上游正常收尾。
	_ = b.body.Close()
}

func (b *streamIdleTimeoutBody) Close() error {
	b.closeMu.Lock()
	defer b.closeMu.Unlock()
	if b.closed.Swap(true) {
		return nil
	}
	b.timer.Stop()
	return b.body.Close()
}
