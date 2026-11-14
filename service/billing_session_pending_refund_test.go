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

// Reserve 的订阅资金扣款（PostConsumeUserSubscriptionDelta）不挂在请求预扣
// 记录上：令牌预扣失败且这笔扣款也回滚失败时，额度已经进了 AmountUsed，
// 但 Refund 只按 requestId 退预扣记录，这笔 delta 就永久损失。
// pendingFundingRollback 记录的就是它，Refund 必须显式退还。
func TestBillingSessionRefundReleasesFailedSubscriptionRollback(t *testing.T) {
	truncate(t)
	gin.SetMode(gin.TestMode)

	sub := &model.UserSubscription{
		UserId:      71,
		PlanId:      1,
		AmountTotal: 1000,
		AmountUsed:  100,
		Status:      "active",
	}
	require.NoError(t, model.DB.Create(sub).Error)

	session := &BillingSession{
		relayInfo: &relaycommon.RelayInfo{
			UserId:         71,
			RequestId:      "refund-pending-rollback",
			SubscriptionId: sub.Id,
		},
		funding: &SubscriptionFunding{
			requestId:      "refund-pending-rollback",
			userId:         71,
			subscriptionId: sub.Id,
			preConsumed:    0,
		},
		pendingFundingRollback: 30,
	}

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	session.Refund(c)

	deadline := time.Now().Add(3 * time.Second)
	for {
		var got model.UserSubscription
		require.NoError(t, model.DB.Select("amount_used").First(&got, sub.Id).Error)
		if got.AmountUsed == 70 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("failed funding rollback was not refunded: amount_used=%d, want 70", got.AmountUsed)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
