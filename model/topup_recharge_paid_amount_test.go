package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func createPendingStripeTopUpForTest(t *testing.T, user User, amount int64, money float64) *TopUp {
	t.Helper()
	topUp := &TopUp{
		UserId:          user.Id,
		Amount:          amount,
		Money:           money,
		TradeNo:         "stripe-paid-amount-" + t.Name(),
		PaymentMethod:   PaymentMethodStripe,
		PaymentProvider: PaymentProviderStripe,
		CreateTime:      common.GetTimestamp(),
		Status:          common.TopUpStatusPending,
	}
	require.NoError(t, topUp.Insert())
	return topUp
}

func rechargeQuotaForTest(t *testing.T, userID int) int {
	t.Helper()
	var refreshed User
	require.NoError(t, DB.First(&refreshed, userID).Error)
	return refreshed.Quota
}

// 促销码可以���实际支付额低于订单金额。入账必须按实收换算，否则零支付或
// 大额折扣也发放全额额度；实收超过订单金额（例如用户被多收）也不能发放
// 超过订单承诺的额度。
func TestRechargeWithPaidAmountCreditsActualPayment(t *testing.T) {
	setupTopUpPaymentSecurityTestDB(t)
	previousQuota := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = previousQuota })

	user := User{Username: "paid-amount-user", Password: "Password123!", Role: common.RoleCommonUser, Status: common.UserStatusEnabled}
	require.NoError(t, DB.Create(&user).Error)
	topUp := createPendingStripeTopUpForTest(t, user, 100, 12.5)

	// 订单承诺 $12.50，实际只收到 $6.25（50% 促销）。
	require.NoError(t, RechargeWithPaidAmount(topUp.TradeNo, "cus_test", "127.0.0.1", 6.25))

	var refreshed TopUp
	require.NoError(t, DB.Where("trade_no = ?", topUp.TradeNo).First(&refreshed).Error)
	require.Equal(t, common.TopUpStatusSuccess, refreshed.Status)
	require.EqualValues(t, 6.25*500000, rechargeQuotaForTest(t, user.Id),
		"quota must follow the amount actually paid, not the order total")
}

func TestRechargeWithPaidAmountCapsOverPaymentAtOrderTotal(t *testing.T) {
	setupTopUpPaymentSecurityTestDB(t)
	previousQuota := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = previousQuota })

	user := User{Username: "over-paid-user", Password: "Password123!", Role: common.RoleCommonUser, Status: common.UserStatusEnabled}
	require.NoError(t, DB.Create(&user).Error)
	topUp := createPendingStripeTopUpForTest(t, user, 100, 12.5)

	require.NoError(t, RechargeWithPaidAmount(topUp.TradeNo, "cus_test", "127.0.0.1", 99))

	require.EqualValues(t, 12.5*500000, rechargeQuotaForTest(t, user.Id),
		"payment above the order total must not credit more than the order promised")
}

// 实收为 0（100% 折扣）时同样入账完成，但不发放额度。
func TestRechargeWithPaidAmountCreditsNothingForZeroPayment(t *testing.T) {
	setupTopUpPaymentSecurityTestDB(t)
	previousQuota := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = previousQuota })

	user := User{Username: "zero-paid-user", Password: "Password123!", Role: common.RoleCommonUser, Status: common.UserStatusEnabled}
	require.NoError(t, DB.Create(&user).Error)
	topUp := createPendingStripeTopUpForTest(t, user, 100, 12.5)

	require.NoError(t, RechargeWithPaidAmount(topUp.TradeNo, "cus_test", "127.0.0.1", 0))

	var refreshed TopUp
	require.NoError(t, DB.Where("trade_no = ?", topUp.TradeNo).First(&refreshed).Error)
	require.Equal(t, common.TopUpStatusSuccess, refreshed.Status)
	require.Zero(t, rechargeQuotaForTest(t, user.Id))
}
