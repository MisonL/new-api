package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

// Creem 回调此前漏了目标用户行守卫：客户邮箱为空时既不读用户行，也不检查
// UPDATE 影响行数，订单会被标记为成功而额度没有入账，支付平台收到成功应答
// 后不再重试。目标用户缺失必须让整个事务回滚。
func TestRechargeCreemFailsWhenTargetUserMissing(t *testing.T) {
	db := openTestDB(t, &TopUp{}, &User{})
	previous := DB
	DB = db
	t.Cleanup(func() { DB = previous })

	topUp := &TopUp{
		UserId:          97011,
		Amount:          3,
		TradeNo:         "creem-missing-user",
		PaymentMethod:   "creem",
		PaymentProvider: PaymentProviderCreem,
		Status:          common.TopUpStatusPending,
		CreateTime:      common.GetTimestamp(),
	}
	require.NoError(t, db.Create(topUp).Error)

	require.Error(t, RechargeCreem(topUp.TradeNo, "", "", "127.0.0.1"))

	var reloaded TopUp
	require.NoError(t, db.Where("trade_no = ?", topUp.TradeNo).First(&reloaded).Error)
	require.Equal(t, common.TopUpStatusPending, reloaded.Status,
		"目标用户缺失时订单不得被标记为已支付成功")
}

func TestRechargeCreemCreditsExistingUser(t *testing.T) {
	db := openTestDB(t, &TopUp{}, &User{})
	previous := DB
	DB = db
	t.Cleanup(func() { DB = previous })

	require.NoError(t, db.Create(&User{Id: 97012, Username: "creem-credit", Quota: 0}).Error)
	topUp := &TopUp{
		UserId:          97012,
		Amount:          4,
		TradeNo:         "creem-existing-user",
		PaymentMethod:   "creem",
		PaymentProvider: PaymentProviderCreem,
		Status:          common.TopUpStatusPending,
		CreateTime:      common.GetTimestamp(),
	}
	require.NoError(t, db.Create(topUp).Error)

	require.NoError(t, RechargeCreem(topUp.TradeNo, "", "", "127.0.0.1"))

	var user User
	require.NoError(t, db.First(&user, 97012).Error)
	require.Equal(t, 4, user.Quota)

	var reloaded TopUp
	require.NoError(t, db.Where("trade_no = ?", topUp.TradeNo).First(&reloaded).Error)
	require.Equal(t, common.TopUpStatusSuccess, reloaded.Status)
}
