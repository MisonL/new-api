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

func newPendingRollbackSession(userId int, requestId string, subscriptionId int, pending int) (*BillingSession, *gin.Context) {
	gin.SetMode(gin.TestMode)
	session := &BillingSession{
		relayInfo: &relaycommon.RelayInfo{
			UserId:         userId,
			RequestId:      requestId,
			SubscriptionId: subscriptionId,
		},
		funding: &SubscriptionFunding{
			requestId:      requestId,
			userId:         userId,
			subscriptionId: subscriptionId,
		},
		pendingFundingRollback: pending,
	}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	return session, c
}

// 补充预扣失败时已落到订阅上的扣款不在预扣记录里，退款必须带 requestId：
// 请求在周期 A失败、周期重置后在周期 B退款时，按订阅 ID直接回滚负 delta
// 会冲掉周期 B的真实用量，平台少计费。
func TestPendingFundingRollbackRefundSkipsAcrossReset(t *testing.T) {
	truncate(t)

	sub := &model.UserSubscription{
		UserId:        73,
		PlanId:        1,
		AmountTotal:   1000,
		AmountUsed:    80, //周期 B已经用掉的量
		Status:        "active",
		StartTime:     time.Now().Add(-48 * time.Hour).Unix(),
		LastResetTime: time.Now().Add(-1 * time.Hour).Unix(),
	}
	require.NoError(t, model.DB.Create(sub).Error)

	record := &model.SubscriptionPreConsumeRecord{
		RequestId:          "pending-rollback-cross-period",
		UserId:             73,
		UserSubscriptionId: sub.Id,
		PreConsumed:        50,
		Status:             "consumed",
	}
	require.NoError(t, model.DB.Create(record).Error)
	require.NoError(t, model.DB.Model(&model.SubscriptionPreConsumeRecord{}).
		Where("request_id = ?", record.RequestId).
		Update("created_at", time.Now().Add(-3*time.Hour).Unix()).Error)

	session, c := newPendingRollbackSession(73, record.RequestId, sub.Id, 20)
	session.Refund(c)

	// Refund是异步的；跨周期路径不会改动订阅行，没有可直接等待的状态，
	//用一段明显长于协程调度的观察窗口确认新周期用量始终未被冲减。
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		var got model.UserSubscription
		require.NoError(t, model.DB.Select("amount_used").First(&got, sub.Id).Error)
		require.Equal(t, int64(80), got.AmountUsed,
			"跨周期的待回滚扣款不得冲减新周期用量")
		time.Sleep(20 * time.Millisecond)
	}
}

// 同一周期内的待回滚扣款仍要退还：带 requestId的版本不能把正常退款一起跳过。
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
	}
	require.NoError(t, model.DB.Create(sub).Error)

	record := &model.SubscriptionPreConsumeRecord{
		RequestId:          "pending-rollback-same-period",
		UserId:             74,
		UserSubscriptionId: sub.Id,
		PreConsumed:        50,
		Status:             "consumed",
	}
	require.NoError(t, model.DB.Create(record).Error)

	session, c := newPendingRollbackSession(74, record.RequestId, sub.Id, 20)
	session.Refund(c)

	require.Eventually(t, func() bool {
		var got model.UserSubscription
		if err := model.DB.Select("amount_used").First(&got, sub.Id).Error; err != nil {
			return false
		}
		return got.AmountUsed == 60
	}, 3*time.Second, 20*time.Millisecond, "同周期的待回滚扣款必须退回到订阅用量")
}
