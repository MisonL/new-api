package model

import (
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func setupBatchFlushTest(t *testing.T) {
	t.Helper()
	db := openTestDB(t, &User{}, &Token{}, &QuotaRefundRecord{})
	previousDB := DB
	DB = db

	previousStores, previousLocks := batchUpdateStores, batchUpdateLocks
	batchUpdateStores = make([]map[int]int, BatchUpdateTypeCount)
	batchUpdateLocks = make([]sync.Mutex, BatchUpdateTypeCount)
	for i := range batchUpdateStores {
		batchUpdateStores[i] = make(map[int]int)
	}
	batchFlushTokenMu.Lock()
	previousOps := batchFlushOps
	batchFlushOps = map[int]map[int]batchFlushOp{}
	batchFlushTokenMu.Unlock()

	t.Cleanup(func() {
		DB = previousDB
		batchUpdateStores, batchUpdateLocks = previousStores, previousLocks
		batchFlushTokenMu.Lock()
		batchFlushOps = previousOps
		batchFlushTokenMu.Unlock()
	})
}

func userQuotaValue(t *testing.T, id int) int {
	t.Helper()
	var user User
	require.NoError(t, DB.First(&user, id).Error)
	return user.Quota
}

// 冲刷的正常路径：待落盘增量写库一次，令牌清空。
func TestFlushUserQuotaDeltaAppliesPendingDelta(t *testing.T) {
	setupBatchFlushTest(t)

	const userId = 8901
	require.NoError(t, DB.Create(&User{Id: userId, Username: "flush-user", Status: common.UserStatusEnabled, Quota: 100}).Error)

	requeueBatchDelta(BatchUpdateTypeUserQuota, userId, -30)
	require.NoError(t, flushUserQuotaDelta(userId))

	require.Equal(t, 70, userQuotaValue(t, userId))
	require.Zero(t, pendingUserQuotaDelta(userId))
	if _, ok := takeBatchFlushOp(BatchUpdateTypeUserQuota, userId); ok {
		t.Fatal("成功后不得残留未结操作")
	}
}

// 幂等原语：同一尝试令牌重放只应用一次；新令牌代表新的一笔，正常应用。
func TestApplyBatchFlushDeltaOnceIsIdempotentPerToken(t *testing.T) {
	setupBatchFlushTest(t)

	const userId = 8902
	require.NoError(t, DB.Create(&User{Id: userId, Username: "flush-once-user", Status: common.UserStatusEnabled, Quota: 100}).Error)

	require.NoError(t, applyBatchFlushDeltaOnce(BatchUpdateTypeUserQuota, userId, -30, "token-a"))
	require.NoError(t, applyBatchFlushDeltaOnce(BatchUpdateTypeUserQuota, userId, -30, "token-a"))
	require.Equal(t, 70, userQuotaValue(t, userId), "同一令牌重放不得二次扣减")

	require.NoError(t, applyBatchFlushDeltaOnce(BatchUpdateTypeUserQuota, userId, -10, "token-b"))
	require.Equal(t, 60, userQuotaValue(t, userId), "新令牌是一笔新增量")
}

// lost-ack 全链路：第一次冲刷已在服务端提交（增量 + 去重记录），调用方只收到
// 错误并把增量与令牌放回队列；下一次冲刷带同一令牌重试，必须识别为已应用，
// 不得把同一笔增量扣第二次。
func TestFlushUserQuotaDeltaLostAckRequeueDoesNotDoubleApply(t *testing.T) {
	setupBatchFlushTest(t)

	const userId = 8903
	require.NoError(t, DB.Create(&User{Id: userId, Username: "flush-lostack-user", Status: common.UserStatusEnabled, Quota: 100}).Error)

	// 模拟第一次冲刷：事务提交成功……
	require.NoError(t, applyBatchFlushDeltaOnce(BatchUpdateTypeUserQuota, userId, -30, "lostack-token"))
	require.Equal(t, 70, userQuotaValue(t, userId))
	// ……但客户端只收到错误：增量放回队列、未结操作保留。
	putBatchFlushOp(BatchUpdateTypeUserQuota, userId, batchFlushOp{token: "lostack-token", delta: -30})
	requeueBatchDelta(BatchUpdateTypeUserQuota, userId, -30)

	require.NoError(t, flushUserQuotaDelta(userId))
	require.Equal(t, 70, userQuotaValue(t, userId), "lost-ack 重试不得二次扣减")
	require.Zero(t, pendingUserQuotaDelta(userId))
}

// 令牌腿同构：lost-ack 重试只应用一次（remain_quota 加、used_quota 减）。
func TestFlushTokenQuotaDeltaLostAckDoesNotDoubleApply(t *testing.T) {
	setupBatchFlushTest(t)

	const tokenId = 8904
	require.NoError(t, DB.Create(&Token{
		Id: tokenId, UserId: 8901, Key: "flush-token-key", Name: "flush-token",
		Status: common.TokenStatusEnabled, ExpiredTime: -1,
		RemainQuota: 100, UsedQuota: 0,
	}).Error)

	require.NoError(t, applyBatchFlushDeltaOnce(BatchUpdateTypeTokenQuota, tokenId, 40, "token-lostack"))
	putBatchFlushOp(BatchUpdateTypeTokenQuota, tokenId, batchFlushOp{token: "token-lostack", delta: 40})
	requeueBatchDelta(BatchUpdateTypeTokenQuota, tokenId, 40)

	require.NoError(t, flushTokenQuotaDelta(tokenId))

	var token Token
	require.NoError(t, DB.First(&token, tokenId).Error)
	require.Equal(t, 140, token.RemainQuota, "remain_quota 只能加一次")
	require.Equal(t, -40, token.UsedQuota, "used_quota 只能减一次")
}

// 旧令牌只能结清它自己的增量：lost-ack 后、重试前又产生的新增量必须用新
// 令牌单独应用。旧实现把（旧 + 新增）合并后整体套旧令牌，旧事务已提交时
// 新增部分被一并跳过，形成少扣。
func TestBatchFlushRetryDoesNotSwallowNewDeltasUnderOldToken(t *testing.T) {
	setupBatchFlushTest(t)

	const userId = 8905
	require.NoError(t, DB.Create(&User{Id: userId, Username: "flush-merged-user", Status: common.UserStatusEnabled, Quota: 100}).Error)

	// 第一次冲刷 -30 已提交但回执丢失：未结操作 + 增量在队列。
	require.NoError(t, applyBatchFlushDeltaOnce(BatchUpdateTypeUserQuota, userId, -30, "token-old"))
	putBatchFlushOp(BatchUpdateTypeUserQuota, userId, batchFlushOp{token: "token-old", delta: -30})
	requeueBatchDelta(BatchUpdateTypeUserQuota, userId, -30)
	// 重试前又产生一笔新增量 -10，队列合并为 -40。
	requeueBatchDelta(BatchUpdateTypeUserQuota, userId, -10)

	require.NoError(t, flushUserQuotaDelta(userId))
	require.Equal(t, 60, userQuotaValue(t, userId),
		"旧增量只应用一次（70），新增量 -10 必须单独落账（60）")
	require.Zero(t, pendingUserQuotaDelta(userId))
}
