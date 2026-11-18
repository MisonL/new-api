package common

import (
	"fmt"
	"runtime/debug"
	"time"
)

const (
	TaskPollingInterval               = 15 * time.Second
	MidjourneyTaskPollingInterval     = 15 * time.Second
	MidjourneyTaskPollingInitialDelay = 5 * time.Second
	ChannelCacheSyncInitialDelay      = 7 * time.Second
	TaskPollingInitialDelay           = 10 * time.Second
	SubscriptionResetInitialDelay     = 20 * time.Second
	OptionsSyncInitialDelay           = 37 * time.Second
)

func SleepBeforeMaintenanceLoop(delay time.Duration) {
	if delay <= 0 {
		return
	}
	time.Sleep(delay)
}

// RunMaintenanceTickSafely 执行后台维护循环的一轮。panic 只终止本轮：循环
// 本身跑在独立 goroutine 里，未捕获的 panic 会带着整个循环一起退出，此后
// 配置热更新、渠道缓存同步、看板聚合等能力永久停止，只能重启恢复。
func RunMaintenanceTickSafely(name string, tick func()) {
	defer func() {
		if recovered := recover(); recovered != nil {
			SysError(fmt.Sprintf("%s maintenance tick panicked: %v\n%s", name, recovered, debug.Stack()))
		}
	}()
	tick()
}
