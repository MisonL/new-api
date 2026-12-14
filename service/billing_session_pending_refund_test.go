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

// Reserve 的订阅资金扣款不挂在请求预扣记录上：令牌预扣失败且这笔扣款也
// 回滚失败时，额度已经进了 AmountUsed，但 Refund 只按 requestId 退预扣
// 记录，这笔 delta 就永久损失。预留账本状态行记录的就是它，Refund 必须
// 按账本净额退还——会话字段看不到这笔额度。
func TestBillingSessionRefundReleasesFailedSubscriptionRollback(t *testing.T) {
	truncate(t)
	gin.SetMode(gin.TestMode)
	const userId = 71

	sub := &model.UserSubscription{
		UserId:      userId,
		PlanId:      1,
		AmountTotal: 1000,
		AmountUsed:  70,
		Status:      "active",
		ResetSeq:    1,
	}
	require.NoError(t, model.DB.Create(sub).Error)

	const attemptKey = "refund-pending-rollback"
	// 模拟「补充预扣已提交（AmountUsed 70->100），令牌腿失败后回滚也失败」：
	// 账本净额为 30，会话字段（preConsumedQuota/tokenConsumed）仍是旧值。
	_, _, err := model.ApplyReserveSubscriptionToTarget(billingReserveScope, attemptKey, attemptKey, sub.Id, 30)
	require.NoError(t, err)

	session := &BillingSession{
		relayInfo: &relaycommon.RelayInfo{
			UserId:            userId,
			RequestId:         attemptKey,
			BillingAttemptKey: attemptKey,
			SubscriptionId:    sub.Id,
		},
		funding: &SubscriptionFunding{
			requestId:      attemptKey,
			userId:         userId,
			subscriptionId: sub.Id,
			preConsumed:    0,
		},
	}

	require.True(t, session.NeedsRefund(), "账本净额不为 0 时必须仍需退款")

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	session.Refund(c)

	require.Eventually(t, func() bool {
		var got model.UserSubscription
		if err := model.DB.Select("amount_used").First(&got, sub.Id).Error; err != nil {
			return false
		}
		return got.AmountUsed == 70
	}, 3*time.Second, 20*time.Millisecond, "failed funding rollback was not refunded")
}
