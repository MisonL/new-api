package service

import (
	"testing"

	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/stretchr/testify/require"
)

// 补充预扣时资金来源已扣款、令牌预扣失败且资金回滚也失败，意味着钱包/订阅
// 已被扣走一笔不在 preConsumedQuota / tokenConsumed 里的额度。会话字段看不到
// 这笔钱，NeedsRefund 必须读账本；否则控制器 defer 的 Refund 直接早退，
// 这笔额度永久损失。
func TestBillingSessionFailedFundingRollbackStaysRefundable(t *testing.T) {
	truncate(t)

	sub := &model.UserSubscription{
		UserId:      151,
		PlanId:      1,
		AmountTotal: 1000,
		AmountUsed:  40,
		Status:      "active",
		ResetSeq:    1,
	}
	require.NoError(t, model.DB.Create(sub).Error)

	const attemptKey = "refundable-ledger-only"
	_, _, err := model.ApplyReserveSubscriptionToTarget(billingReserveScope, attemptKey, attemptKey, sub.Id, 10)
	require.NoError(t, err)

	session := &BillingSession{
		relayInfo: &relaycommon.RelayInfo{
			UserId:            151,
			RequestId:         attemptKey,
			BillingAttemptKey: attemptKey,
			SubscriptionId:    sub.Id,
		},
		funding: &SubscriptionFunding{
			requestId:      attemptKey,
			userId:         151,
			subscriptionId: sub.Id,
		},
	}
	require.True(t, session.NeedsRefund(), "账本净额不为 0 时必须仍需退款")

	// 对照组：没有任何预扣（会话字段与账本都为空）时不产生退款义务。
	cleanSub := &model.UserSubscription{
		UserId:      152,
		PlanId:      1,
		AmountTotal: 1000,
		Status:      "active",
		ResetSeq:    1,
	}
	require.NoError(t, model.DB.Create(cleanSub).Error)
	clean := &BillingSession{
		relayInfo: &relaycommon.RelayInfo{UserId: 152, RequestId: "clean", BillingAttemptKey: "clean"},
		funding: &SubscriptionFunding{
			requestId:      "clean",
			userId:         152,
			subscriptionId: cleanSub.Id,
		},
	}
	require.False(t, clean.NeedsRefund())
}
