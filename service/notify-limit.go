package service

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/bytedance/gopkg/util/gopool"
)

// notifyLimitStore is used for in-memory rate limiting when Redis is disabled
var (
	notifyLimitStore sync.Map
	cleanupOnce      sync.Once
)

type limitCount struct {
	Count     int
	Timestamp time.Time
}

func getDuration() time.Duration {
	minute := constant.NotificationLimitDurationMinute
	if minute <= 0 {
		// 过期时间为 0 时 SETNX 写入的计数永不过期，计数器填满后会永久
		// 阻断配额通知；回退默认窗口。
		minute = 10
	}
	return time.Duration(minute) * time.Minute
}

// startCleanupTask starts a background task to clean up expired entries
func startCleanupTask() {
	gopool.Go(func() {
		for {
			time.Sleep(time.Hour)
			// 清理协程一旦因 panic 退出，过期计数将永久留在内存里，
			// 受限通知类型会一直被限流。单轮异常只记录，下一轮继续。
			common.RunMaintenanceTickSafely("notify limit cleanup", func() {
				now := time.Now()
				notifyLimitStore.Range(func(key, value interface{}) bool {
					if limit, ok := value.(limitCount); ok {
						if now.Sub(limit.Timestamp) >= getDuration() {
							notifyLimitStore.Delete(key)
						}
					}
					return true
				})
			})
		}
	})
}

// CheckNotificationLimit checks if the user has exceeded their notification limit
// Returns true if the user can send notification, false if limit exceeded
func CheckNotificationLimit(userId int, notifyType string) (bool, error) {
	if common.RedisEnabled {
		return checkRedisLimit(userId, notifyType)
	}
	return checkMemoryLimit(userId, notifyType)
}

func checkRedisLimit(userId int, notifyType string) (bool, error) {
	ctx := context.Background()
	// key 不带小时后缀：带上会让窗口在整点重置，NOTIFICATION_LIMIT_DURATION_MINUTE
	// 大于 60 时设置根本不生效。
	key := fmt.Sprintf("notify_limit:%d:%s", userId, notifyType)

	// SETNX 只在窗口开始时写入过期时间，INCR 会保留原 TTL；放在同一事务里，
	// 避免首次并发请求产生永不过期的计数。
	pipe := common.RDB.TxPipeline()
	pipe.SetNX(ctx, key, 0, getDuration())
	incr := pipe.Incr(ctx, key)
	if _, err := pipe.Exec(ctx); err != nil {
		return false, fmt.Errorf("failed to increment notification count: %w", err)
	}

	return incr.Val() <= int64(constant.NotifyLimitCount), nil
}

func checkMemoryLimit(userId int, notifyType string) (bool, error) {
	// Ensure cleanup task is started
	cleanupOnce.Do(startCleanupTask)

	key := fmt.Sprintf("%d:%s", userId, notifyType)
	limit := constant.NotifyLimitCount

	// Load -> 加一 -> Store 在并发下会互相覆盖：两个通知各自读到同一个旧
	//计数、各自写回，一次通知被计成零次，窗口限流形同虚设。改成对快照的
	// CompareAndSwap 重试循环：计数与窗口判定原子推进。
	for {
		now := time.Now()
		var snapshot limitCount
		found := false
		if value, ok := notifyLimitStore.Load(key); ok {
			entry, isLimitCount := value.(limitCount)
			if !isLimitCount {
				notifyLimitStore.Delete(key)
				continue
			}
			snapshot = entry
			found = true
		}

		next := snapshot
		if !found || now.Sub(snapshot.Timestamp) >= getDuration() {
			next = limitCount{Count: 0, Timestamp: now}
		}
		next.Count++

		if found {
			if notifyLimitStore.CompareAndSwap(key, snapshot, next) {
				return next.Count <= limit, nil
			}
			continue
		}
		if _, loaded := notifyLimitStore.LoadOrStore(key, next); !loaded {
			return next.Count <= limit, nil
		}
		// 另一协程先建了条目：下一轮以它为快照重试。
	}
}
