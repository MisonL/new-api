// 通道 B Claude 边车仿真测试：三条件识别、开关门控、SSE 事件序列、计费四腿
// （付费价 5000 额度/次）、失败退款、unmatched_tool_policy 分流。
package relay

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/types"

	miniredis "github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const sidecarModelName = "claude-sonnet-4-5"

// setupClaudeSidecarTest 建立边车测试环境：内存 sqlite（计费四腿需要的表）、
// search_setting 开关与 searxng 配置、付费价 web_search=10（单次 5000 额度）、
// gin 上下文与 fixture 化的 searxng 上游。
func setupClaudeSidecarTest(t *testing.T, endpoint string) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	model.KeyColumn()
	if service.GetHttpClient() == nil {
		service.InitHttpClient()
	}

	previousRedisEnabled := common.RedisEnabled
	common.RedisEnabled = false
	t.Cleanup(func() { common.RedisEnabled = previousRedisEnabled })
	previousLogConsume := common.LogConsumeEnabled
	common.LogConsumeEnabled = true
	t.Cleanup(func() { common.LogConsumeEnabled = previousLogConsume })
	previousBatchUpdate := common.BatchUpdateEnabled
	common.BatchUpdateEnabled = false
	t.Cleanup(func() { common.BatchUpdateEnabled = previousBatchUpdate })

	previousDB := model.DB
	previousLogDB := model.LOG_DB
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&model.User{},
		&model.Token{},
		&model.Log{},
		&model.Channel{},
		&model.TopUp{},
		&model.UserSubscription{},
		&model.SubscriptionPlan{},
		&model.SubscriptionPreConsumeRecord{},
		&model.QuotaRefundRecord{},
	))
	model.DB = db
	model.LOG_DB = db
	t.Cleanup(func() {
		model.DB = previousDB
		model.LOG_DB = previousLogDB
	})

	// search_setting 快照与还原；开启总开关与边车开关，searxng 指向 fixture。
	searchSnapshot, ok := config.SnapshotOf[operation_setting.SearchSetting](operation_setting.ConfigName)
	require.True(t, ok)
	searchFields, err := config.ConfigToMap(&searchSnapshot)
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.Update(operation_setting.ConfigName, searchFields))
	})
	require.NoError(t, config.GlobalConfig.Update(operation_setting.ConfigName, map[string]string{
		"enabled":                  "true",
		"enable_anthropic_sidecar": "true",
		"provider":                 "searxng",
		"provider_order":           "[]",
		"disabled_providers":       "[]",
		"providers":                fmt.Sprintf(`{"searxng":{"endpoint":%q,"searxng_mode":"local"}}`, endpoint),
	}))

	// 付费价：web_search=10（$10/1000 次），单次 = round(10/1000 * 500000 * 1) = 5000。
	priceSnapshot, ok := config.SnapshotOf[operation_setting.ToolPriceSetting]("tool_price_setting")
	require.True(t, ok)
	pricesJSON, err := common.Marshal(priceSnapshot.Prices)
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.Update("tool_price_setting", map[string]string{"prices": string(pricesJSON)}))
		operation_setting.RebuildToolPriceIndex()
	})
	require.NoError(t, config.GlobalConfig.Update("tool_price_setting", map[string]string{"prices": `{"web_search":10}`}))
	operation_setting.RebuildToolPriceIndex()

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	common.SetContextKey(c, constant.ContextKeyUserId, 6101)
	common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
	common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
	common.SetContextKey(c, constant.ContextKeyUserQuota, 100000)
	common.SetContextKey(c, constant.ContextKeyTokenId, 6101)
	common.SetContextKey(c, constant.ContextKeyTokenKey, "sk-sidecar-test")
	common.SetContextKey(c, constant.ContextKeyRequestStartTime, time.Now())
	c.Set("token_name", "sidecar-token")
	return c, recorder
}

