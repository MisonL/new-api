package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// 批量刷盘把一批增量写库后返回错误（提交成功但回执丢失）时，重试不能再次
// 应用同一批增量。回归点：旧实现对每个目标做相对 UPDATE，任何错误都重新
// 入队；重投会让退款/结算增量二次入账。修复：一个周期一个批号 + 尝试令牌，
// 标记行与增量同事务提交，重试读到别人的令牌即跳过。
func setupBatchCycleIdempotencyTest(t *testing.T) {
	t.Helper()
	db := openTestDB(t, &User{}, &Token{}, &Channel{}, &BatchUpdateFlushBatch{})
	previousDB := DB
	DB = db
	initCol()
	t.Cleanup(func() {
		DB = previousDB
		initCol()
		sqlDB, err := db.DB()
		if err == nil {
			_ = sqlDB.Close()
		}
	})
}

func newTestBatchCycle(batchId string) *batchUpdateCycle {
	stores := make([]map[int]int, BatchUpdateTypeCount)
	for i := 0; i < BatchUpdateTypeCount; i++ {
		stores[i] = make(map[int]int)
	}
	return &batchUpdateCycle{batchId: batchId, stores: stores}
}

func TestBatchUpdateCycleAppliesExactlyOnceAcrossRetry(t *testing.T) {
	setupBatchCycleIdempotencyTest(t)
	seedBatchGuardUser(t, 9711, 1000)

	cycle := newTestBatchCycle("batch-idempotent")
	cycle.stores[BatchUpdateTypeUserQuota][9711] = -125
	cycle.userDeltas = collectUserBatchDeltas(cycle.stores)

	missing, err := applyBatchUpdateCycle(cycle)
	require.NoError(t, err)
	require.Empty(t, missing)
	require.Equal(t, 875, readUserQuota(t, 9711))

	// 模拟「已提交但调用方收到错误」后的整批重试：同一批号的新一次尝试。
	missing, err = applyBatchUpdateCycle(cycle)
	require.ErrorIs(t, err, errBatchUpdateAlreadyApplied)
	require.Empty(t, missing)
	require.Equal(t, 875, readUserQuota(t, 9711), "重试不得二次入账")

	// 新周期（新批号）正常应用。
	next := newTestBatchCycle("batch-next")
	next.stores[BatchUpdateTypeUserQuota][9711] = -100
	next.userDeltas = collectUserBatchDeltas(next.stores)
	_, err = applyBatchUpdateCycle(next)
	require.NoError(t, err)
	require.Equal(t, 775, readUserQuota(t, 9711))
}

func TestBatchUpdateCycleDropsMissingTargetButAppliesOthers(t *testing.T) {
	setupBatchCycleIdempotencyTest(t)
	seedBatchGuardUser(t, 9712, 1000)

	cycle := newTestBatchCycle("batch-missing")
	cycle.stores[BatchUpdateTypeUserQuota][9712] = -50
	cycle.stores[BatchUpdateTypeUserQuota][999999] = -70
	cycle.userDeltas = collectUserBatchDeltas(cycle.stores)

	missing, err := applyBatchUpdateCycle(cycle)
	require.NoError(t, err, "缺失目标不得让整批回滚")
	require.Len(t, missing, 1)
	require.Equal(t, 999999, missing[0].id)
	require.Equal(t, 950, readUserQuota(t, 9712), "存在的目标必须正常应用")
}
