package model

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

// 额度增量的目标行被硬删时，UPDATE命中0行且不报错：原先静默「成功」，
// 扣掉的额度凭空消失。现在必须回探存在性并把缺失报成错误。
func TestDecreaseUserQuotaReportsMissingTarget(t *testing.T) {
	db := openTestDB(t, &User{}, &Log{}, &BatchUpdateFlushBatch{})
	previousDB, previousLogDB := DB, LOG_DB
	DB, LOG_DB = db, db
	t.Cleanup(func() { DB, LOG_DB = previousDB, previousLogDB })

	err := DecreaseUserQuota(9731, 100, true)
	require.ErrorIs(t, err, ErrQuotaTargetMissing)

	err = IncreaseUserQuota(9731, 100, true)
	require.ErrorIs(t, err, ErrQuotaTargetMissing)

	//同值更新在 MySQL上也可能0行，但只要行存在就不是丢账。
	require.NoError(t, db.Create(&User{
		Id: 9732, Username: "quota-target-live", Password: "test-password",
		Quota: 0, Group: "default", Status: common.UserStatusEnabled,
	}).Error)
	require.NoError(t, DecreaseUserQuota(9732, 0, true))
}

func TestTokenQuotaReportsMissingTarget(t *testing.T) {
	db := openTestDB(t, &Token{}, &Log{})
	previousDB, previousLogDB := DB, LOG_DB
	DB, LOG_DB = db, db
	t.Cleanup(func() { DB, LOG_DB = previousDB, previousLogDB })

	err := IncreaseTokenQuota(9733, "missing-token-key", 100)
	require.ErrorIs(t, err, ErrQuotaTargetMissing)

	err = DecreaseTokenQuota(9733, "missing-token-key", 100)
	require.ErrorIs(t, err, ErrQuotaTargetMissing)
}

// 批量刷盘对缺失目标行不能重新入队：行永远不会回来，每个刷盘周期都会
// 再失败一次形成永久循环。丢弃增量并留下可对账的错误日志；真实SQL错误
// 仍然重入队等下次重试。
func TestBatchFlushDropsMissingTargetAndLogs(t *testing.T) {
	db := openTestDB(t, &User{}, &Token{}, &Log{}, &BatchUpdateFlushBatch{})
	previousDB, previousLogDB := DB, LOG_DB
	DB, LOG_DB = db, db
	previousBatch := common.BatchUpdateEnabled
	common.BatchUpdateEnabled = true
	t.Cleanup(func() {
		common.BatchUpdateEnabled = previousBatch
		DB, LOG_DB = previousDB, previousLogDB
		resetBatchUpdateStoresForTest()
	})
	resetBatchUpdateStoresForTest()

	addNewRecord(BatchUpdateTypeUserQuota, 9734, -500)
	addNewRecord(BatchUpdateTypeTokenQuota, 9735, -300)
	FlushBatchUpdates()

	require.EqualValues(t, 0, PendingBatchUpdateCount(),
		"缺失目标的增量必须丢弃，不得重入队")

	var dropLogs []Log
	require.NoError(t, db.Where("type = ?", LogTypeError).Find(&dropLogs).Error)
	require.GreaterOrEqual(t, len(dropLogs), 2, "用户与令牌丢账各留一条对账日志")
	foundUser, foundToken := false, false
	for _, log := range dropLogs {
		if strings.Contains(log.Content, "target=user") && strings.Contains(log.Content, "id=9734") {
			foundUser = true
		}
		if strings.Contains(log.Content, "target=token") && strings.Contains(log.Content, "id=9735") {
			foundToken = true
		}
	}
	require.True(t, foundUser, "用户丢账日志必须带目标类型与ID")
	require.True(t, foundToken, "令牌丢账日志必须带目标类型与ID")
}

func TestBatchFlushRequeuesRealSQLError(t *testing.T) {
	db := openTestDB(t, &User{}, &Log{}, &BatchUpdateFlushBatch{})
	previousDB, previousLogDB := DB, LOG_DB
	DB, LOG_DB = db, db
	previousBatch := common.BatchUpdateEnabled
	common.BatchUpdateEnabled = true
	t.Cleanup(func() {
		common.BatchUpdateEnabled = previousBatch
		DB, LOG_DB = previousDB, previousLogDB
		resetBatchUpdateStoresForTest()
	})
	resetBatchUpdateStoresForTest()

	require.NoError(t, db.Create(&User{
		Id: 9736, Username: "batch-requeue-live", Password: "test-password",
		Quota: 1000, Group: "default", Status: common.UserStatusEnabled,
	}).Error)
	require.NoError(t, db.Exec(
		`CREATE TRIGGER user_quota_batch_fail BEFORE UPDATE ON users BEGIN SELECT RAISE(ABORT, 'injected batch flush failure'); END;`,
	).Error)

	addNewRecord(BatchUpdateTypeUserQuota, 9736, -100)
	FlushBatchUpdates()
	require.EqualValues(t, 1, PendingBatchUpdateCount(),
		"行存在但写入失败属于可重试错误，必须重新入队")

	var dropLogs []Log
	require.NoError(t, db.Where("type = ? AND content LIKE ?", LogTypeError, "%丢账%").Find(&dropLogs).Error)
	require.Empty(t, dropLogs, "可重试失败不得记成丢账")

	require.NoError(t, db.Exec("DROP TRIGGER user_quota_batch_fail").Error)
	FlushBatchUpdates()
	var user User
	require.NoError(t, db.First(&user, 9736).Error)
	require.Equal(t, 900, user.Quota, "触发器移除后重试必须把增量落库")
	require.EqualValues(t, 0, PendingBatchUpdateCount())
}