func seedSidecarUserAndToken(t *testing.T, quota int) {
	t.Helper()
	require.NoError(t, model.DB.Create(&model.User{
		Id: 6101, Username: "sidecar-user", Quota: quota, Status: common.UserStatusEnabled, Group: "default",
	}).Error)
	require.NoError(t, model.DB.Create(&model.Token{
		Id: 6101, UserId: 6101, Key: "sk-sidecar-test", Name: "sidecar-token",
		Status: common.TokenStatusEnabled, RemainQuota: quota, UnlimitedQuota: false,
	}).Error)
}

func sidecarFixtureServer(t *testing.T, resultsJSON string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(resultsJSON))
	}))
	t.Cleanup(server.Close)
	return server
}

const sidecarSearxngResults = `{"results":[{"title":"结果一","url":"https://example.com/one","content":"第一条摘要"},{"title":"结果二","url":"https://example.com/two","content":"第二条摘要"}],"answers":[]}`

func sidecarClaudeRequest(stream bool, query string) *dto.ClaudeRequest {
	return &dto.ClaudeRequest{
		Model:  sidecarModelName,
		Stream: &stream,
		Tools: []any{map[string]any{
			"type":     "web_search_20250305",
			"name":     "web_search",
			"max_uses": 8,
		}},
		ToolChoice: map[string]any{"type": "tool", "name": "web_search"},
		Messages: []dto.ClaudeMessage{{
			Role:    "user",
			Content: "Perform a web search for the query: " + query,
		}},
	}
}

func sidecarRelayInfo(req *dto.ClaudeRequest, stream bool, apiType int) *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		UserId:          6101,
		TokenId:         6101,
		TokenKey:        "sk-sidecar-test",
		TokenUnlimited:  false,
		UsingGroup:      "default",
		UserGroup:       "default",
		OriginModelName: req.Model,
		IsStream:        stream,
		RequestId:       "req-sidecar-test",
		Request:         req,
		ChannelMeta:     &relaycommon.ChannelMeta{ChannelId: 7, ApiType: apiType},
	}
}

