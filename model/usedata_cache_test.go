package model

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// SaveQuotaDataCache 把内存里的看板聚合刷进 quota_data。原实现无论写库成功
// 与否都清空整个缓存：一次数据库抖动就丢掉整窗（默认 5 分钟）的聚合，且没有
// 任何重试机会——这条路径同时是优雅关闭时的最后一次落盘。
func TestSaveQuotaDataCacheKeepsFailedEntries(t *testing.T) {
	db := openTestDB(t, &QuotaData{}, &QuotaDataFlushBatch{})
	previous := DB
	DB = db
	t.Cleanup(func() {
		DB = previous
		resetQuotaDataFlushState()
	})
	// CacheQuotaData 是进程级全局缓存，前序用例经 RecordConsumeLog 等路径
	// 可能留下桶；先复位再播种，断言才不依赖测试顺序（-shuffle 实测暴露）。
	resetQuotaDataFlushState()

	LogQuotaData(1, "alice", "gpt-4", 100, 3600, 10)
	LogQuotaData(2, "bob", "gpt-4", 200, 3600, 20)

	// 让写库失败：删掉表。
	require.NoError(t, db.Migrator().DropTable(&QuotaData{}))

	SaveQuotaDataCache()

	require.Equal(t, 2, quotaDataPendingEntryCount(),
		"写库失败的聚合必须留在待重试批次里等待下次重试，不能被静默丢弃")

	// 表恢复后重试应把两条都落库并清空缓存。
	require.NoError(t, db.AutoMigrate(&QuotaData{}))
	SaveQuotaDataCache()

	require.Equal(t, 0, quotaDataPendingEntryCount(), "成功落库后缓存与待重试批次必须清空")

	var count int64
	require.NoError(t, db.Model(&QuotaData{}).Count(&count).Error)
	require.Equal(t, int64(2), count)
}

// 优雅关闭的最后一次落盘带有超时：DB 不可用时必须在窗口内返回，且未写入
// 的条目仍按「保留待重试」处理，不能被半途丢弃。
func TestSaveQuotaDataCacheWithContextStopsOnCancelledContext(t *testing.T) {
	db := openTestDB(t, &QuotaData{}, &QuotaDataFlushBatch{})
	previous := DB
	DB = db
	t.Cleanup(func() {
		DB = previous
		resetQuotaDataFlushState()
	})
	resetQuotaDataFlushState()

	LogQuotaData(1, "carol", "gpt-4", 300, 3600, 30)

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	SaveQuotaDataCacheWithContext(cancelled)

	require.Equal(t, 1, quotaDataPendingEntryCount(), "超时取消的条目必须留在待重试批次里等待重试")

	// 正常的下次刷盘仍应落库。
	SaveQuotaDataCache()
	var count int64
	require.NoError(t, db.Model(&QuotaData{}).Count(&count).Error)
	require.Equal(t, int64(1), count)
}

// quotaDataPendingEntryCount 统计尚未落库的桶增量：仍在缓存里的新用量
// 加上等待重试的批次。失败条目从缓存移入待重试批次，不能再只看缓存长度。
func quotaDataPendingEntryCount() int {
	CacheQuotaDataLock.Lock()
	defer CacheQuotaDataLock.Unlock()
	total := len(CacheQuotaData)
	for _, batch := range pendingQuotaDataFlushes {
		total += len(batch.entries)
	}
	return total
}

func resetQuotaDataFlushState() {
	CacheQuotaDataLock.Lock()
	defer CacheQuotaDataLock.Unlock()
	CacheQuotaData = make(map[quotaDataBucketKey]*QuotaData)
	pendingQuotaDataFlushes = nil
	lastQuotaDataFlushBatchCleanup = time.Time{}
}
