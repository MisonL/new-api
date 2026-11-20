package perfmetrics

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// 样本经 gopool 异步执行，关闭流程必须能等待已调度的样本完成，且不能在
// 样本迟迟不结束时无限挂住。
func TestWaitPendingTracksScheduledSamples(t *testing.T) {
	release := BeginPendingSample()
	go func() {
		time.Sleep(50 * time.Millisecond)
		release()
	}()
	require.True(t, WaitPending(2*time.Second), "样本执行完后等待必须返回")

	held := BeginPendingSample()
	defer held()
	start := time.Now()
	require.False(t, WaitPending(30*time.Millisecond), "样本未释放时等待必须超时返回")
	require.GreaterOrEqual(t, time.Since(start), 30*time.Millisecond)
}
