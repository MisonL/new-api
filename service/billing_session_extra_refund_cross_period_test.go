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

// 补充预扣（extraReserved）的退款必须带 requestId。
// 场景：请求在周期 A 预扣，此后订阅发生周期重置（AmountUsed 归零），请求失败
// 时再按订阅 ID 直接回滚负 delta，会冲掉周期 B 已经产生的用量，平台少计费。
// 带 requestId 的版本用本请求预扣记录的创建时间判断周期归属，跨周期时只结束
// 差额、不动新周期用量。
func TestBillingSessionExtraReservedRefundSkipsAcrossReset(t *testing.T) {
	truncate(t)
	gin.SetMode(gin.TestMode)

	sub := &model.UserSubscription{
		UserId:        72,
		PlanId:        1,
		AmountTotal:   1000,
		AmountUsed:    80, // 周期 B 已经用掉的量
		Status:        "active",
		StartTime:     time.Now().Add(-48 * time.Hour).Unix(),
		LastResetTime: time.Now().Add(-1 * time.Hour).Unix(),
	}
	require.NoError(t, model.DB.Create(sub).Error)

	// 周期 A 的预扣记录。BeforeCreate 会用当前时间覆盖 CreatedAt，所以创建后
	// 再把它改到上次重置之前，才能构造「预扣发生在周期 A」的前提。
	record := &model.SubscriptionPreConsumeRecord{
		RequestId:          "extra-refund-cross-period",
		UserId:             72,
		UserSubscriptionId: sub.Id,
		PreConsumed:        50,
		Status:             "consumed",
	}
	require.NoError(t, model.DB.Create(record).Error)
	require.NoError(t, model.DB.Model(&model.SubscriptionPreConsumeRecord{}).
		Where("request_id = ?", record.RequestId).
		Update("created_at", time.Now().Add(-3*time.Hour).Unix()).Error)

	session := &BillingSession{
		relayInfo: &relaycommon.RelayInfo{
			UserId:         72,
			RequestId:      "extra-refund-cross-period",
			SubscriptionId: sub.Id,
		},
		funding: &SubscriptionFunding{
			requestId:      "extra-refund-cross-period",
			userId:         72,
			subscriptionId: sub.Id,
			preConsumed:    50,
		},
		extraReserved: 20,
	}

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	session.Refund(c)

	// Refund 是异步的：等到预扣记录被结清（跨周期路径也会把记录置为 refunded），
	// 再断言新周期用量未被冲掉。直接在第一轮循环看到 80 就返回，等于在协程
	// 跑起来之前就「通过」。
	deadline := time.Now().Add(3 * time.Second)
	for {
		var stored model.SubscriptionPreConsumeRecord
		require.NoError(t, model.DB.Where("request_id = ?", "extra-refund-cross-period").First(&stored).Error)
		if stored.Status == "refunded" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("refund did not settle the pre-consume record, status=%q", stored.Status)
		}
		time.Sleep(20 * time.Millisecond)
	}

	var got model.UserSubscription
	require.NoError(t, model.DB.Select("amount_used").First(&got, sub.Id).Error)
	require.Equal(t, int64(80), got.AmountUsed,
		"cross-period extra reserve refund must not touch the new period's usage")
}
