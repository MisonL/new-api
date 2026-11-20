package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const zhipuNilUsageModel = "zhipu-nil-usage-probe"

// gin 的 c.Stream 会对底层 ResponseWriter 做 http.CloseNotifier 断言，
// httptest.ResponseRecorder 不实现该接口，直接用会在 Stream 处 panic。
type zhipuNilUsageRecorder struct {
	*httptest.ResponseRecorder
	closeChan chan bool
}

func (r *zhipuNilUsageRecorder) CloseNotify() <-chan bool { return r.closeChan }

// 智谱流式以 meta 事件（携带 usage）收尾；上游干净截断、没有 meta 时
// zhipuStreamHandler 返回 nil usage 且无错误。TextHelper 在音频计费判定里
// 直接对 usage.(*dto.Usage) 解引用，typed nil 会 panic，整条请求 500。
//
// 回归点：成功响应也可能没有 usage，计费必须走 PostTextConsumeQuota 的
// nil 分支（按估算 token 计费），不能解引用崩溃。
func TestTextHelperHandlesNilUsageFromTruncatedZhipuStream(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := setupChannelControllerTestDB(t)
	require.NotEmpty(t, model.KeyColumn())
	require.NoError(t, db.AutoMigrate(&model.Token{}, &model.Log{}))

	var upstreamCalls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		upstreamCalls.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		// 只发数据帧就结束：没有 meta 事件，usage 停在 nil。
		_, _ = w.Write([]byte("data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hi\"}}]}\n\n"))
	}))
	defer upstream.Close()

	priority := int64(10)
	weight := uint(1)
	autoBan := 0
	channel := &model.Channel{
		Id:       4401,
		Name:     "zhipu-nil-usage",
		Key:      "test-key-4401",
		Type:     constant.ChannelTypeZhipu,
		Status:   common.ChannelStatusEnabled,
		Group:    "default",
		Models:   zhipuNilUsageModel,
		BaseURL:  &upstream.URL,
		Priority: &priority,
		Weight:   &weight,
		AutoBan:  &autoBan,
	}
	require.NoError(t, db.Create(channel).Error)
	require.NoError(t, db.Create(&model.Ability{
		Group:     "default",
		Model:     zhipuNilUsageModel,
		ChannelId: channel.Id,
		Enabled:   true,
		Priority:  channel.Priority,
		Weight:    *channel.Weight,
	}).Error)
	initialQuota := 1_000_000
	require.NoError(t, db.Create(&model.User{
		Id:       4401,
		Username: "zhipu-nil-usage-user",
		Password: "test-password",
		Quota:    initialQuota,
		Group:    "default",
		Status:   common.UserStatusEnabled,
	}).Error)
	require.NoError(t, db.Create(&model.Token{
		Id:          4401,
		UserId:      4401,
		Key:         "zhipu-nil-usage-token",
		Name:        "zhipu-nil-usage-token",
		Status:      common.TokenStatusEnabled,
		ExpiredTime: -1,
		RemainQuota: initialQuota,
		Group:       "default",
	}).Error)

	previousRetryTimes := common.RetryTimes
	previousErrorLogEnabled := constant.ErrorLogEnabled
	previousCountToken := constant.CountToken
	previousFetchSetting := *system_setting.GetFetchSetting()
	common.RetryTimes = 0
	constant.ErrorLogEnabled = false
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

	recorder := &zhipuNilUsageRecorder{
		ResponseRecorder: httptest.NewRecorder(),
		closeChan:        make(chan bool),
	}
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(
		http.MethodPost,
		"/v1/chat/completions",
		strings.NewReader(`{"model":"`+zhipuNilUsageModel+`","messages":[{"role":"user","content":"ping"}],"stream":true}`),
	)
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set("relay_mode", relayconstant.RelayModeChatCompletions)
	common.SetContextKey(ctx, constant.ContextKeyUserId, 4401)
	common.SetContextKey(ctx, constant.ContextKeyUserGroup, "default")
	common.SetContextKey(ctx, constant.ContextKeyUsingGroup, "default")
	common.SetContextKey(ctx, constant.ContextKeyTokenGroup, "default")
	common.SetContextKey(ctx, constant.ContextKeyTokenId, 4401)
	common.SetContextKey(ctx, constant.ContextKeyTokenKey, "zhipu-nil-usage-token")
	common.SetContextKey(ctx, constant.ContextKeyUserSetting, dto.UserSetting{
		AcceptUnsetRatioModel: true,
		BillingPreference:     "wallet_only",
	})
	require.Nil(t, middleware.SetupContextForSelectedChannel(ctx, channel, zhipuNilUsageModel))

	Relay(ctx, types.RelayFormatOpenAI)

	require.Equal(t, int32(1), upstreamCalls.Load())
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Contains(t, recorder.Body.String(), "hi")

	// null usage 不等于免费请求：必须按估算 token 计费。
	var chargedLogs []model.Log
	require.NoError(t, db.Where("type = ? AND quota > 0", model.LogTypeConsume).Find(&chargedLogs).Error)
	require.Len(t, chargedLogs, 1)
	var remainingQuota int
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", 4401).Select("quota").Scan(&remainingQuota).Error)
	require.Equal(t, initialQuota-chargedLogs[0].Quota, remainingQuota)
}