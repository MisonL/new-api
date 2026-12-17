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

const settledUsageRetryModel = "settled-usage-retry-probe"

// 上游在响应体/流里回报了 usage 之后才失败时，relay 层会先按该 usage 结算，
// 控制器随后仍可能换渠道重放。重放不会再预扣（Billing 已存在），而重放
// 成功那次调用 Settle 时结算会话已是 settled，直接早退：成功那次一分不扣，
// 消费日志却照记额度，钱包与日志对不上。
//
// 计费一旦按 usage 结算，该请求就不能再换渠道重放。这里用 Dify 渠道复现：
// 第一次上游只在流里发一个 error 事件（不写任何帧，Writer 未落笔，否则
// shouldRetry 已被 Written 拦住），第二次上游是一条完整成功的流。
func TestRelayDoesNotRetryChannelAfterUsageWasSettled(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := setupChannelControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Token{}))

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
			Id:       4201,
			Name:     "settled-usage-first",
			Key:      "test-key-4201",
			Type:     constant.ChannelTypeDify,
			Status:   common.ChannelStatusEnabled,
			Group:    "default",
			Models:   settledUsageRetryModel,
			BaseURL:  &firstUpstream.URL,
			Priority: &priority,
			Weight:   &weight,
			AutoBan:  &autoBan,
		},
		{
			Id:       4202,
			Name:     "settled-usage-second",
			Key:      "test-key-4202",
			Type:     constant.ChannelTypeDify,
			Status:   common.ChannelStatusEnabled,
			Group:    "default",
			Models:   settledUsageRetryModel,
			BaseURL:  &secondUpstream.URL,
			Priority: &priority,
			Weight:   &weight,
			AutoBan:  &autoBan,
		},
	}
	for _, channel := range channels {
		require.NoError(t, db.Create(channel).Error)
		require.NoError(t, db.Create(&model.Ability{
			Group:     "default",
			Model:     settledUsageRetryModel,
			ChannelId: channel.Id,
			Enabled:   true,
			Priority:  channel.Priority,
			Weight:    *channel.Weight,
		}).Error)
	}
	initialQuota := 1_000_000
	require.NoError(t, db.Create(&model.User{
		Id:       4201,
		Username: "settled-usage-retry-user",
		Password: "test-password",
		Quota:    initialQuota,
		Group:    "default",
		Status:   common.UserStatusEnabled,
	}).Error)
	require.NoError(t, db.Create(&model.Token{
		Id:          4201,
		UserId:      4201,
		Key:         "settled-usage-retry-token",
		Name:        "settled-usage-retry-token",
		Status:      common.TokenStatusEnabled,
		ExpiredTime: -1,
		RemainQuota: initialQuota,
		Group:       "default",
	}).Error)

	previousRetryTimes := common.RetryTimes
	previousErrorLogEnabled := constant.ErrorLogEnabled
	previousCountToken := constant.CountToken
	previousFetchSetting := *system_setting.GetFetchSetting()
	common.RetryTimes = 1
	constant.ErrorLogEnabled = false
	// 只有真正算出提示 token，第一次尝试的 usage 才非零，结算才会发生。
	constant.CountToken = true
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
		strings.NewReader(`{"model":"`+settledUsageRetryModel+`","messages":[{"role":"user","content":"ping"}],"stream":true}`),
	)
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set("relay_mode", relayconstant.RelayModeChatCompletions)
	common.SetContextKey(ctx, constant.ContextKeyUserId, 4201)
	common.SetContextKey(ctx, constant.ContextKeyUserGroup, "default")
	common.SetContextKey(ctx, constant.ContextKeyUsingGroup, "default")
	common.SetContextKey(ctx, constant.ContextKeyTokenGroup, "default")
	common.SetContextKey(ctx, constant.ContextKeyTokenId, 4201)
	common.SetContextKey(ctx, constant.ContextKeyTokenKey, "settled-usage-retry-token")
	common.SetContextKey(ctx, constant.ContextKeyUserSetting, dto.UserSetting{
		AcceptUnsetRatioModel: true,
		BillingPreference:     "wallet_only",
	})
	require.Nil(t, middleware.SetupContextForSelectedChannel(ctx, channels[0], settledUsageRetryModel))

	Relay(ctx, types.RelayFormatOpenAI)

	require.Equal(t, int32(1), firstCalls.Load())
	require.Zero(t, secondCalls.Load(),
		"usage 已结算后不允许再换渠道重放，重放那次无法再计费")
	require.Len(t, ctx.GetStringSlice("use_channel"), 1)
	require.GreaterOrEqual(t, recorder.Code, http.StatusBadGateway)
}
