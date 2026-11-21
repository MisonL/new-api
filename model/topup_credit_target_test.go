package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

// 用户自助删除只软删用户行。充值回调先把订单标记为已支付成功，再给用户
// 加额度：目标行不存在时 UPDATE影响0行且不报错，订单被记成成功、额度
// 却没有入账，支付平台也因为收到成功应答不再重试。必须显式失败让事务回滚。
func TestRechargeEpayFailsWhenTargetUserMissing(t *testing.T) {
	db := openTestDB(t, &TopUp{}, &User{})
	previous := DB
	DB = db
	t.Cleanup(func() { DB = previous })

	topUp := &TopUp{
		UserId:          97001,
		Amount:          1,
		TradeNo:         "epay-missing-user",
		PaymentMethod:   "alipay",
		PaymentProvider: PaymentProviderEpay,
		Status:          common.TopUpStatusPending,
		CreateTime:      common.GetTimestamp(),
	}
	require.NoError(t, db.Create(topUp).Error)

	require.Error(t, RechargeEpay(topUp.TradeNo, "127.0.0.1"))

	var reloaded TopUp
	require.NoError(t, db.Where("trade_no = ?", topUp.TradeNo).First(&reloaded).Error)
	require.Equal(t, common.TopUpStatusPending, reloaded.Status,
		"目标用户缺失时订单不得被标记为已支付成功")
}

func TestRechargeEpayCreditsExistingUser(t *testing.T) {
	db := openTestDB(t, &TopUp{}, &User{})
	previous := DB
	DB = db
	t.Cleanup(func() { DB = previous })

	require.NoError(t, db.Create(&User{Id: 97002, Username: "topup-credit", Quota: 0}).Error)
	topUp := &TopUp{
		UserId:          97002,
		Amount:          2,
		TradeNo:         "epay-existing-user",
		PaymentMethod:   "alipay",
		PaymentProvider: PaymentProviderEpay,
		Status:          common.TopUpStatusPending,
		CreateTime:      common.GetTimestamp(),
	}
	require.NoError(t, db.Create(topUp).Error)

	require.NoError(t, RechargeEpay(topUp.TradeNo, "127.0.0.1"))

	var user User
	require.NoError(t, db.First(&user, 97002).Error)
	require.Equal(t, int(topUpQuotaToCredit(topUp)), user.Quota)

	var reloaded TopUp
	require.NoError(t, db.Where("trade_no = ?", topUp.TradeNo).First(&reloaded).Error)
	require.Equal(t, common.TopUpStatusSuccess, reloaded.Status)
}
