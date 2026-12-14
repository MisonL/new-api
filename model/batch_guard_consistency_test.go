package model

import (
	"fmt"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

// 批量更新模式下额度增量先改缓存、后落库（间隔 5s），而带守卫的扣减
// （预扣钱包/令牌）直接查 DB。两者错位会造成：
//   - 退款/充值增量未落库 → 立刻重试被按旧 DB 值误拒（伪 403）；
//   - 在途扣减未落库 → 守卫按虚高余额放行 → flush 后余额为负。
//
// 修复：守卫扣减前先把该目标的在队增量定向写库（失败放回队列并报错），
// 读库回源叠加在队增量给出逻辑余额。回归点：两处都曾忽视内存队列。
func setupBatchGuardTest(t *testing.T) {
	t.Helper()
	db := openTestDB(t, &User{}, &Token{}, &QuotaRefundRecord{})

	previousDB, previousLogDB := DB, LOG_DB
	previousBatchEnabled := common.BatchUpdateEnabled
	DB, LOG_DB = db, db
	common.BatchUpdateEnabled = true
	initCol()
	t.Cleanup(func() {
		DB, LOG_DB = previousDB, previousLogDB
		common.BatchUpdateEnabled = previousBatchEnabled
		// 清掉本用例残留的队列增量，避免污染其它用例。
		for i := 0; i < BatchUpdateTypeCount; i++ {
			batchUpdateLocks[i].Lock()
			batchUpdateStores[i] = make(map[int]int)
			batchUpdateLocks[i].Unlock()
		}
		initCol()
		sqlDB, err := db.DB()
		if err == nil {
			_ = sqlDB.Close()
		}
	})
}

func seedBatchGuardUser(t *testing.T, id int, quota int) {
	t.Helper()
	require.NoError(t, DB.Create(&User{
		Id:       id,
		Username: fmt.Sprintf("batch-guard-user-%d", id),
		AffCode:  fmt.Sprintf("batch-guard-aff-%d", id),
		Email:    fmt.Sprintf("batch-guard-%d@example.com", id),
		Group:    "default",
		Status:   common.UserStatusEnabled,
		Quota:    quota,
	}).Error)
}

func seedBatchGuardToken(t *testing.T, id int, userId int, remain int) {
	t.Helper()
	require.NoError(t, DB.Create(&Token{
		Id:          id,
		UserId:      userId,
		Key:         fmt.Sprintf("batch-guard-token-%d", id),
		Name:        fmt.Sprintf("batch-guard-token-%d", id),
		Status:      common.TokenStatusEnabled,
		ExpiredTime: -1,
		RemainQuota: remain,
		Group:       "default",
	}).Error)
}

func readUserQuota(t *testing.T, id int) int {
	t.Helper()
	var quota int
	require.NoError(t, DB.Model(&User{}).Where("id = ?", id).Select("quota").Scan(&quota).Error)
	return quota
}

func readTokenRemain(t *testing.T, id int) int {
	t.Helper()
	var remain int
	require.NoError(t, DB.Model(&Token{}).Where("id = ?", id).Select("remain_quota").Scan(&remain).Error)
	return remain
}

// 在队充值增量必须让守卫看到：DB 1000 + 待落库 500 足以覆盖 1200 的扣减。
func TestGuardedUserQuotaDecreaseSeesPendingBatchCredit(t *testing.T) {
	setupBatchGuardTest(t)
	seedBatchGuardUser(t, 9701, 1000)

	require.NoError(t, IncreaseUserQuota(9701, 500, false))
	require.Equal(t, 1000, readUserQuota(t, 9701), "批量模式不应立即写库")

	require.NoError(t, DecreaseUserQuotaGuarded(9701, 1200), "守卫必须把在队充值增量算进来")
	require.Equal(t, 300, readUserQuota(t, 9701))
}

// 在队扣减增量必须先落库再判定：DB 1000 扣过 900 后剩 100，不允许再放行 200。
func TestGuardedUserQuotaDecreaseFlushesPendingBatchDebit(t *testing.T) {
	setupBatchGuardTest(t)
	seedBatchGuardUser(t, 9702, 1000)

	require.NoError(t, DecreaseUserQuota(9702, 900, false))
	require.Equal(t, 1000, readUserQuota(t, 9702))

	err := DecreaseUserQuotaGuarded(9702, 200)
	require.ErrorIs(t, err, ErrUserQuotaInsufficient, "在队扣减落库后余额只剩 100，必须拒绝")
	require.Equal(t, 100, readUserQuota(t, 9702), "余额不得被扣成负数")
}

// 令牌侧同构：在队扣减 600 后 remain=400，再守卫扣 500 必须拒绝。
func TestGuardedTokenQuotaDecreaseFlushesPendingBatchDebit(t *testing.T) {
	setupBatchGuardTest(t)
	seedBatchGuardUser(t, 9703, 1_000_000)
	seedBatchGuardToken(t, 97031, 9703, 1000)

	require.NoError(t, DecreaseTokenQuota(97031, "batch-guard-token-97031", 600))
	require.Equal(t, 1000, readTokenRemain(t, 97031))

	err := DecreaseTokenQuotaGuarded(97031, "batch-guard-token-97031", 500)
	require.ErrorIs(t, err, ErrTokenQuotaInsufficient)
	require.Equal(t, 400, readTokenRemain(t, 97031))
}

// 缓存未命中回源 DB 时，逻辑余额 = DB + 在队增量；否则退款后立即重试会
// 被按 DB 旧值误判额度不足。
func TestGetUserQuotaFallbackIncludesPendingBatchDelta(t *testing.T) {
	setupBatchGuardTest(t)
	seedBatchGuardUser(t, 9704, 500)

	require.NoError(t, IncreaseUserQuota(9704, 300, false))

	quota, err := GetUserQuota(9704, true)
	require.NoError(t, err)
	require.Equal(t, 800, quota, "回源结果必须叠加待落盘增量")
}