func TestMatchClaudeSearchSidecar(t *testing.T) {
	req := sidecarClaudeRequest(true, "hello world")
	match, query := matchClaudeSearchSidecar(req)
	require.Equal(t, claudeSidecarFullMatch, match)
	require.Equal(t, "hello world", query)

	// text 块 content 同样识别。
	blocks := sidecarClaudeRequest(true, "block query")
	blocks.Messages[0].Content = []any{map[string]any{"type": "text", "text": "Perform a web search for the query: block query"}}
	match, query = matchClaudeSearchSidecar(blocks)
	require.Equal(t, claudeSidecarFullMatch, match)
	require.Equal(t, "block query", query)

	t.Run("工具条件不满足", func(t *testing.T) {
		noTool := sidecarClaudeRequest(true, "q")
		noTool.Tools = nil
		match, _ := matchClaudeSearchSidecar(noTool)
		require.Equal(t, claudeSidecarNoMatch, match)

		normalTool := sidecarClaudeRequest(true, "q")
		normalTool.Tools = []any{map[string]any{"name": "Read", "input_schema": map[string]any{"type": "object"}}}
		match, _ = matchClaudeSearchSidecar(normalTool)
		require.Equal(t, claudeSidecarNoMatch, match)

		twoTools := sidecarClaudeRequest(true, "q")
		twoTools.Tools = []any{
			map[string]any{"type": "web_search_20250305", "name": "web_search"},
			map[string]any{"name": "Read", "input_schema": map[string]any{"type": "object"}},
		}
		match, _ = matchClaudeSearchSidecar(twoTools)
		require.Equal(t, claudeSidecarNoMatch, match)
	})

	t.Run("tool_choice 条件不满足", func(t *testing.T) {
		auto := sidecarClaudeRequest(true, "q")
		auto.ToolChoice = map[string]any{"type": "auto"}
		match, _ := matchClaudeSearchSidecar(auto)
		require.Equal(t, claudeSidecarNoMatch, match)

		other := sidecarClaudeRequest(true, "q")
		other.ToolChoice = map[string]any{"type": "tool", "name": "other"}
		match, _ = matchClaudeSearchSidecar(other)
		require.Equal(t, claudeSidecarNoMatch, match)
	})

	// dsh 的内置 web 搜索（dsh-web-search-deepseek）发的是同一条固定前缀 +
	// 单个 web_search 工具，但不带 tool_choice。缺省 tool_choice 且消息命中时
	// 视为边车形态；消息不匹配时仍按非边车放行（不改成 unmatched_tool_policy）。
	t.Run("缺省 tool_choice 且消息命中视为边车形态", func(t *testing.T) {
		missing := sidecarClaudeRequest(false, "dsh query")
		missing.ToolChoice = nil
		match, query := matchClaudeSearchSidecar(missing)
		require.Equal(t, claudeSidecarFullMatch, match)
		require.Equal(t, "dsh query", query)

		// 消息不匹配：缺省 tool_choice 的普通请求保持透传，不算 partial。
		missingReworded := sidecarClaudeRequest(false, "q")
		missingReworded.ToolChoice = nil
		missingReworded.Messages[0].Content = "please search the web for q"
		match, _ = matchClaudeSearchSidecar(missingReworded)
		require.Equal(t, claudeSidecarNoMatch, match)
	})

	// dsh CLI 的 tool-web 路径实际发出的形状（2026-12-21 本机抓包）：content
	// 为 text 块数组、thinking disabled、无 tool_choice。用原始 JSON 走一遍
	// dto 解码，钉住解码后仍被识别为边车全匹配。
	t.Run("dsh CLI 抓包形状（content 块 + thinking disabled + 缺省 tool_choice）", func(t *testing.T) {
		raw := `{"model":"deepseek-v4.1-flash","max_tokens":4096,"thinking":{"type":"disabled"},` +
			`"tools":[{"type":"web_search_20250305","name":"web_search","max_uses":5}],` +
			`"messages":[{"role":"user","content":[{"type":"text","text":"Perform a web search for the query: Hello World wikipedia"}]}]}`
		req := &dto.ClaudeRequest{}
		require.NoError(t, common.Unmarshal([]byte(raw), req))
		match, query := matchClaudeSearchSidecar(req)
		require.Equal(t, claudeSidecarFullMatch, match)
		require.Equal(t, "Hello World wikipedia", query)
	})

	t.Run("消息条件不满足为 partial", func(t *testing.T) {
		twoMessages := sidecarClaudeRequest(true, "q")
		twoMessages.Messages = append(twoMessages.Messages, dto.ClaudeMessage{Role: "assistant", Content: "ok"})
		match, _ := matchClaudeSearchSidecar(twoMessages)
		require.Equal(t, claudeSidecarPartialMatch, match)

		assistant := sidecarClaudeRequest(true, "q")
		assistant.Messages[0].Role = "assistant"
		match, _ = matchClaudeSearchSidecar(assistant)
		require.Equal(t, claudeSidecarPartialMatch, match)

		reworded := sidecarClaudeRequest(true, "q")
		reworded.Messages[0].Content = "please search the web for q"
		match, _ = matchClaudeSearchSidecar(reworded)
		require.Equal(t, claudeSidecarPartialMatch, match)

		emptyQuery := sidecarClaudeRequest(true, "   ")
		match, _ = matchClaudeSearchSidecar(emptyQuery)
		require.Equal(t, claudeSidecarPartialMatch, match)
	})
}

