package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const claudePartialUsageSettleModel = "claude-partial-usage-settle-probe"

// 上游在流里回报 usage 之后转换失败：Claude handler 必须按已观测 usage 结算，
// 不能把整笔预扣退还。否则上游已消耗、客户端已收到部分内容的这次尝试全额免费。
//
// 回归点：claude/audio/embedding/rerank/image/responses/gemini-embedding 这些
// handler 的错误分支曾不调用 settleUsageAfterResponseError（OpenAI 文本路径
// 与 Gemini chat 路径有）；Gemini 适配器的错误返回注释明确写「外层 relay 会
// 结算这部分用量」，该承诺在 Claude 格式入口上未兑现。
func TestClaudeFormatStreamErrorSettlesObservedUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := setupChannelControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Token{}, &model.Log{}))
	require.NotEmpty(t, model.KeyColumn())

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		// 第一帧带可见内容与 usageMetadata（已观测 140 tokens）。
		_, _ = w.Write([]byte("data: {\"candidates\":[{\"index\":0,\"content\":{\"parts\":[{\"text\":\"partial\"}]}}],\"usageMetadata\":{\"promptTokenCount\":120,\"candidatesTokenCount\":20,\"totalTokenCount\":140}}\n\n"))
		// 第二帧的 inlineData 不是图片 MIME，转换必然失败，流以错误收尾。
		_, _ = w.Write([]byte("data: {\"candidates\":[{\"index\":0,\"content\":{\"parts\":[{\"inlineData\":{\"mimeType\":\"application/octet-stream\",\"data\":\"eA==\"}}]}}]}\n\n"))
	}))
	defer upstream.Close()

	priority := int64(10)
	weight := uint(1)
	autoBan := 0
	channel := &model.Channel{
		Id:       4401,
		Name:     "claude-partial-usage",
		Key:      "test-key-4401",
		Type:     constant.ChannelTypeGemini,
		Status:   common.ChannelStatusEnabled,
		Group:    "default",
		Models:   claudePartialUsageSettleModel,
		BaseURL:  &upstream.URL,
		Priority: &priority,
		Weight:   &weight,
		AutoBan:  &autoBan,
	}
	require.NoError(t, db.Create(channel).Error)
	require.NoError(t, db.Create(&model.Ability{
		Group:     "default",
		Model:     claudePartialUsageSettleModel,
		ChannelId: channel.Id,
		Enabled:   true,
		Priority:  channel.Priority,
		Weight:    *channel.Weight,
	}).Error)

	initialQuota := 1_000_000
	require.NoError(t, db.Create(&model.User{
		Id:       4401,
		Username: "claude-partial-usage-user",
		Password: "test-password",
		Quota:    initialQuota,
		Group:    "default",
		Status:   common.UserStatusEnabled,
	}).Error)
	require.NoError(t, db.Create(&model.Token{
		Id:          4401,
		UserId:      4401,
		Key:         "claude-partial-usage-token",
		Name:        "claude-partial-usage-token",
		Status:      common.TokenStatusEnabled,
		ExpiredTime: -1,
		RemainQuota: initialQuota,
		Group:       "default",
	}).Error)

	previousErrorLogEnabled := constant.ErrorLogEnabled
	previousFetchSetting := *system_setting.GetFetchSetting()
	constant.ErrorLogEnabled = false
	system_setting.GetFetchSetting().EnableSSRFProtection = false
	service.InitHttpClient()
	t.Cleanup(func() {
		constant.ErrorLogEnabled = previousErrorLogEnabled
		*system_setting.GetFetchSetting() = previousFetchSetting
		service.InitHttpClient()
	})

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(
		http.MethodPost,
		"/v1/messages",
		strings.NewReader(`{"model":"`+claudePartialUsageSettleModel+`","max_tokens":64,"stream":true,"messages":[{"role":"user","content":"ping"}]}`),
	)
	ctx.Request.Header.Set("Content-Type", "application/json")
	common.SetContextKey(ctx, constant.ContextKeyUserId, 4401)
	common.SetContextKey(ctx, constant.ContextKeyUserGroup, "default")
	common.SetContextKey(ctx, constant.ContextKeyUsingGroup, "default")
	common.SetContextKey(ctx, constant.ContextKeyTokenGroup, "default")
	common.SetContextKey(ctx, constant.ContextKeyTokenId, 4401)
	common.SetContextKey(ctx, constant.ContextKeyTokenKey, "claude-partial-usage-token")
	common.SetContextKey(ctx, constant.ContextKeyUserSetting, dto.UserSetting{
		AcceptUnsetRatioModel: true,
		BillingPreference:     "wallet_only",
	})
	require.Nil(t, middleware.SetupContextForSelectedChannel(ctx, channel, claudePartialUsageSettleModel))

	Relay(ctx, types.RelayFormatClaude)

	var chargedLogs []model.Log
	require.NoError(t, db.Where("type = ? AND quota > 0", model.LogTypeConsume).Find(&chargedLogs).Error)
	require.Len(t, chargedLogs, 1, "错误前已回报 usage 的尝试必须结算并留下正额度消费日志")
	var remainingQuota int
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", 4401).Select("quota").Scan(&remainingQuota).Error)
	require.Equal(t, initialQuota-chargedLogs[0].Quota, remainingQuota,
		"预扣必须按已观测 usage 结算而不是整笔退还")
}
