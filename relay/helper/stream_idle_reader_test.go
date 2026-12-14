package helper

import (
	"errors"
	"io"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestStreamIdleTimeoutBodyFiresOnStall(t *testing.T) {
	pr, pw := io.Pipe()
	t.Cleanup(func() { _ = pw.Close() })
	body := NewStreamIdleTimeoutBody(pr, 100*time.Millisecond)
	t.Cleanup(func() { _ = body.Close() })

	buf := make([]byte, 64)
	_, err := body.Read(buf) // 无数据，计时器到期后关闭管道
	require.Error(t, err)
	require.True(t, errors.Is(err, ErrStreamIdleTimeout), "必须能识别为空闲超时: %v", err)
}

func TestStreamIdleTimeoutBodyResetsWhileDataFlows(t *testing.T) {
	pr, pw := io.Pipe()
	t.Cleanup(func() { _ = pw.Close() })
	body := NewStreamIdleTimeoutBody(pr, 200*time.Millisecond)
	t.Cleanup(func() { _ = body.Close() })

	stopWriter := make(chan struct{})
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		for {
			select {
			case <-stopWriter:
				return
			case <-time.After(50 * time.Millisecond):
				if _, err := pw.Write([]byte("x")); err != nil {
					return
				}
			}
		}
	}()

	// 持续有数据时不应超时（总量远超单次空闲窗口的三倍）。
	buf := make([]byte, 16)
	for index := 0; index < 6; index++ {
		n, err := body.Read(buf)
		require.NoError(t, err)
		require.Positive(t, n)
	}
	close(stopWriter)
	<-writerDone
}

func TestStreamIdleTimeoutBodyCloseStopsTimer(t *testing.T) {
	pr, pw := io.Pipe()
	t.Cleanup(func() { _ = pw.Close() })
	body := NewStreamIdleTimeoutBody(pr, 50*time.Millisecond)
	require.NoError(t, body.Close())
	// Close 后计时器不得再触发（触发会把关闭误标成超时）。
	time.Sleep(120 * time.Millisecond)
	_, err := body.Read(make([]byte, 8))
	require.False(t, errors.Is(err, ErrStreamIdleTimeout))
}

func TestStreamIdleTimeoutBodyPassthrough(t *testing.T) {
	pr, pw := io.Pipe()
	t.Cleanup(func() { _ = pw.Close() })
	require.Equal(t, pr, NewStreamIdleTimeoutBody(pr, 0), "idle<=0 时不包装")
	var nilBody io.ReadCloser
	require.Nil(t, NewStreamIdleTimeoutBody(nilBody, time.Second))
}
