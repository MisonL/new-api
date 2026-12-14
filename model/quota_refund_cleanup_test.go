package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// 记录清理按 scope 区分保留期：请求级（预留账本、冲刷）几天即死；任务级
// 去重记录可能被停机无限期推迟到恢复后才重试，必须保留更久（180 天）。
func TestCleanupQuotaRefundRecordsScopeAwareRetention(t *testing.T) {
	db := openTestDB(t, &QuotaRefundRecord{})
	previousDB := DB
	DB = db
	t.Cleanup(func() { DB = previousDB })

	now := time.Now()
	seed := func(scope, refID string, age time.Duration) {
		require.NoError(t, DB.Create(&QuotaRefundRecord{
			Scope: scope, RefId: refID, Component: "refund", AttemptToken: refID + "-t", Quota: 1,
			CreatedAt: now.Add(-age).Unix(),
		}).Error)
	}
	seed("billing-reserve", "reserve-old", 8*24*time.Hour)
	seed("billing-reserve", "reserve-fresh", time.Hour)
	seed("task", "task-old", 8*24*time.Hour)
	seed("task", "task-ancient", 181*24*time.Hour)

	deleted, err := CleanupQuotaRefundRecords(now)
	require.NoError(t, err)
	require.EqualValues(t, 2, deleted, "只删除请求级过期行与超 180 天的任务行")

	var remaining []QuotaRefundRecord
	require.NoError(t, DB.Order("ref_id").Find(&remaining).Error)
	require.Len(t, remaining, 2)
	require.Equal(t, "reserve-fresh", remaining[0].RefId)
	require.Equal(t, "task-old", remaining[1].RefId,
		"8 天前的任务记录必须保留：停机后的重试仍依赖它去重")
}
