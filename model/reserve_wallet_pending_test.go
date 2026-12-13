package model

import (
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

// 批量更新器尚未落库的额度增量必须计入预留的余额守卫：quota 列可能还没反映
// 最近的扣减，只看 DB 会放行一个实际会透支的预留。
func TestApplyReserveWalletToTargetCountsPendingQuotaDelta(t *testing.T) {
	db := openTestDB(t, &User{}, &QuotaRefundRecord{})
	previousDB := DB
	DB = db
	t.Cleanup(func() { DB = previousDB })

	const userId = 8801
	require.NoError(t, DB.Create(&User{
		Id:       userId,
		Username: "reserve-pending-user",
		Status:   common.UserStatusEnabled,
		Quota:    100,
	}).Error)

	// 注入「已扣 80 但尚未落库」的待写增量。
	previousStores, previousLocks := batchUpdateStores, batchUpdateLocks
	batchUpdateStores = make([]map[int]int, BatchUpdateTypeCount)
	batchUpdateLocks = make([]sync.Mutex, BatchUpdateTypeCount)
	for i := range batchUpdateStores {
		batchUpdateStores[i] = make(map[int]int)
	}
	batchUpdateStores[BatchUpdateTypeUserQuota][userId] = -80
	t.Cleanup(func() {
		batchUpdateStores, batchUpdateLocks = previousStores, previousLocks
	})

	// 有效可用额度 = 100 - 80 = 20，预留 50 必须被拒绝。
	_, _, err := ApplyReserveWalletToTarget("probe", "ref-pending", userId, 50)
	require.ErrorIs(t, err, ErrUserQuotaInsufficient, "待落库的扣减必须计入守卫")

	var user User
	require.NoError(t, DB.First(&user, userId).Error)
	require.Equal(t, 100, user.Quota, "被拒绝的预留不得扣减额度")

	// 待落库增量清空后，同样的预留可以成功。
	batchUpdateLocks[BatchUpdateTypeUserQuota].Lock()
	batchUpdateStores[BatchUpdateTypeUserQuota][userId] = 0
	batchUpdateLocks[BatchUpdateTypeUserQuota].Unlock()
	_, gap, err := ApplyReserveWalletToTarget("probe", "ref-pending", userId, 50)
	require.NoError(t, err)
	require.EqualValues(t, 50, gap)
	require.NoError(t, DB.First(&user, userId).Error)
	require.Equal(t, 50, user.Quota)
}