func TestClaudeSearchSidecarSwitchGates(t *testing.T) {
	server := sidecarFixtureServer(t, sidecarSearxngResults)
	c, recorder := setupClaudeSidecarTest(t, server.URL)
	seedSidecarUserAndToken(t, 100000)

	// 分开关关闭：不识别，走原 relay。
	require.NoError(t, config.GlobalConfig.Update(operation_setting.ConfigName, map[string]string{
		"enable_anthropic_sidecar": "false",
	}))
	req := sidecarClaudeRequest(true, "gated")
	info := sidecarRelayInfo(req, true, constant.APITypeOpenAI)
	handled, apiErr := TryHandleClaudeSearchSidecar(c, info)
	require.False(t, handled)
	require.Nil(t, apiErr)

	// 总开关关闭同样不识别（优先于分开关）。
	require.NoError(t, config.GlobalConfig.Update(operation_setting.ConfigName, map[string]string{
		"enabled":                  "false",
		"enable_anthropic_sidecar": "true",
	}))
	req2 := sidecarClaudeRequest(true, "gated-total")
	info2 := sidecarRelayInfo(req2, true, constant.APITypeOpenAI)
	handled, apiErr = TryHandleClaudeSearchSidecar(c, info2)
	require.False(t, handled)
	require.Nil(t, apiErr)
	require.Zero(t, recorder.Body.Len(), "开关关闭时不得写出任何响应")
	require.Nil(t, info2.Billing, "开关关闭时不得建计费会话")
}

func TestClaudeSearchSidecarStreamingSuccess(t *testing.T) {
	server := sidecarFixtureServer(t, sidecarSearxngResults)
	c, recorder := setupClaudeSidecarTest(t, server.URL)
	seedSidecarUserAndToken(t, 100000)

	req := sidecarClaudeRequest(true, "stream query")
	info := sidecarRelayInfo(req, true, constant.APITypeOpenAI)
	handled, apiErr := TryHandleClaudeSearchSidecar(c, info)
	require.True(t, handled)
	require.Nil(t, apiErr)

	require.Equal(t, http.StatusOK, recorder.Code)
	require.Contains(t, recorder.Header().Get("Content-Type"), "text/event-stream")

	// 逐事件断言：事件类型序列与关键字段。
	body := recorder.Body.String()
	events := parseClaudeSidecarEvents(t, body)
	require.Len(t, events, 8)
	wantNames := []string{
		"message_start",
		"content_block_start",
		"content_block_delta",
		"content_block_stop",
		"content_block_start",
		"content_block_stop",
		"message_delta",
		"message_stop",
	}
	for i, want := range wantNames {
		require.Equal(t, want, events[i].name, "事件 %d 名称", i)
	}

	var startPayload map[string]any
	require.NoError(t, common.Unmarshal([]byte(events[0].data), &startPayload))
	message := startPayload["message"].(map[string]any)
	require.Equal(t, sidecarModelName, message["model"])
	require.Equal(t, "assistant", message["role"])
	msgID, _ := message["id"].(string)
	require.True(t, strings.HasPrefix(msgID, "msg_"))

	var toolStart map[string]any
	require.NoError(t, common.Unmarshal([]byte(events[1].data), &toolStart))
	require.EqualValues(t, 0, toolStart["index"])
	toolBlock := toolStart["content_block"].(map[string]any)
	require.Equal(t, "server_tool_use", toolBlock["type"])
	require.Equal(t, "web_search", toolBlock["name"])
	toolUseID, _ := toolBlock["id"].(string)
	require.True(t, strings.HasPrefix(toolUseID, "srvtoolu_"))

	var delta map[string]any
	require.NoError(t, common.Unmarshal([]byte(events[2].data), &delta))
	partial := delta["delta"].(map[string]any)["partial_json"].(string)
	require.Contains(t, partial, `"query"`)
	require.Contains(t, partial, "stream query")

	var resultStart map[string]any
	require.NoError(t, common.Unmarshal([]byte(events[4].data), &resultStart))
	require.EqualValues(t, 1, resultStart["index"])
	resultBlock := resultStart["content_block"].(map[string]any)
	require.Equal(t, "web_search_tool_result", resultBlock["type"])
	require.Equal(t, toolUseID, resultBlock["tool_use_id"], "server_tool_use.id 与 tool_use_id 必须一致")
	resultContent := resultBlock["content"].([]any)
	require.Len(t, resultContent, 2)
	first := resultContent[0].(map[string]any)
	require.Equal(t, "web_search_result", first["type"])
	require.Equal(t, "https://example.com/one", first["url"])
	require.Equal(t, "第一条摘要", first["snippet"])

	var messageDelta map[string]any
	require.NoError(t, common.Unmarshal([]byte(events[6].data), &messageDelta))
	require.Equal(t, "end_turn", messageDelta["delta"].(map[string]any)["stop_reason"])
	require.NotContains(t, body, "encrypted_content")

	// 计费四腿：预扣=实收 5000；余额只减搜索费；渠道 leg 零增量。
	var user model.User
	require.NoError(t, model.DB.First(&user, 6101).Error)
	require.Equal(t, 95000, user.Quota)
	require.Equal(t, 5000, user.UsedQuota)
	require.Equal(t, 1, user.RequestCount)
	var token model.Token
	require.NoError(t, model.DB.First(&token, 6101).Error)
	require.Equal(t, 95000, token.RemainQuota)
	var channelQuota int64
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("used_quota <> 0").Count(&channelQuota).Error)
	require.Zero(t, channelQuota)

	var logs []model.Log
	require.NoError(t, model.DB.Where("user_id = ? AND type = ?", 6101, model.LogTypeConsume).Find(&logs).Error)
	require.Len(t, logs, 1)
	require.Equal(t, 5000, logs[0].Quota)
	require.Equal(t, 0, logs[0].ChannelId)
	require.Equal(t, sidecarModelName, logs[0].ModelName)
}

