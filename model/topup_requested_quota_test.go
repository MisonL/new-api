package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/require"
)

// TOKENS 模式下前端提交的是 token 数量，而订单 Amount 是 int64 美元。
// 750000 tokens 折算成 1.50 美元会被截断成 1，入账只剩 500000 tokens：
// 用户付了 1.50 美元却少拿 250000。订单必须记录精确额度，回调按它入账。
func TestTopUpQuotaForDisplayAmountTokensModeKeepsFullAmount(t *testing.T) {
	previousQuota := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	previousDisplay := operation_setting.GetQuotaDisplayType()
	t.Cleanup(func() {
		common.QuotaPerUnit = previousQuota
		operation_setting.GetGeneralSetting().QuotaDisplayType = previousDisplay
	})
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeTokens

	require.EqualValues(t, 750000, TopUpQuotaForDisplayAmount(750000))
	require.EqualValues(t, 1, TopUpQuotaForDisplayAmount(1))
	require.EqualValues(t, 0, TopUpQuotaForDisplayAmount(0))
}

func TestTopUpQuotaForDisplayAmountCurrencyModeScalesByQuotaPerUnit(t *testing.T) {
	previousQuota := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	previousDisplay := operation_setting.GetQuotaDisplayType()
	t.Cleanup(func() {
		common.QuotaPerUnit = previousQuota
		operation_setting.GetGeneralSetting().QuotaDisplayType = previousDisplay
	})
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeUSD

	require.EqualValues(t, 2*500000, TopUpQuotaForDisplayAmount(2))
}

// 回调入账必须用订单记录的精确额度：TOKENS 模式下 750000 tokens 的订单
// 实付 1.50 美元、Amount 落库为 750000，入账就是 750000 tokens。
func TestRechargeEpayCreditsRequestedQuotaInTokensMode(t *testing.T) {
	setupTopUpPaymentSecurityTestDB(t)
	previousQuota := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	previousDisplay := operation_setting.GetQuotaDisplayType()
	t.Cleanup(func() {
		common.QuotaPerUnit = previousQuota
		operation_setting.GetGeneralSetting().QuotaDisplayType = previousDisplay
	})
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeTokens

	user := User{Username: "epay-tokens-user", Password: "Password123!", Role: common.RoleCommonUser, Status: common.UserStatusEnabled}
	require.NoError(t, DB.Create(&user).Error)

	topUp := &TopUp{
		UserId: user.Id,
		// Amount 是折算后的整数美元（1.5 美元截断成 1），精确额度在 RequestedQuota。
		Amount:          1,
		RequestedQuota:  TopUpQuotaForDisplayAmount(750000),
		Money:           1.5,
		TradeNo:         "epay-tokens-" + t.Name(),
		PaymentMethod:   "alipay",
		PaymentProvider: PaymentProviderEpay,
		CreateTime:      common.GetTimestamp(),
		Status:          common.TopUpStatusPending,
	}
	require.NoError(t, topUp.Insert())

	require.NoError(t, RechargeEpay(topUp.TradeNo, "127.0.0.1"))
	require.EqualValues(t, 750000, rechargeQuotaForTest(t, user.Id),
		"tokens-mode topup must credit the requested token amount, not a truncated dollar conversion")
}

