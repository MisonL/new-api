package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// 去重/预留记录只服务重试窗口，超过保留期必须可清理；未过期的行必须保留
// （仍在重试窗口内的 lost-ack 重试依赖它们去重）。
func TestCleanupQuotaRefundRecordsRemovesOnlyExpiredRows(t *testing.T) {
	db := openTestDB(t, &QuotaRefundRecord{})
	previousDB := DB
	DB = db
	t.Cleanup(func() { DB = previousDB })

	now := time.Now()
	require.NoError(t, DB.Create(&QuotaRefundRecord{
		Scope: "task", RefId: "old", Component: "refund", AttemptToken: "t1", Quota: 1,
		CreatedAt: now.Add(-8 * 24 * time.Hour).Unix(),
	}).Error)
	require.NoError(t, DB.Create(&QuotaRefundRecord{
		Scope: "task", RefId: "fresh", Component: "refund", AttemptToken: "t2", Quota: 1,
		CreatedAt: now.Add(-time.Hour).Unix(),
	}).Error)

	deleted, err := CleanupQuotaRefundRecords(now.Add(-7 * 24 * time.Hour))
	require.NoError(t, err)
	require.EqualValues(t, 1, deleted)

	var count int64
	require.NoError(t, DB.Model(&QuotaRefundRecord{}).Count(&count).Error)
	require.EqualValues(t, 1, count)

	var remaining QuotaRefundRecord
	require.NoError(t, DB.First(&remaining).Error)
	require.Equal(t, "fresh", remaining.RefId)
}
