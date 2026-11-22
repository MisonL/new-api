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

func int64Pointer(v int64) *int64 { return &v }

// seedReserveSession 建一个订阅计费会话：初始预扣不走 PreConsume（预扣记录
// 由用例自行构造），只验证 Reserve 的补充预扣。
func seedReserveSession(t *testing.T, userId int, subId int, requestId, attemptKey string) *BillingSession {
	t.Helper()
	return &BillingSession{
		relayInfo: &relaycommon.RelayInfo{
			UserId:            userId,
			RequestId:         requestId,
			BillingAttemptKey: attemptKey,
			SubscriptionId:    subId,
		},
		funding: &SubscriptionFunding{
			requestId:      attemptKey,
			userId:         userId,
			subscriptionId: subId,
		},
	}
}

// Reserve 的订阅与令牌扣款先落库、后更新会话字段。事务提交成功但调用方
// 收到错误（lost-ack）时会话状态落后于已提交账本，下一轮 Reserve 若按旧
// 基线再算差额，同一笔预留会被扣两次。账本追平后重试只补真实差额。
func TestReserveDoesNotDoubleChargeAfterLostAck(t *testing.T) {
	truncate(t)
	gin.SetMode(gin.TestMode)
	const userId = 81

	token := &model.Token{UserId: userId, Key: "reserve-lost-ack-key", Name: "reserve-lost-ack", RemainQuota: 100000, UnlimitedQuota: false, Status: 1}
	require.NoError(t, model.DB.Create(token).Error)
	sub := &model.UserSubscription{UserId: userId, PlanId: 1, AmountTotal: 10000, AmountUsed: 100, Status: "active", ResetSeq: 1}
	require.NoError(t, model.DB.Create(sub).Error)

	session := seedReserveSession(t, userId, sub.Id, "req-lost-ack", "req-lost-ack-attempt")
	session.relayInfo.TokenId = token.Id
	session.relayInfo.TokenKey = token.Key

	require.NoError(t, session.Reserve(30), "第一轮预留应成功")

	var afterFirst model.UserSubscription
	require.NoError(t, model.DB.First(&afterFirst, sub.Id).Error)
	require.Equal(t, int64(130), afterFirst.AmountUsed)

	// 模拟 lost-ack：扣款已提交，但会话状态未推进。
	session.preConsumedQuota = 0
	session.tokenConsumed = 0
	session.extraReserved = 0

	require.NoError(t, session.Reserve(30), "重试同一目标额度必须成功")
	require.Equal(t, 30, session.GetPreConsumedQuota(), "重试后会话应追平到已提交的预留")

	var afterRetry model.UserSubscription
	require.NoError(t, model.DB.First(&afterRetry, sub.Id).Error)
	require.Equal(t, int64(130), afterRetry.AmountUsed, "已提交的预留不得重复扣减")

	var tokenAfter model.Token
	require.NoError(t, model.DB.Select("remain_quota").First(&tokenAfter, token.Id).Error)
	require.Equal(t, 100000-30, tokenAfter.RemainQuota, "令牌额度同样不得重复预扣")
}

// 追平后继续扩大目标额度只补差额：账本净额是基线，不是当前会话字段。
func TestReserveAfterLostAckChargesOnlyTheDelta(t *testing.T) {
	truncate(t)
	gin.SetMode(gin.TestMode)
	const userId = 82

	token := &model.Token{UserId: userId, Key: "reserve-delta-key", Name: "reserve-delta", RemainQuota: 100000, Status: 1}
	require.NoError(t, model.DB.Create(token).Error)
	sub := &model.UserSubscription{UserId: userId, PlanId: 1, AmountTotal: 10000, AmountUsed: 100, Status: "active", ResetSeq: 1}
	require.NoError(t, model.DB.Create(sub).Error)

	session := seedReserveSession(t, userId, sub.Id, "req-lost-ack-delta", "req-lost-ack-delta-attempt")
	session.relayInfo.TokenId = token.Id
	session.relayInfo.TokenKey = token.Key

	require.NoError(t, session.Reserve(30))
	session.preConsumedQuota = 0
	session.tokenConsumed = 0
	session.extraReserved = 0

	require.NoError(t, session.Reserve(80), "下一轮目标额度更大时补差额")
	require.Equal(t, 80, session.GetPreConsumedQuota())

	var after model.UserSubscription
	require.NoError(t, model.DB.First(&after, sub.Id).Error)
	require.Equal(t, int64(180), after.AmountUsed, "总扣减必须等于目标额度 80，而不是 80+30")

	var tokenAfter model.Token
	require.NoError(t, model.DB.Select("remain_quota").First(&tokenAfter, token.Id).Error)
	require.Equal(t, 100000-80, tokenAfter.RemainQuota)
}

