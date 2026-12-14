package common

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// 限流参数来自后台配置。负数上限会让 make 拿到负容量直接 panic，负数或 0
// 窗口会让每次请求都通过（限流被静默关闭）。入口处必须钳到安全值。
func TestInMemoryRateLimiterRejectsUnsafeLimits(t *testing.T) {
	limiter := &InMemoryRateLimiter{}
	limiter.Init(time.Minute)

	require.NotPanics(t, func() {
		// 负数上限：按 1 处理，不能 panic。
		require.True(t, limiter.Request("negative-max", -5, 60))
		require.False(t, limiter.Request("negative-max", -5, 60))
	}, "a negative limit must not reach make with a negative capacity")

	// 0 或负窗口：窗口至少 1 秒，第二条请求仍在窗口内被拒绝。
	require.True(t, limiter.Request("zero-window", 1, 0))
	require.False(t, limiter.Request("zero-window", 1, 0), "a zero window must not silently disable limiting")
	require.True(t, limiter.Request("negative-window", 1, -10))
	require.False(t, limiter.Request("negative-window", 1, -10), "a negative window must not silently disable limiting")
}
