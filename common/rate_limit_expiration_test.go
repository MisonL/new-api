package common

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// inMemoryRateLimiter 的 store 是进程级共享单例，清理周期只在第一次 Init 时
// 定下（通常是 20 分钟的全局限流器先构造）。后台可配的模型请求窗口更长时
// （MODEL_REQUEST_RATE_LIMIT 默认 1 分钟，但可配到任意分钟数），计数 key 会
// 按 20 分钟被提前清掉，长窗口的限额被静默放宽。清理周期必须取最长窗口。
func TestInMemoryRateLimiterExpirationRaisesToLongestWindow(t *testing.T) {
	limiter := &InMemoryRateLimiter{}
	limiter.Init(20 * time.Minute)
	limiter.Init(60 * time.Minute)

	limiter.mutex.Lock()
	got := limiter.expirationDuration
	limiter.mutex.Unlock()
	require.Equal(t, 60*time.Minute, got,
		"后初始化的长窗口必须把清理周期抬到 60 分钟，否则 20 分钟就清掉计数")

	// 更短的窗口不能把清理周期缩短回 20 分钟。
	limiter.Init(20 * time.Minute)
	limiter.mutex.Lock()
	got = limiter.expirationDuration
	limiter.mutex.Unlock()
	require.Equal(t, 60*time.Minute, got)
}