func TestClaudeSearchSidecarNonStreamingSuccess(t *testing.T) {
	server := sidecarFixtureServer(t, sidecarSearxngResults)
	c, recorder := setupClaudeSidecarTest(t, server.URL)
	seedSidecarUserAndToken(t, 100000)

	req := sidecarClaudeRequest(false, "non stream query")
	info := sidecarRelayInfo(req, false, constant.APITypeOpenAI)
	handled, apiErr := TryHandleClaudeSearchSidecar(c, info)
	require.True(t, handled)
	require.Nil(t, apiErr)
	require.Equal(t, http.StatusOK, recorder.Code)

	var payload map[string]any
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
	require.Equal(t, "message", payload["type"])
	require.Equal(t, "assistant", payload["role"])
	require.Equal(t, "end_turn", payload["stop_reason"])
	content := payload["content"].([]any)
	require.Len(t, content, 2)
	use := content[0].(map[string]any)
	require.Equal(t, "server_tool_use", use["type"])
	require.Equal(t, "non stream query", use["input"].(map[string]any)["query"])
	result := content[1].(map[string]any)
	require.Equal(t, use["id"], result["tool_use_id"])
	results := result["content"].([]any)
	require.Len(t, results, 2)

	var user model.User
	require.NoError(t, model.DB.First(&user, 6101).Error)
	require.Equal(t, 95000, user.Quota)
	require.Equal(t, 1, user.RequestCount)
}

func TestClaudeSearchSidecarFailureRefunds(t *testing.T) {
	c, recorder := setupClaudeSidecarTest(t, "http://127.0.0.1:1")
	seedSidecarUserAndToken(t, 100000)

	req := sidecarClaudeRequest(true, "failing query")
	info := sidecarRelayInfo(req, true, constant.APITypeOpenAI)
	handled, apiErr := TryHandleClaudeSearchSidecar(c, info)
	require.True(t, handled)
	require.NotNil(t, apiErr)
	require.Equal(t, http.StatusBadGateway, apiErr.StatusCode)
	require.Zero(t, recorder.Body.Len(), "边车失败不得自己写响应体（由控制器统一写出）")

	// 退款异步：等排空后余额恢复，且不写消费日志、不计数。
	require.True(t, service.WaitPendingRefunds(5*time.Second))
	var user model.User
	require.NoError(t, model.DB.First(&user, 6101).Error)
	require.Equal(t, 100000, user.Quota, "失败路径必须全额退款")
	require.Zero(t, user.RequestCount)
	require.Zero(t, user.UsedQuota)
	var logs int64
	require.NoError(t, model.DB.Model(&model.Log{}).Where("user_id = ? AND type = ?", 6101, model.LogTypeConsume).Count(&logs).Error)
	require.Zero(t, logs)
}

