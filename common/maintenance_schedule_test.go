package common

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// 维护循环跑在独立 goroutine 里，任一轮 panic 若不被拦下，整个循环退出，
// 之后配置热更新、渠道缓存同步等能力永久停摆。这里断言 panic 只结束本轮。
func TestRunMaintenanceTickSafelyRecoversPanic(t *testing.T) {
	ranAfter := false
	require.NotPanics(t, func() {
		RunMaintenanceTickSafely("test-tick", func() {
			panic("injected tick failure")
		})
	})

	RunMaintenanceTickSafely("test-tick", func() {
		ranAfter = true
	})
	require.True(t, ranAfter)
}

func TestMaintenanceScheduleStaggersBackgroundLoops(t *testing.T) {
	require.Equal(t, 15*time.Second, MidjourneyTaskPollingInterval)
	require.Equal(t, 15*time.Second, TaskPollingInterval)

	delays := []time.Duration{
		MidjourneyTaskPollingInitialDelay,
		ChannelCacheSyncInitialDelay,
		TaskPollingInitialDelay,
		SubscriptionResetInitialDelay,
		OptionsSyncInitialDelay,
	}
	require.Equal(t, []time.Duration{
		5 * time.Second,
		7 * time.Second,
		10 * time.Second,
		20 * time.Second,
		37 * time.Second,
	}, delays)
}
