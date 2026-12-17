package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const zeroUsageSubscriptionRetryModel = "zero-usage-subscription-retry-probe"

// 钱包路径的零用量错误重试会用同一个 BillingAttemptKey重新预扣，因此不会
// 少收。订阅路径不同：PreConsumeUserSubscription按 requestId幂等，命中仍
// 为 consumed的旧记录时不再预扣。失败尝试已把预扣额度整笔退回，成功那次
// 的 Settle只应用 actual-pre，整单少收一个预扣额。重试必须轮换幂等键。
func TestRelayRetriesSubscriptionChannelAfterZeroUsageSettle(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := setupChannelControllerTestDB(t)
	require.NotEmpty(t, model.KeyColumn())
	require.NoError(t, db.AutoMigrate(
		&model.Token{},
		&model.Log{},
		&model.UserSubscription{},
		&model.SubscriptionPlan{},
		&model.SubscriptionPreConsumeRecord{},
	))

	var firstCalls atomic.Int32
	var secondCalls atomic.Int32
	firstUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		firstCalls.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("data: {\"event\":\"error\"}\n\n"))
	}))
	defer firstUpstream.Close()
	secondUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		secondCalls.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("data: {\"event\":\"message\",\"answer\":\"ok\"}\n\n"))
		_, _ = w.Write([]byte("data: {\"event\":\"message_end\",\"metadata\":{\"usage\":{\"prompt_tokens\":120,\"completion_tokens\":20,\"total_tokens\":140}}}\n\n"))
	}))
	defer secondUpstream.Close()

	priority := int64(10)
	weight := uint(1)
	autoBan := 0
	channels := []*model.Channel{
		{
			Id: 4401, Name: "zero-sub-first", Key: "test-key-4401",
			Type: constant.ChannelTypeDify, Status: common.ChannelStatusEnabled,
			Group: "default", Models: zeroUsageSubscriptionRetryModel,
			BaseURL: &firstUpstream.URL, Priority: &priority, Weight: &weight, AutoBan: &autoBan,
		},
		{
			Id: 4402, Name: "zero-sub-second", Key: "test-key-4402",
			Type: constant.ChannelTypeDify, Status: common.ChannelStatusEnabled,
			Group: "default", Models: zeroUsageSubscriptionRetryModel,
			BaseURL: &secondUpstream.URL, Priority: &priority, Weight: &weight, AutoBan: &autoBan,
		},
	}
	for _, channel := range channels {
		require.NoError(t, db.Create(channel).Error)
		require.NoError(t, db.Create(&model.Ability{
			Group: "default", Model: zeroUsageSubscriptionRetryModel,
			ChannelId: channel.Id, Enabled: true, Priority: channel.Priority, Weight: *channel.Weight,
		}).Error)
	}
	require.NoError(t, db.Create(&model.User{
		Id: 4401, Username: "zero-sub-user", Password: "test-password",
		Quota: 1000000, Group: "default", Status: common.UserStatusEnabled,
	}).Error)
	require.NoError(t, db.Create(&model.Token{
		Id: 4401, UserId: 4401, Key: "zero-sub-token", Name: "zero-sub-token",
		Status: common.TokenStatusEnabled, ExpiredTime: -1, RemainQuota: 1000000, Group: "default",
	}).Error)

	now := common.GetTimestamp()
	plan := &model.SubscriptionPlan{
		Id: 9801, Title: "zero-sub-retry-plan", Enabled: true,
		TotalAmount: 1000000, DurationUnit: "month", DurationValue: 1, QuotaResetPeriod: "never",
	}
	require.NoError(t, db.Create(plan).Error)
	sub := &model.UserSubscription{
		UserId: 4401, PlanId: 9801, AmountTotal: 1000000, AmountUsed: 0,
		StartTime: now - 60, EndTime: now + 3600, Status: "active",
	}
	require.NoError(t, db.Create(sub).Error)

	previousRetryTimes := common.RetryTimes
	previousErrorLogEnabled := constant.ErrorLogEnabled
	previousCountToken := constant.CountToken
	previousFetchSetting := *system_setting.GetFetchSetting()
	common.RetryTimes = 1
	constant.ErrorLogEnabled = false
	constant.CountToken = false
	system_setting.GetFetchSetting().EnableSSRFProtection = false
	service.InitHttpClient()
	t.Cleanup(func() {
		common.RetryTimes = previousRetryTimes
		constant.ErrorLogEnabled = previousErrorLogEnabled
		constant.CountToken = previousCountToken
		*system_setting.GetFetchSetting() = previousFetchSetting
		service.InitHttpClient()
	})

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(
		http.MethodPost,
		"/v1/chat/completions",
		strings.NewReader(`{"model":"`+zeroUsageSubscriptionRetryModel+`","messages":[{"role":"user","content":"ping"}],"stream":true}`),
	)
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set("relay_mode", relayconstant.RelayModeChatCompletions)
	common.SetContextKey(ctx, constant.ContextKeyUserId, 4401)
	common.SetContextKey(ctx, constant.ContextKeyUserGroup, "default")
	common.SetContextKey(ctx, constant.ContextKeyUsingGroup, "default")
	common.SetContextKey(ctx, constant.ContextKeyTokenGroup, "default")
	common.SetContextKey(ctx, constant.ContextKeyTokenId, 4401)
	common.SetContextKey(ctx, constant.ContextKeyTokenKey, "zero-sub-token")
	common.SetContextKey(ctx, constant.ContextKeyUserSetting, dto.UserSetting{
		AcceptUnsetRatioModel: true,
		BillingPreference:     "subscription_only",
	})
	require.Nil(t, middleware.SetupContextForSelectedChannel(ctx, channels[0], zeroUsageSubscriptionRetryModel))

	Relay(ctx, types.RelayFormatOpenAI)

	require.Equal(t, int32(1), firstCalls.Load())
	require.Equal(t, int32(1), secondCalls.Load(), "零用量失败必须保留换渠道重试")
	require.Equal(t, http.StatusOK, recorder.Code)

	var chargedLogs []model.Log
	require.NoError(t, db.Where("type = ? AND quota >0", model.LogTypeConsume).Find(&chargedLogs).Error)
	require.Len(t, chargedLogs, 1)

	var stored model.UserSubscription
	require.NoError(t, db.Select("amount_used").First(&stored, sub.Id).Error)
	require.EqualValues(t, chargedLogs[0].Quota, stored.AmountUsed,
		"订阅用量必须等于成功那次的消费日志额度，不能少收一个预扣额")
}
