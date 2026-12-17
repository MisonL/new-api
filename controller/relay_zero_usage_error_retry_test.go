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

const zeroUsageErrorRetryModel = "zero-usage-error-retry-probe"

// 上游在流里只发一个 error 事件、没有回报任何 usage（CountToken 关闭时
// 本地也不估算 token）就失败时，错误路径的结算金额是 0：预扣费被整笔退还，
// 失败的渠道没有产生任何费用。这种失败是渠道级的，必须保留换渠道 failover。
//
// 回归点：settleUsageAfterResponseError 曾对「结算金额为 0」也打上
// ContextKeyUsageSettledBeforeRelayError，controller 据此禁止重试，客户端
// 拿到 502，而第二个渠道完全可用。
func TestRelayRetriesChannelWhenErroredUsageSettlesZero(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := setupChannelControllerTestDB(t)
	require.NotEmpty(t, model.KeyColumn())
	require.NoError(t, db.AutoMigrate(&model.Token{}, &model.Log{}))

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
			Id:       4301,
			Name:     "zero-usage-first",
			Key:      "test-key-4301",
			Type:     constant.ChannelTypeDify,
			Status:   common.ChannelStatusEnabled,
			Group:    "default",
			Models:   zeroUsageErrorRetryModel,
			BaseURL:  &firstUpstream.URL,
			Priority: &priority,
			Weight:   &weight,
			AutoBan:  &autoBan,
		},
		{
			Id:       4302,
			Name:     "zero-usage-second",
			Key:      "test-key-4302",
			Type:     constant.ChannelTypeDify,
			Status:   common.ChannelStatusEnabled,
			Group:    "default",
			Models:   zeroUsageErrorRetryModel,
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
			Model:     zeroUsageErrorRetryModel,
			ChannelId: channel.Id,
			Enabled:   true,
			Priority:  channel.Priority,
			Weight:    *channel.Weight,
		}).Error)
	}
	initialQuota := 1_000_000
	require.NoError(t, db.Create(&model.User{
		Id:       4301,
		Username: "zero-usage-error-retry-user",
		Password: "test-password",
		Quota:    initialQuota,
		Group:    "default",
		Status:   common.UserStatusEnabled,
	}).Error)
	require.NoError(t, db.Create(&model.Token{
		Id:          4301,
		UserId:      4301,
		Key:         "zero-usage-error-retry-token",
		Name:        "zero-usage-error-retry-token",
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
	// CountToken 关闭：第一次尝试的 usage 停在零值，结算金额为 0。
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
		strings.NewReader(`{"model":"`+zeroUsageErrorRetryModel+`","messages":[{"role":"user","content":"ping"}],"stream":true}`),
	)
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set("relay_mode", relayconstant.RelayModeChatCompletions)
	common.SetContextKey(ctx, constant.ContextKeyUserId, 4301)
	common.SetContextKey(ctx, constant.ContextKeyUserGroup, "default")
	common.SetContextKey(ctx, constant.ContextKeyUsingGroup, "default")
	common.SetContextKey(ctx, constant.ContextKeyTokenGroup, "default")
	common.SetContextKey(ctx, constant.ContextKeyTokenId, 4301)
	common.SetContextKey(ctx, constant.ContextKeyTokenKey, "zero-usage-error-retry-token")
	common.SetContextKey(ctx, constant.ContextKeyUserSetting, dto.UserSetting{
		AcceptUnsetRatioModel: true,
		BillingPreference:     "wallet_only",
	})
	require.Nil(t, middleware.SetupContextForSelectedChannel(ctx, channels[0], zeroUsageErrorRetryModel))

	Relay(ctx, types.RelayFormatOpenAI)

	require.Equal(t, int32(1), firstCalls.Load())
	require.Equal(t, int32(1), secondCalls.Load(),
		"结算金额为 0 的失败没有产生费用，必须重试下一个渠道")
	require.Len(t, ctx.GetStringSlice("use_channel"), 2)
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Contains(t, recorder.Body.String(), "ok")

	// 重放成功那次必须真正计费：钱包扣减等于该渠道消费日志的额度。
	var chargedLogs []model.Log
	require.NoError(t, db.Where("type = ? AND quota > 0", model.LogTypeConsume).Find(&chargedLogs).Error)
	require.Len(t, chargedLogs, 1, "重放成功那次必须有且仅有一条正额度消费日志")
	require.Equal(t, 4302, chargedLogs[0].ChannelId)
	var remainingQuota int
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", 4301).Select("quota").Scan(&remainingQuota).Error)
	require.Equal(t, initialQuota-chargedLogs[0].Quota, remainingQuota,
		"钱包扣减必须与成功那次消费日志的额度一致")
}
