package model

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// 刷盘是 SQL 层加法：提交成功但客户端只收到错误（连接中断、超时丢应答）时，
// 条目会留在缓存里被再次提交，同一笔用量被重复累加。批次号行与累加同事务
// 提交，第二次应用同一批必须直接跳过。
func TestQuotaDataFlushBatchAppliesExactlyOnce(t *testing.T) {
	db := openTestDB(t, &QuotaData{}, &QuotaDataFlushBatch{})
	previousDB := DB
	DB = db
	t.Cleanup(func() {
		DB = previousDB
		resetQuotaDataFlushState()
	})
	require.NoError(t, migrateQuotaDataUniqueIndex())

	batch := &quotaDataFlushBatch{
		id: "batch-applies-once",
		entries: map[quotaDataBucketKey]*QuotaData{
			{userId: 9, username: "u9", modelName: "m9", createdAt: 3600}: {
				UserID: 9, Username: "u9", ModelName: "m9", CreatedAt: 3600, Count: 1, Quota: 10, TokenUsed: 2,
			},
		},
	}
	require.NoError(t, flushQuotaDataBatchWithContext(context.Background(), batch))

	// 模拟首次提交成功但应答丢失后的重试：同一批次号再次提交。
	require.NoError(t, flushQuotaDataBatchWithContext(context.Background(), batch))

	var row QuotaData
	require.NoError(t, db.Where("user_id = ?", 9).First(&row).Error)
	require.Equal(t, 1, row.Count, "同一批重试不得重复累加次数")
	require.Equal(t, 10, row.Quota)
	require.Equal(t, 2, row.TokenUsed)

	var markers int64
	require.NoError(t, db.Model(&QuotaDataFlushBatch{}).Where("id = ?", batch.id).Count(&markers).Error)
	require.Equal(t, int64(1), markers, "批次号行只保留一条")
}

// 事务中途失败必须整体回滚（批次号行不落库），条目留在待重试批次里；
// 重试成功后只累加一次，之后的空刷盘不改动数据。
func TestSaveQuotaDataCacheRetriesFailedBatchOnce(t *testing.T) {
	db := openTestDB(t, &QuotaData{}, &QuotaDataFlushBatch{})
	previousDB := DB
	DB = db
	t.Cleanup(func() {
		DB = previousDB
		resetQuotaDataFlushState()
	})
	// 全局缓存可能带着前序用例（RecordConsumeLog 等路径）的桶，先复位再
	// 播种，计数断言才不依赖测试顺序（-shuffle 实测暴露）。
	resetQuotaDataFlushState()
	require.NoError(t, migrateQuotaDataUniqueIndex())

	LogQuotaData(8, "u8", "m8", 50, 3600, 5)

	const callbackName = "test:fail_quota_data_bucket_insert"
	require.NoError(t, db.Callback().Create().Before("gorm:create").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "quota_data" {
			tx.AddError(errors.New("injected quota_data insert failure"))
		}
	}))

	SaveQuotaDataCache()
	require.Equal(t, 1, quotaDataPendingEntryCount(), "事务失败的批次必须保留待重试")

	var count int64
	require.NoError(t, db.Model(&QuotaData{}).Count(&count).Error)
	require.Zero(t, count, "失败事务不得留下任何累加")

	require.NoError(t, db.Callback().Create().Remove(callbackName))

	SaveQuotaDataCache()
	require.Zero(t, quotaDataPendingEntryCount(), "重试成功后待重试批次必须清空")

	// 再次刷盘（无新数据）不得改动已落库的聚合。
	SaveQuotaDataCache()

	var row QuotaData
	require.NoError(t, db.Where("user_id = ?", 8).First(&row).Error)
	require.Equal(t, 1, row.Count)
	require.Equal(t, 50, row.Quota)
	require.Equal(t, 5, row.TokenUsed)
}

// 失败批次重试期间新产生的用量进入新的批次，两次累加都保留，且重试的
// 仍是失败时的快照增量——新用量不会被旧批次顺带重复提交。
func TestSaveQuotaDataCacheSeparatesRetryFromNewIncrements(t *testing.T) {
	db := openTestDB(t, &QuotaData{}, &QuotaDataFlushBatch{})
	previousDB := DB
	DB = db
	t.Cleanup(func() {
		DB = previousDB
		resetQuotaDataFlushState()
	})
	resetQuotaDataFlushState()
	require.NoError(t, migrateQuotaDataUniqueIndex())

	LogQuotaData(7, "u7", "m7", 10, 3600, 1)

	const callbackName = "test:fail_quota_data_bucket_insert_once_again"
	require.NoError(t, db.Callback().Create().Before("gorm:create").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "quota_data" {
			tx.AddError(errors.New("injected quota_data insert failure"))
		}
	}))
	SaveQuotaDataCache()
	require.NoError(t, db.Callback().Create().Remove(callbackName))

	// 失败重试窗口内又产生一笔用量。
	LogQuotaData(7, "u7", "m7", 100, 3600, 10)

	SaveQuotaDataCache()

	var row QuotaData
	require.NoError(t, db.Where("user_id = ?", 7).First(&row).Error)
	require.Equal(t, 2, row.Count, "两笔用量各累加一次")
	require.Equal(t, 110, row.Quota)
	require.Equal(t, 11, row.TokenUsed)
}
