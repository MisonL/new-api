package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

// 待支付订单只存 PlanId，履约时按「当前」套餐落权益：用户下单后管理员改
// 套餐额度、周期或升级分组，已支付的固定金额会拿到错误版本的权益。订单
// 创建时必须冻结当时的套餐快照，履约只认快照。
func TestCompleteSubscriptionOrderUsesFrozenPlanSnapshot(t *testing.T) {
	db := openTestDB(t, &User{}, &SubscriptionPlan{}, &SubscriptionOrder{},
		&UserSubscription{}, &TopUp{}, &Log{}, &QuotaRefundRecord{})
	previousDB, previousLogDB := DB, LOG_DB
	DB, LOG_DB = db, db
	t.Cleanup(func() { DB, LOG_DB = previousDB, previousLogDB })
	previousRedis := common.RedisEnabled
	common.RedisEnabled = false
	t.Cleanup(func() { common.RedisEnabled = previousRedis })

	require.NoError(t, db.Create(&User{
		Id: 9721, Username: "sub-snapshot-buyer", Password: "test-password",
		Group: "default", Status: common.UserStatusEnabled,
	}).Error)

	plan := &SubscriptionPlan{
		Id: 9721, Title: "starter", PriceAmount: 10, Currency: "USD",
		DurationUnit: SubscriptionDurationMonth, DurationValue: 1,
		TotalAmount: 1000, QuotaResetPeriod: SubscriptionResetNever,
		UpgradeGroup: "vip", Enabled: true,
	}
	require.NoError(t, db.Create(plan).Error)

	order := &SubscriptionOrder{
		UserId: 9721, PlanId: plan.Id, Money: plan.PriceAmount,
		TradeNo: "SUBSNAP0001", PaymentMethod: "alipay",
		PaymentProvider: PaymentProviderEpay, Status: common.TopUpStatusPending,
		CreateTime: common.GetTimestamp(),
	}
	// Insert必须把当时的套餐写进 PlanSnapshot。
	require.NoError(t, order.Insert())

	var persisted SubscriptionOrder
	require.NoError(t, db.Where("trade_no = ?", order.TradeNo).First(&persisted).Error)
	require.Contains(t, persisted.PlanSnapshot, "\"total_amount\":1000",
		"下单时冻结的快照必须记录原始 total_amount")

	//下单后管理员把套餐改成完全不同的规格。
	require.NoError(t, db.Model(&SubscriptionPlan{}).Where("id = ?", plan.Id).
		Updates(map[string]any{"total_amount": 999999, "upgrade_group": ""}).Error)
	// 管理端改套餐后必须让计划缓存失效，否则回退路径读到的是缓存里的旧值，
	// 探针会以错误的原因通过。
	InvalidateSubscriptionPlanCache(plan.Id)

	require.NoError(t, CompleteSubscriptionOrder(order.TradeNo, "{}", PaymentProviderEpay, ""))

	var sub UserSubscription
	require.NoError(t, db.Where("user_id = ? AND plan_id = ?", 9721, plan.Id).First(&sub).Error)
	require.EqualValues(t, 1000, sub.AmountTotal,
		"权益额度必须取下单时快照，不能用改后的套餐")
	require.Equal(t, "vip", sub.UpgradeGroup,
		"升级分组必须取下单时快照")

	var buyer User
	require.NoError(t, db.First(&buyer, 9721).Error)
	require.Equal(t, "vip", buyer.Group,
		"下单时承诺的升级分组必须生效")
}

// 无快照的历史 pending订单必须保持旧语义：仍按现行套餐履约，不能因缺字段
// 报错而卡住已在途的支付回调。
func TestCompleteSubscriptionOrderFallsBackToLivePlanForLegacyOrder(t *testing.T) {
	db := openTestDB(t, &User{}, &SubscriptionPlan{}, &SubscriptionOrder{},
		&UserSubscription{}, &TopUp{}, &Log{}, &QuotaRefundRecord{})
	previousDB, previousLogDB := DB, LOG_DB
	DB, LOG_DB = db, db
	t.Cleanup(func() { DB, LOG_DB = previousDB, previousLogDB })
	previousRedis := common.RedisEnabled
	common.RedisEnabled = false
	t.Cleanup(func() { common.RedisEnabled = previousRedis })

	require.NoError(t, db.Create(&User{
		Id: 9722, Username: "sub-legacy-buyer", Password: "test-password",
		Group: "default", Status: common.UserStatusEnabled,
	}).Error)
	plan := &SubscriptionPlan{
		Id: 9722, Title: "legacy", PriceAmount: 20, Currency: "USD",
		DurationUnit: SubscriptionDurationMonth, DurationValue: 1,
		TotalAmount: 5000, QuotaResetPeriod: SubscriptionResetNever, Enabled: true,
	}
	require.NoError(t, db.Create(plan).Error)

	//手工插入一条没有快照的旧订单，模拟升级前创建的在途订单。
	require.NoError(t, db.Create(&SubscriptionOrder{
		UserId: 9722, PlanId: plan.Id, Money: plan.PriceAmount,
		TradeNo: "SUBSNAP0002", PaymentMethod: "alipay",
		PaymentProvider: PaymentProviderEpay, Status: common.TopUpStatusPending,
		CreateTime: common.GetTimestamp(), PlanSnapshot: "",
	}).Error)

	require.NoError(t, CompleteSubscriptionOrder("SUBSNAP0002", "{}", PaymentProviderEpay, ""))
	var sub UserSubscription
	require.NoError(t, db.Where("user_id = ? AND plan_id = ?", 9722, plan.Id).First(&sub).Error)
	require.EqualValues(t, 5000, sub.AmountTotal, "缺快照时按现行套餐履约")
}