// claudeSidecarEvent 是解析后的单个 SSE 事件。
type claudeSidecarEvent struct {
	name string
	data string
}

// parseClaudeSidecarEvents 解析 "event: <name>\ndata: <json>\n\n" 序列。
func parseClaudeSidecarEvents(t *testing.T, body string) []claudeSidecarEvent {
	t.Helper()
	var events []claudeSidecarEvent
	for _, block := range strings.Split(strings.TrimSpace(body), "\n\n") {
		var event claudeSidecarEvent
		for _, line := range strings.Split(block, "\n") {
			switch {
			case strings.HasPrefix(line, "event: "):
				event.name = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				event.data = strings.TrimPrefix(line, "data: ")
			}
		}
		require.NotEmpty(t, event.name, "每个 SSE 块必须带 event 名")
		require.NotEmpty(t, event.data, "每个 SSE 块必须带 data")
		events = append(events, event)
	}
	return events
}

// useSidecarChannelHealthRedis 启用频道健康路由（GeneralSetting）并用
// miniredis 提供分布式状态，供半开探针测试使用。
func useSidecarChannelHealthRedis(t *testing.T) *miniredis.Miniredis {
	t.Helper()
	settings := operation_setting.GetGeneralSetting()
	previousEnabled := settings.ChannelHealthEnabled
	settings.ChannelHealthEnabled = true
	t.Cleanup(func() { settings.ChannelHealthEnabled = previousEnabled })

	server, err := miniredis.Run()
	require.NoError(t, err)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	previousRedisEnabled := common.RedisEnabled
	previousRDB := common.RDB
	common.RedisEnabled = true
	common.RDB = client
	t.Cleanup(func() {
		_ = client.Close()
		server.Close()
		common.RedisEnabled = previousRedisEnabled
		common.RDB = previousRDB
	})
	return server
}

// 半开探针命中边车后必须被释放且不得被记为成功：否则一次本地应答会把
// 冷却中的渠道误标为健康。release 只释放租约，cooldown 历史保留，
// 重新评估不会变成 healthy；若边车遗漏 release，finalize 的
// MarkChannelHealthProbeSuccess 会把状态清成 healthy，本测试即变红。
func TestClaudeSearchSidecarReleasesHalfOpenProbeWithoutSuccess(t *testing.T) {
	server := sidecarFixtureServer(t, sidecarSearxngResults)
	c, recorder := setupClaudeSidecarTest(t, server.URL)
	seedSidecarUserAndToken(t, 100000)
	mini := useSidecarChannelHealthRedis(t)

	req := sidecarClaudeRequest(true, "probe query")
	info := sidecarRelayInfo(req, true, constant.APITypeOpenAI)
	failure := types.NewOpenAIError(
		errors.New("upstream gateway timeout"),
		types.ErrorCodeBadResponseStatusCode,
		http.StatusGatewayTimeout,
	)
	for i := 0; i < 5; i++ {
		service.ObserveChannelHealthFailure(c, info, failure)
	}

	first := service.EvaluateChannelHealthSelection(c, "default", sidecarModelName, 7)
	require.Equal(t, service.ChannelHealthSelectionCooldown, first.Action)
	mini.FastForward(service.DefaultChannelHealthCooldown)
	probe := service.EvaluateChannelHealthSelection(c, "default", sidecarModelName, 7)
	require.Equal(t, service.ChannelHealthSelectionHalfOpenProbe, probe.Action)
	info.ChannelHealthRoute = &probe.Route

	handled, apiErr := TryHandleClaudeSearchSidecar(c, info)
	require.True(t, handled)
	require.Nil(t, apiErr)
	require.Equal(t, http.StatusOK, recorder.Code)

	// 模拟控制器 finalize 在成功返回后调用的 MarkChannelHealthProbeSuccess。
	service.MarkChannelHealthProbeSuccess(c, info)

	next := service.EvaluateChannelHealthSelection(c, "default", sidecarModelName, 7)
	require.NotEqual(t, service.ChannelHealthSelectionHealthy, next.Action,
		"半开探针不得被边车成功路径记为健康")
}

