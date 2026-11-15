package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// Quota charged during the final batch interval lives only in memory until the
// ticker fires. FlushBatchUpdates is the graceful-shutdown hook that writes it
// out; without it a SIGTERM in that window loses the delta permanently.
func TestFlushBatchUpdatesWritesPendingCounters(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateStoresForTest()
	t.Cleanup(resetBatchUpdateStoresForTest)

	user := User{
		Username: "flush_user",
		Password: "password",
		Quota:    1000,
	}
	require.NoError(t, DB.Create(&user).Error)

	addNewRecord(BatchUpdateTypeUserQuota, user.Id, -250)
	require.NoError(t, DB.First(&User{}, user.Id).Error)

	var before User
	require.NoError(t, DB.First(&before, user.Id).Error)
	require.Equal(t, 1000, before.Quota, "delta must still be pending before the flush")

	FlushBatchUpdates()

	var after User
	require.NoError(t, DB.First(&after, user.Id).Error)
	require.Equal(t, 750, after.Quota)
}

// The flush runs on a path that can race the background ticker, so it must be
// callable repeatedly without applying the same delta twice.
func TestFlushBatchUpdatesIsIdempotentWhenNothingIsPending(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateStoresForTest()
	t.Cleanup(resetBatchUpdateStoresForTest)

	user := User{
		Username: "flush_idempotent_user",
		Password: "password",
		Quota:    1000,
	}
	require.NoError(t, DB.Create(&user).Error)

	addNewRecord(BatchUpdateTypeUserQuota, user.Id, -100)
	FlushBatchUpdates()
	FlushBatchUpdates()
	FlushBatchUpdates()

	var after User
	require.NoError(t, DB.First(&after, user.Id).Error)
	require.Equal(t, 900, after.Quota)
}

func TestBatchUpdateRequeuesFailedUserDelta(t *testing.T) {
	previousDB := DB
	db := openTestDB(t)
	DB = db
	t.Cleanup(func() {
		DB = previousDB
		resetBatchUpdateStoresForTest()
	})
	resetBatchUpdateStoresForTest()

	addNewRecord(BatchUpdateTypeUserQuota, 1, -125)
	batchUpdate()

	batchUpdateLocks[BatchUpdateTypeUserQuota].Lock()
	requeued := batchUpdateStores[BatchUpdateTypeUserQuota][1]
	batchUpdateLocks[BatchUpdateTypeUserQuota].Unlock()
	require.Equal(t, -125, requeued, "a failed database write must remain pending")

	require.NoError(t, db.AutoMigrate(&User{}))
	user := User{Id: 1, Username: "requeue_user", Password: "password", Quota: 1000}
	require.NoError(t, db.Create(&user).Error)
	batchUpdate()

	var after User
	require.NoError(t, db.First(&after, user.Id).Error)
	require.Equal(t, 875, after.Quota, "the failed delta must be applied after the database recovers")

	addNewRecord(BatchUpdateTypeUserQuota, user.Id, -125)
	batchUpdate()
	require.NoError(t, db.First(&after, user.Id).Error)
	require.Equal(t, 750, after.Quota)
}

// 关闭时的最后一批刷盘失败只会把增量放回内存，周期写入器此时已经停止：
// 这份增量不会再有人消费，重启即永久丢失。此前 FlushBatchUpdates 返回 void，
// main 无从知道并正常退出；现在必须把「刷盘后仍在内存里的条数」报出来。
func TestFlushBatchUpdatesReportsPendingDeltasWhenWriteFails(t *testing.T) {
	resetBatchUpdateStoresForTest()
	t.Cleanup(resetBatchUpdateStoresForTest)

	// 用独立内存库做失败注入：本包的 TestMain 共用同一个 :memory: 库，删表会
	// 破坏后续所有用例（AutoMigrate 只在 TestMain 里跑一次）。
	brokenDB := openTestDB(t, &User{})
	user := User{
		Username: "flush_pending_user",
		Password: "password",
		Quota:    1000,
	}
	require.NoError(t, brokenDB.Create(&user).Error)
	require.NoError(t, brokenDB.Migrator().DropTable(&User{}))

	previousDB := DB
	DB = brokenDB
	t.Cleanup(func() { DB = previousDB })

	addNewRecord(BatchUpdateTypeUserQuota, user.Id, -250)
	pending := FlushBatchUpdatesReportingPending()
	require.NotZero(t, pending, "a failed flush must report the deltas still held in memory")
	require.Equal(t, pending, PendingBatchUpdateCount())
}

func TestFlushBatchUpdatesReportsZeroAfterSuccessfulFlush(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateStoresForTest()
	t.Cleanup(resetBatchUpdateStoresForTest)

	user := User{
		Username: "flush_clean_user",
		Password: "password",
		Quota:    1000,
	}
	require.NoError(t, DB.Create(&user).Error)

	addNewRecord(BatchUpdateTypeUserQuota, user.Id, -250)
	require.Zero(t, FlushBatchUpdatesReportingPending())

	var after User
	require.NoError(t, DB.First(&after, user.Id).Error)
	require.Equal(t, 750, after.Quota)
}
