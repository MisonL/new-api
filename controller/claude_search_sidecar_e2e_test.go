// 通道 B 边车经 controller.Relay 的端到端测试：钩子位置（addUsedChannel 与
// 模型预扣之前）、use_channel 不含渠道、渠道 used_quota 零增量、上游零请求、
// 成功写 SSE 并落消费日志、失败由控制器统一写 502 错误信封。
package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const sidecarE2EModel = "claude-sonnet-4-5"

func setupSidecarE2E(t *testing.T, searxngEndpoint string) (*gin.Context, *httptest.ResponseRecorder, *int32) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db := setupChannelControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Log{}, &model.Token{}))
	require.NotEmpty(t, model.KeyColumn())

	var upstreamCalls int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&upstreamCalls, 1)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	t.Cleanup(upstream.Close)

	// 免费价（web_search=0）：成功写额度 0 的统计与消费日志，不建资金会话。
	previousPrices, ok := commonConfigSnapshotToolPrices(t)
	require.True(t, ok)
	require.NoError(t, updateToolPrices(`{"web_search":0}`))
	t.Cleanup(func() { require.NoError(t, updateToolPrices(previousPrices)) })

	searchSnapshot, ok := config.SnapshotOf[operation_setting.SearchSetting](operation_setting.ConfigName)
	require.True(t, ok)
	searchFields, err := config.ConfigToMap(&searchSnapshot)
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.Update(operation_setting.ConfigName, searchFields))
	})
	applySearchHandlerSetting(t, map[string]string{
		"enabled":                  "true",
		"enable_anthropic_sidecar": "true",
		"provider":                 "searxng",
		"provider_order":           "[]",
		"disabled_providers":       "[]",
		"providers":                fmt.Sprintf(`{"searxng":{"endpoint":%q,"searxng_mode":"local"}}`, searxngEndpoint),
	})

	priority := int64(10)
	weight := uint(1)
	autoBan := 0
	channel := &model.Channel{
		Id: 431, Name: "sidecar-upstream", Key: "test-key-431",
		Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled,
		Group: "default", Models: sidecarE2EModel, BaseURL: &upstream.URL,
		Priority: &priority, Weight: &weight, AutoBan: &autoBan,
	}
	require.NoError(t, db.Create(channel).Error)
	require.NoError(t, db.Create(&model.Ability{
		Group: "default", Model: sidecarE2EModel, ChannelId: channel.Id, Enabled: true,
		Priority: channel.Priority, Weight: *channel.Weight,
	}).Error)
	require.NoError(t, db.Create(&model.User{
		Id: 1, Username: "sidecar-e2e-user", Password: "test-password",
		Quota: 1_000_000, Group: "default", Status: common.UserStatusEnabled,
	}).Error)
	require.NoError(t, db.Create(&model.Token{
		Id: 1, UserId: 1, Key: "sk-sidecar-e2e", Name: "sidecar-e2e-token",
		Status: common.TokenStatusEnabled, UnlimitedQuota: true,
	}).Error)

	previousRetryTimes := common.RetryTimes
	previousErrorLogEnabled := constant.ErrorLogEnabled
	previousCountToken := constant.CountToken
	common.RetryTimes = 0
	constant.ErrorLogEnabled = false
	constant.CountToken = false
	if service.GetHttpClient() == nil {
		service.InitHttpClient()
	}
	t.Cleanup(func() {
		common.RetryTimes = previousRetryTimes
		constant.ErrorLogEnabled = previousErrorLogEnabled
		constant.CountToken = previousCountToken
	})

	body := `{"model":"` + sidecarE2EModel + `","stream":true,"max_tokens":1024,` +
		`"tools":[{"type":"web_search_20250305","name":"web_search","max_uses":8}],` +
		`"tool_choice":{"type":"tool","name":"web_search"},` +
		`"messages":[{"role":"user","content":"Perform a web search for the query: e2e query"}]}`
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(body))
	ctx.Request.Header.Set("Content-Type", "application/json")
	common.SetContextKey(ctx, constant.ContextKeyUserId, 1)
	common.SetContextKey(ctx, constant.ContextKeyUserGroup, "default")
	common.SetContextKey(ctx, constant.ContextKeyUsingGroup, "default")
	common.SetContextKey(ctx, constant.ContextKeyTokenGroup, "default")
	common.SetContextKey(ctx, constant.ContextKeyTokenId, 1)
	common.SetContextKey(ctx, constant.ContextKeyTokenKey, "sk-sidecar-e2e")
	common.SetContextKey(ctx, constant.ContextKeyRequestStartTime, time.Now())
	common.SetContextKey(ctx, constant.ContextKeyUserSetting, dto.UserSetting{
		AcceptUnsetRatioModel: true,
		BillingPreference:     "wallet_only",
	})
	ctx.Set("token_name", "sidecar-e2e-token")
	require.Nil(t, middleware.SetupContextForSelectedChannel(ctx, channel, sidecarE2EModel))
	return ctx, recorder, &upstreamCalls
}

func TestClaudeSearchSidecarEndToEndSuccess(t *testing.T) {
	searxng := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[{"title":"端到端结果","url":"https://example.com/e2e","content":"摘要"}],"answers":[]}`))
	}))
	t.Cleanup(searxng.Close)

	ctx, recorder, upstreamCalls := setupSidecarE2E(t, searxng.URL)
	Relay(ctx, types.RelayFormatClaude)

	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Contains(t, recorder.Header().Get("Content-Type"), "text/event-stream")
	body := recorder.Body.String()
	require.Contains(t, body, "event: message_start")
	require.Contains(t, body, "event: message_stop")
	require.Contains(t, body, "https://example.com/e2e")

	require.Zero(t, atomic.LoadInt32(upstreamCalls), "边车不得发上游")
	require.Empty(t, ctx.GetStringSlice("use_channel"), "use_channel 不得含所选渠道")

	var channel model.Channel
	require.NoError(t, model.DB.First(&channel, 431).Error)
	require.Zero(t, channel.UsedQuota, "渠道 used_quota 不得增加")

	var logs []model.Log
	require.NoError(t, model.DB.Where("user_id = ? AND type = ?", 1, model.LogTypeConsume).Find(&logs).Error)
	require.Len(t, logs, 1, "成功必须写一行消费日志")
	require.Equal(t, 0, logs[0].ChannelId)

	var user model.User
	require.NoError(t, model.DB.First(&user, 1).Error)
	require.Equal(t, 1, user.RequestCount, "request_count 必须 +1")
}

func TestClaudeSearchSidecarEndToEndFailureWritesControllerError(t *testing.T) {
	ctx, recorder, upstreamCalls := setupSidecarE2E(t, "http://127.0.0.1:1")
	Relay(ctx, types.RelayFormatClaude)

	require.Equal(t, http.StatusBadGateway, recorder.Code, recorder.Body.String())
	require.Contains(t, recorder.Header().Get("Content-Type"), "application/json")
	var payload map[string]any
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
	require.Equal(t, "error", payload["type"], "失败必须由控制器写 Claude 错误信封")
	require.NotEmpty(t, payload["error"])

	require.Zero(t, atomic.LoadInt32(upstreamCalls), "边车失败不得发上游")
	require.Empty(t, ctx.GetStringSlice("use_channel"), "失败也不得进入 use_channel")

	var logs int64
	require.NoError(t, model.DB.Model(&model.Log{}).Where("user_id = ? AND type = ?", 1, model.LogTypeConsume).Count(&logs).Error)
	require.Zero(t, logs, "失败不写消费日志")
}