// sidecarFailingWriter 在写入第 failAfter 个 SSE 帧后开始报错，模拟响应写出
// 失败（客户端断开/网络错误）。
type sidecarFailingWriter struct {
	gin.ResponseWriter
	failAfter int
	writes    int
}

func (w *sidecarFailingWriter) Write(data []byte) (int, error) {
	w.writes++
	if w.writes > w.failAfter {
		return 0, errors.New("write failed by test")
	}
	return w.ResponseWriter.Write(data)
}

func (w *sidecarFailingWriter) WriteString(s string) (int, error) {
	return w.Write([]byte(s))
}

// 流式响应写出失败按 Provider 执行阶段失败处理：退款并返回错误（由控制器
// 统一写出错误帧），不得进入结算。
func TestClaudeSearchSidecarStreamWriteFailureRefunds(t *testing.T) {
	server := sidecarFixtureServer(t, sidecarSearxngResults)
	c, recorder := setupClaudeSidecarTest(t, server.URL)
	seedSidecarUserAndToken(t, 100000)

	failing := &sidecarFailingWriter{ResponseWriter: c.Writer, failAfter: 1}
	c.Writer = failing

	req := sidecarClaudeRequest(true, "write failure query")
	info := sidecarRelayInfo(req, true, constant.APITypeOpenAI)
	handled, apiErr := TryHandleClaudeSearchSidecar(c, info)
	require.True(t, handled)
	require.NotNil(t, apiErr, "写响应失败必须返回错误")
	require.Equal(t, http.StatusBadGateway, apiErr.StatusCode)
	require.Contains(t, recorder.Body.String(), "event: message_start", "失败前已写出的帧保留")

	require.True(t, service.WaitPendingRefunds(5*time.Second))
	var user model.User
	require.NoError(t, model.DB.First(&user, 6101).Error)
	require.Equal(t, 100000, user.Quota, "写出失败必须退款")
	require.Zero(t, user.RequestCount, "写出失败不得进入结算")
	var logs int64
	require.NoError(t, model.DB.Model(&model.Log{}).Where("user_id = ? AND type = ?", 6101, model.LogTypeConsume).Count(&logs).Error)
	require.Zero(t, logs)
}

// 客户端中断（context 取消）视为 Provider 阶段失败：退款、不结算。
func TestClaudeSearchSidecarClientCancelRefunds(t *testing.T) {
	server := sidecarFixtureServer(t, sidecarSearxngResults)
	c, _ := setupClaudeSidecarTest(t, server.URL)
	seedSidecarUserAndToken(t, 100000)

	canceled, cancel := context.WithCancel(c.Request.Context())
	cancel()
	c.Request = c.Request.WithContext(canceled)

	req := sidecarClaudeRequest(true, "canceled query")
	info := sidecarRelayInfo(req, true, constant.APITypeOpenAI)
	handled, apiErr := TryHandleClaudeSearchSidecar(c, info)
	require.True(t, handled)
	require.NotNil(t, apiErr, "客户端中断必须返回错误")
	require.Contains(t, apiErr.Error(), "canceled")

	require.True(t, service.WaitPendingRefunds(5*time.Second))
	var user model.User
	require.NoError(t, model.DB.First(&user, 6101).Error)
	require.Equal(t, 100000, user.Quota, "中断必须退款")
	require.Zero(t, user.RequestCount)
}
