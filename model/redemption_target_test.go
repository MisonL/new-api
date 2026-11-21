package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

// 兑换在事务里给用户加额度，随后把兑换码标成已使用。目标用户行被并发
// 硬删时 Update 命中 0 行、err 为 nil：不检查影响行数会把兑换码记成已用，
// 额度却没有落点。这里断言兑换明确失败且兑换码仍可用。
func TestRedeemFailsWhenUserRowMissing(t *testing.T) {
	db := openTestDB(t, &User{}, &Redemption{})
	previousDB, previousLogDB := DB, LOG_DB
	DB, LOG_DB = db, db
	t.Cleanup(func() { DB, LOG_DB = previousDB, previousLogDB })

	code := &Redemption{
		Key:         "redeem-missing-user",
		Status:      common.RedemptionCodeStatusEnabled,
		Quota:       500,
		CreatedTime: common.GetTimestamp(),
	}
	require.NoError(t, db.Create(code).Error)

	_, err := Redeem(code.Key, 9601)
	require.Error(t, err)

	var stored Redemption
	require.NoError(t, db.First(&stored, code.Id).Error)
	require.Equal(t, common.RedemptionCodeStatusEnabled, stored.Status, "失败时兑换码不得被标记为已使用")
}
