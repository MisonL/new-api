package service

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
)

// 内存限流器用 sync.Map 做 Load -> 计数+1 -> Store：两个并发通知各自读到
// 同一个旧计数，各自加一后回写，一次通知被计成零次。窗口内限流形同虚设，
// 用户可以在一次结算的并发通知里收到远超上限的推送。查重与回写必须原子。
func TestCheckNotificationLimitMemoryCountsEachCallOnce(t *testing.T) {
	originalRedis := common.RedisEnabled
	originalCount := constant.NotifyLimitCount
	originalMinute := constant.NotificationLimitDurationMinute
	t.Cleanup(func() {
		common.RedisEnabled = originalRedis
		constant.NotifyLimitCount = originalCount
		constant.NotificationLimitDurationMinute = originalMinute
	})
	common.RedisEnabled = false
	constant.NotifyLimitCount = 5
	constant.NotificationLimitDurationMinute = 10

	const userId = 900777
	const racers = 24
	key := fmt.Sprintf("%d:%s", userId, dto.NotifyTypeQuotaExceed)
	notifyLimitStore.Delete(key)
	t.Cleanup(func() { notifyLimitStore.Delete(key) })

	start := make(chan struct{})
	var wg sync.WaitGroup
	var allowed atomic.Int32
	for range racers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			canSend, err := CheckNotificationLimit(userId, dto.NotifyTypeQuotaExceed)
			require.NoError(t, err)
			if canSend {
				allowed.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()

	require.Equal(t, int32(constant.NotifyLimitCount), allowed.Load(),
		"24路并发通知只放行窗口上限条数，实际放行%d", allowed.Load())

	stored, ok := notifyLimitStore.Load(key)
	require.True(t, ok)
	record, isRecord := stored.(limitCount)
	require.True(t, isRecord)
	require.Equal(t, racers, record.Count,
		"每次调用都必须计数一次，不得因并发读写互相覆盖（实际%d）", record.Count)
}
