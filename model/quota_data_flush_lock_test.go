package model

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// 看板刷盘曾在持有 CacheQuotaDataLock 期间执行无超时的数据库事务：DB 一
// 阻塞，所有请求侧的 LogQuotaData 都在锁上排队，看板聚合随请求停摆。
// 修复后锁只保护内存缓存交换，DB 写入在锁外执行。
func TestQuotaDataFlushDoesNotHoldLockDuringDatabaseWrite(t *testing.T) {
	CacheQuotaDataLock.Lock()
	CacheQuotaData = make(map[quotaDataBucketKey]*QuotaData)
	pendingQuotaDataFlushes = nil
	CacheQuotaDataLock.Unlock()
	t.Cleanup(func() {
		CacheQuotaDataLock.Lock()
		CacheQuotaData = make(map[quotaDataBucketKey]*QuotaData)
		pendingQuotaDataFlushes = nil
		CacheQuotaDataLock.Unlock()
	})

	LogQuotaData(1, "lock-test-user", "lock-test-model", 100, time.Now().Unix(), 0)

	var slow atomic.Bool
	slow.Store(true)
	require.NoError(t, DB.Callback().Create().Before("gorm:create").Register("test:slow_quota_flush", func(tx *gorm.DB) {
		if slow.Load() {
			time.Sleep(500 * time.Millisecond)
		}
	}))
	t.Cleanup(func() {
		slow.Store(false)
		_ = DB.Callback().Create().Remove("test:slow_quota_flush")
	})

	done := make(chan struct{})
	go func() {
		SaveQuotaDataCacheWithContext(context.Background())
		close(done)
	}()

	// 等刷盘进入数据库写入阶段（此时锁必须已经释放）。
	time.Sleep(100 * time.Millisecond)
	start := time.Now()
	LogQuotaData(2, "lock-test-user", "lock-test-model", 50, time.Now().Unix(), 0)
	elapsed := time.Since(start)
	require.Less(t, elapsed, 200*time.Millisecond,
		"请求侧聚合不得被刷盘的数据库写入阻塞（实际 %s）", elapsed)
	<-done
}
