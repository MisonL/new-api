package service

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func newPendingRollbackSession(userId int, requestId string, subscriptionId int) (*BillingSession, *gin.Context) {
	gin.SetMode(gin.TestMode)
	session := &BillingSession{
		relayInfo: &relaycommon.RelayInfo{
			UserId:            userId,
			RequestId:         requestId,
			BillingAttemptKey: requestId,
			SubscriptionId:    subscriptionId,
		},
		funding: &SubscriptionFunding{
			requestId:      requestId,
			userId:         userId,
			subscriptionId: subscriptionId,
		},
	}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	return session, c
}

// 补充预扣失败时已落到订阅上的扣款不在预扣记录里，退款必须带 requestId：
// 请求在周期 A 失败、周期重置后在周期 B 退款时，按订阅 ID 直接回滚负 delta
// 会冲掉周期 B 的真实用量，平台少计费。
func TestPendingFundingRollbackRefundSkipsAcrossReset(t *testing.T) {
	truncate(t)

	sub := &model.UserSubscription{
		UserId:        73,
		PlanId:        1,
		AmountTotal:   1000,
		AmountUsed:    80, // 周期 B 已经用掉的量
		Status:        "active",
		StartTime:     time.Now().Add(-48 * time.Hour).Unix(),
		LastResetTime: time.Now().Add(-1 * time.Hour).Unix(),
		ResetSeq:      2,
	}
	require.NoError(t, model.DB.Create(sub).Error)

	record := &model.SubscriptionPreConsumeRecord{
		RequestId:          "pending-rollback-cross-period",
		UserId:             73,
		UserSubscriptionId: sub.Id,
		PreConsumed:        50,
		Status:             "consumed",
		ResetSeq:           int64Pointer(1), // 周期 A 的预扣
	}
	require.NoError(t, model.DB.Create(record).Error)
	require.NoError(t, model.DB.Model(&model.SubscriptionPreConsumeRecord{}).
		Where("request_id = ?", record.RequestId).
		Update("created_at", time.Now().Add(-3*time.Hour).Unix()).Error)

	// 账本净额 20 表示周期 A 的补充预扣已经落账、回滚 lost-ack。
	_, _, err := model.ApplyReserveSubscriptionToTarget(billingReserveScope, record.RequestId, record.RequestId, sub.Id, 20)
	require.NoError(t, err)
	require.NoError(t, model.DB.Model(&model.UserSubscription{}).Where("id = ?", sub.Id).
		Update("amount_used", 100).Error) // 周期 B 用量（80）加上账本 20

	session, c := newPendingRollbackSession(73, record.RequestId, sub.Id)
	session.Refund(c)

	// Refund 是异步的；跨周期路径不冲减新周期用量，用明显长于协程调度的
	// 观察窗口确认 AmountUsed 始终保持周期 B 的 100。
	deadline := time.Now().Add(800 * time.Millisecond)
	for time.Now().Before(deadline) {
		var got model.UserSubscription
		require.NoError(t, model.DB.Select("amount_used").First(&got, sub.Id).Error)
		require.Equal(t, int64(100), got.AmountUsed,
			"跨周期的账本退款必须被守卫跳过，不得冲掉新周期用量")
		time.Sleep(20 * time.Millisecond)
	}
}

// 同一周期内的账本退款仍要生效：带 requestId 的版本不能把正常退款一起跳过。
func TestPendingFundingRollbackRefundAppliesWithinPeriod(t *testing.T) {
	truncate(t)

	sub := &model.UserSubscription{
		UserId:        74,
		PlanId:        1,
		AmountTotal:   1000,
		AmountUsed:    80,
		Status:        "active",
		StartTime:     time.Now().Add(-2 * time.Hour).Unix(),
		LastResetTime: time.Now().Add(-2 * time.Hour).Unix(),
		ResetSeq:      1,
	}
	require.NoError(t, model.DB.Create(sub).Error)

	record := &model.SubscriptionPreConsumeRecord{
		RequestId:          "pending-rollback-same-period",
		UserId:             74,
		UserSubscriptionId: sub.Id,
		PreConsumed:        50,
		Status:             "consumed",
		ResetSeq:           int64Pointer(1),
	}
	require.NoError(t, model.DB.Create(record).Error)

	// 账本净额 20 表示同周期内已落账的补充预扣；退款后 AmountUsed 应回到 60。
	_, _, err := model.ApplyReserveSubscriptionToTarget(billingReserveScope, record.RequestId, record.RequestId, sub.Id, 20)
	require.NoError(t, err)
	require.NoError(t, model.DB.Model(&model.UserSubscription{}).Where("id = ?", sub.Id).
		Update("amount_used", 80).Error)

	session, c := newPendingRollbackSession(74, record.RequestId, sub.Id)
	session.Refund(c)

	require.Eventually(t, func() bool {
		var got model.UserSubscription
		if err := model.DB.Select("amount_used").First(&got, sub.Id).Error; err != nil {
			return false
		}
		return got.AmountUsed == 60
	}, 3*time.Second, 20*time.Millisecond, "同周期的账面补充预扣必须退回到订阅用量")
}