// 该列上线前创建的历史订单没有 RequestedQuota，只能按 Amount 还原；
// 这条退路必须保持原语义，避免升级后老订单入账金额变化。
func TestRechargeEpayFallsBackToAmountForLegacyOrders(t *testing.T) {
	setupTopUpPaymentSecurityTestDB(t)
	previousQuota := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	previousDisplay := operation_setting.GetQuotaDisplayType()
	t.Cleanup(func() {
		common.QuotaPerUnit = previousQuota
		operation_setting.GetGeneralSetting().QuotaDisplayType = previousDisplay
	})
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeUSD

	user := User{Username: "epay-legacy-user", Password: "Password123!", Role: common.RoleCommonUser, Status: common.UserStatusEnabled}
	require.NoError(t, DB.Create(&user).Error)

	topUp := &TopUp{
		UserId:          user.Id,
		Amount:          3,
		Money:           3,
		TradeNo:         "epay-legacy-" + t.Name(),
		PaymentMethod:   "alipay",
		PaymentProvider: PaymentProviderEpay,
		CreateTime:      common.GetTimestamp(),
		Status:          common.TopUpStatusPending,
	}
	require.NoError(t, topUp.Insert())

	require.NoError(t, RechargeEpay(topUp.TradeNo, "127.0.0.1"))
	require.EqualValues(t, 3*500000, rechargeQuotaForTest(t, user.Id))
}

// Stripe 会重放同一个事件（回调超时、手动重发）。已入账的订单必须按成功
// 幂等返回：此前返回「充值订单状态错误」，处理器据此回 500，Stripe 就一直
// 重试下去，日志和告警被刷屏。重复入账也必须避免。
func TestRechargeWithPaidAmountIsIdempotentOnReplay(t *testing.T) {
	setupTopUpPaymentSecurityTestDB(t)
	previousQuota := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = previousQuota })

	user := User{Username: "stripe-replay-user", Password: "Password123!", Role: common.RoleCommonUser, Status: common.UserStatusEnabled}
	require.NoError(t, DB.Create(&user).Error)
	topUp := createPendingStripeTopUpForTest(t, user, 10, 5)

	require.NoError(t, RechargeWithPaidAmount(topUp.TradeNo, "cus_replay", "127.0.0.1", 5))
	credited := rechargeQuotaForTest(t, user.Id)
	require.EqualValues(t, 5*500000, credited)

	require.NoError(t, RechargeWithPaidAmount(topUp.TradeNo, "cus_replay", "127.0.0.1", 5),
		"a replayed webhook for an already-credited order must not fail")
	require.EqualValues(t, credited, rechargeQuotaForTest(t, user.Id), "a replay must not credit twice")
}

// Creem 也会重投同一个事件：已入账订单必须幂等成功，不重复发额度，也不能
// 让网关因为「订单状态错误」一直回 500 重试。
func TestRechargeCreemIsIdempotentOnReplay(t *testing.T) {
	setupTopUpPaymentSecurityTestDB(t)

	user := User{Username: "creem-replay-user", Password: "Password123!", Role: common.RoleCommonUser, Status: common.UserStatusEnabled}
	require.NoError(t, DB.Create(&user).Error)

	topUp := &TopUp{
		UserId:          user.Id,
		Amount:          500000,
		RequestedQuota:  500000,
		Money:           1.0,
		TradeNo:         "creem-replay-" + t.Name(),
		PaymentMethod:   PaymentMethodCreem,
		PaymentProvider: PaymentProviderCreem,
		CreateTime:      common.GetTimestamp(),
		Status:          common.TopUpStatusPending,
	}
	require.NoError(t, topUp.Insert())

	require.NoError(t, RechargeCreem(topUp.TradeNo, "buyer@example.com", "Buyer", "127.0.0.1"))
	credited := rechargeQuotaForTest(t, user.Id)
	require.EqualValues(t, 500000, credited)

	require.NoError(t, RechargeCreem(topUp.TradeNo, "buyer@example.com", "Buyer", "127.0.0.1"),
		"a replayed Creem webhook for an already-credited order must not fail")
	require.EqualValues(t, credited, rechargeQuotaForTest(t, user.Id), "a replay must not credit twice")

	var topupLogs int64
	require.NoError(t, DB.Model(&Log{}).
		Where("user_id = ? AND type = ?", user.Id, LogTypeTopup).
		Count(&topupLogs).Error)
	require.EqualValues(t, 1, topupLogs,
		"幂等重放不得再写一条额度为0的充值成功记录")
}