// 两个账本必须配对：订阅账本已提交而令牌账本缺失（崩溃窗口）时，追平要
// 把令牌缺额补上，否则 Settle 以追平后的预扣为基线会让令牌永久少扣。
func TestReserveAlignFillsMissingTokenLeg(t *testing.T) {
	truncate(t)
	gin.SetMode(gin.TestMode)
	const userId = 83

	token := &model.Token{UserId: userId, Key: "reserve-fill-key", Name: "reserve-fill", RemainQuota: 100000, Status: 1}
	require.NoError(t, model.DB.Create(token).Error)
	sub := &model.UserSubscription{UserId: userId, PlanId: 1, AmountTotal: 10000, AmountUsed: 100, Status: "active", ResetSeq: 1}
	require.NoError(t, model.DB.Create(sub).Error)

	// 只写订阅账本：等价于「订阅扣款与账本已提交、随后进程崩溃，令牌腿没跑」。
	_, err := model.ApplySubscriptionDeltaOnce("billing-reserve", "req-fill-attempt", "reserve:40", "req-fill-attempt", sub.Id, 40, false)
	require.NoError(t, err)

	session := seedReserveSession(t, userId, sub.Id, "req-fill", "req-fill-attempt")
	session.relayInfo.TokenId = token.Id
	session.relayInfo.TokenKey = token.Key

	require.NoError(t, session.Reserve(40))
	require.Equal(t, 40, session.GetPreConsumedQuota())

	var after model.UserSubscription
	require.NoError(t, model.DB.First(&after, sub.Id).Error)
	require.Equal(t, int64(140), after.AmountUsed, "订阅侧补差为 0（账本已含 40）")

	var tokenAfter model.Token
	require.NoError(t, model.DB.Select("remain_quota").First(&tokenAfter, token.Id).Error)
	require.Equal(t, 100000-40, tokenAfter.RemainQuota, "缺失的令牌腿必须补齐")
}

// Refund 退还补充预扣时，跨周期守卫必须用预扣记录真正的键（BillingAttemptKey），
// 而不是原始 RequestId：bootstrap 恢复后两者不同，用错键查不到预扣记录，
// 守卫失效，跨周期退款会冲掉新周期用量。
func TestBillingSessionRefundUsesAttemptKeyForCrossPeriodGuard(t *testing.T) {
	truncate(t)
	gin.SetMode(gin.TestMode)
	const userId = 84
	const resetAt = int64(1700000000)

	sub := &model.UserSubscription{
		UserId: userId, PlanId: 1, AmountTotal: 10000, AmountUsed: 100,
		Status: "active", StartTime: resetAt - 86400,
		LastResetTime: resetAt, ResetSeq: 2,
	}
	require.NoError(t, model.DB.Create(sub).Error)

	const attemptKey = "req-guard-attempt"
	record := &model.SubscriptionPreConsumeRecord{
		RequestId: attemptKey, UserId: userId, UserSubscriptionId: sub.Id,
		PreConsumed: 20, Status: "consumed", ResetSeq: int64Pointer(1),
	}
	require.NoError(t, model.DB.Create(record).Error)
	require.NoError(t, model.DB.Model(&model.SubscriptionPreConsumeRecord{}).
		Where("id = ?", record.Id).Update("created_at", resetAt-60).Error)

	session := seedReserveSession(t, userId, sub.Id, "req-guard", attemptKey)
	session.funding.(*SubscriptionFunding).preConsumed = 20
	session.extraReserved = 50

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	session.Refund(c)

	// 同步点：预扣记录的退款把状态推进到 refunded；此前 funding.Refund 已返回。
	deadline := time.Now().Add(3 * time.Second)
	for {
		var current model.SubscriptionPreConsumeRecord
		require.NoError(t, model.DB.First(&current, record.Id).Error)
		if current.Status == "refunded" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("预扣退款未执行，状态仍为 %s", current.Status)
		}
		time.Sleep(20 * time.Millisecond)
	}

	// 给补充预扣退款一点落库时间（同一 goroutine 内顺序执行）。
	time.Sleep(100 * time.Millisecond)

	var after model.UserSubscription
	require.NoError(t, model.DB.First(&after, sub.Id).Error)
	require.Equal(t, int64(100), after.AmountUsed,
		"跨周期时补充预扣退款必须被守卫跳过，不得冲掉新周期用量")
}
