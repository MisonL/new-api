package controller

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const toolRepairProbeModel = "tool-repair-probe"

const toolRepairUpstreamChatResponse = `{"id":"chatcmpl-probe","object":"chat.completion","created":1710000000,` +
	`"model":"` + toolRepairProbeModel + `","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],` +
	`"usage":{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12}}`

const toolRepairUpstreamStream = "data: {\"id\":\"chatcmpl-probe\",\"object\":\"chat.completion.chunk\",\"created\":1710000000,\"model\":\"" + toolRepairProbeModel + "\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"ok\"},\"finish_reason\":null}]}\n\n" +
	"data: {\"id\":\"chatcmpl-probe\",\"object\":\"chat.completion.chunk\",\"created\":1710000000,\"model\":\"" + toolRepairProbeModel + "\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":2,\"total_tokens\":12}}\n\n" +
	"data: [DONE]\n\n"

// toolRepairStreamRecorder 提供 CloseNotify，避免 gin 的 c.Stream 断言失败。
type toolRepairStreamRecorder struct {
	*httptest.ResponseRecorder
	closeChan chan bool
}

func (r *toolRepairStreamRecorder) CloseNotify() <-chan bool { return r.closeChan }

type toolRepairUpstream struct {
	server *httptest.Server
	mutex  sync.Mutex
	bodies []string
	paths  []string
	calls  atomic.Int32
	stream bool
	// failFirst 让第一次请求返回 500，用于验证换渠道重试。
	failFirst bool
	// streamNoUsage 的流不带 usage 帧，结算改用网关估算。
	streamNoUsage bool
}

const toolRepairUpstreamStreamNoUsage = "data: {\"id\":\"chatcmpl-probe\",\"object\":\"chat.completion.chunk\",\"created\":1710000000,\"model\":\"" + toolRepairProbeModel + "\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"ok\"},\"finish_reason\":null}]}\n\n" +
	"data: {\"id\":\"chatcmpl-probe\",\"object\":\"chat.completion.chunk\",\"created\":1710000000,\"model\":\"" + toolRepairProbeModel + "\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n" +
	"data: [DONE]\n\n"

func newToolRepairUpstream(t *testing.T) *toolRepairUpstream {
	t.Helper()
	upstream := &toolRepairUpstream{}
	upstream.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		upstream.mutex.Lock()
		upstream.bodies = append(upstream.bodies, string(body))
		upstream.paths = append(upstream.paths, r.URL.Path)
		upstream.mutex.Unlock()
		upstream.calls.Add(1)
		if upstream.failFirst && upstream.calls.Load() == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":{"message":"transient"}}`))
			return
		}
		if upstream.stream {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			if upstream.streamNoUsage {
				_, _ = w.Write([]byte(toolRepairUpstreamStreamNoUsage))
			} else {
				_, _ = w.Write([]byte(toolRepairUpstreamStream))
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(toolRepairUpstreamChatResponse))
	}))
	t.Cleanup(upstream.server.Close)
	return upstream
}

func (u *toolRepairUpstream) lastBody(t *testing.T) string {
	t.Helper()
	u.mutex.Lock()
	defer u.mutex.Unlock()
	require.NotEmpty(t, u.bodies, "上游没有收到请求")
	return u.bodies[len(u.bodies)-1]
}

type toolRepairHarness struct {
	db       *gorm.DB
	upstream *toolRepairUpstream
}

// newToolRepairHarness 准备一个 OpenAI 类型渠道、一个用户与令牌，并把重试、
// 日志、计费相关全局开关复位成可观测状态。
func newToolRepairHarness(t *testing.T) *toolRepairHarness {
	t.Helper()
	db := setupChannelControllerTestDB(t)
	require.NotEmpty(t, model.KeyColumn())
	require.NoError(t, db.AutoMigrate(&model.Token{}, &model.Log{}))

	require.NoError(t, db.Create(&model.User{
		Id:       4601,
		Username: "tool-repair-user",
		Password: "test-password",
		Quota:    1_000_000,
		Group:    "default",
		Status:   common.UserStatusEnabled,
	}).Error)
	require.NoError(t, db.Create(&model.Token{
		Id:          4601,
		UserId:      4601,
		Key:         "tool-repair-token",
		Name:        "tool-repair-token",
		Status:      common.TokenStatusEnabled,
		ExpiredTime: -1,
		RemainQuota: 1_000_000,
		Group:       "default",
	}).Error)

	harness := &toolRepairHarness{db: db, upstream: newToolRepairUpstream(t)}

	previousRetryTimes := common.RetryTimes
	previousErrorLogEnabled := constant.ErrorLogEnabled
	previousCountToken := constant.CountToken
	previousLogConsumeEnabled := common.LogConsumeEnabled
	previousFetchSetting := *system_setting.GetFetchSetting()
	previousPolicy := model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy
	previousPassThrough := model_setting.GetGlobalSettings().PassThroughRequestEnabled
	common.RetryTimes = 0
	constant.ErrorLogEnabled = false
	constant.CountToken = true
	common.LogConsumeEnabled = true
	system_setting.GetFetchSetting().EnableSSRFProtection = false
	model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy = model_setting.ChatCompletionsToResponsesPolicy{}
	model_setting.GetGlobalSettings().PassThroughRequestEnabled = false
	service.InitHttpClient()
	t.Cleanup(func() {
		common.RetryTimes = previousRetryTimes
		constant.ErrorLogEnabled = previousErrorLogEnabled
		constant.CountToken = previousCountToken
		common.LogConsumeEnabled = previousLogConsumeEnabled
		*system_setting.GetFetchSetting() = previousFetchSetting
		model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy = previousPolicy
		model_setting.GetGlobalSettings().PassThroughRequestEnabled = previousPassThrough
		service.InitHttpClient()
	})
	return harness
}

func (h *toolRepairHarness) createChannel(t *testing.T, id int, settings dto.ChannelSettings) *model.Channel {
	t.Helper()
	return h.createChannelWithPriority(t, id, settings, 10)
}

func (h *toolRepairHarness) createChannelWithPriority(t *testing.T, id int, settings dto.ChannelSettings, channelPriority int64) *model.Channel {
	t.Helper()
	priority := channelPriority
	weight := uint(1)
	autoBan := 0
	channel := &model.Channel{
		Id:       id,
		Name:     "tool-repair-probe",
		Key:      "test-key-probe",
		Type:     constant.ChannelTypeOpenAI,
		Status:   common.ChannelStatusEnabled,
		Group:    "default",
		Models:   toolRepairProbeModel,
		BaseURL:  &h.upstream.server.URL,
		Priority: &priority,
		Weight:   &weight,
		AutoBan:  &autoBan,
	}
	channel.SetSetting(settings)
	require.NoError(t, h.db.Create(channel).Error)
	require.NoError(t, h.db.Create(&model.Ability{
		Group:     "default",
		Model:     toolRepairProbeModel,
		ChannelId: channel.Id,
		Enabled:   true,
		Priority:  channel.Priority,
		Weight:    *channel.Weight,
	}).Error)
	return channel
}

func (h *toolRepairHarness) run(t *testing.T, channel *model.Channel, relayFormat types.RelayFormat, path string, body string) (*httptest.ResponseRecorder, *gin.Context) {
	t.Helper()
	recorder := &toolRepairStreamRecorder{
		ResponseRecorder: httptest.NewRecorder(),
		closeChan:        make(chan bool),
	}
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set("relay_mode", relayconstant.RelayModeChatCompletions)
	common.SetContextKey(ctx, constant.ContextKeyUserId, 4601)
	common.SetContextKey(ctx, constant.ContextKeyUserGroup, "default")
	common.SetContextKey(ctx, constant.ContextKeyUsingGroup, "default")
	common.SetContextKey(ctx, constant.ContextKeyTokenGroup, "default")
	common.SetContextKey(ctx, constant.ContextKeyTokenId, 4601)
	common.SetContextKey(ctx, constant.ContextKeyTokenKey, "tool-repair-token")
	common.SetContextKey(ctx, constant.ContextKeyUserSetting, dto.UserSetting{
		AcceptUnsetRatioModel: true,
		BillingPreference:     "wallet_only",
	})
	require.Nil(t, middleware.SetupContextForSelectedChannel(ctx, channel, toolRepairProbeModel))

	Relay(ctx, relayFormat)
	return recorder.ResponseRecorder, ctx
}

func (h *toolRepairHarness) latestLog(t *testing.T, logType int) model.Log {
	t.Helper()
	var log model.Log
	require.NoError(t, h.db.Where("type = ?", logType).Order("id DESC").First(&log).Error)
	return log
}

func logOtherMap(t *testing.T, log model.Log) map[string]interface{} {
	t.Helper()
	var other map[string]interface{}
	require.NoError(t, common.UnmarshalJsonStr(log.Other, &other))
	return other
}

const toolRepairOrphanBody = `{"model":"` + toolRepairProbeModel + `","messages":[` +
	`{"role":"user","content":"hi"},` +
	`{"role":"assistant","content":"","tool_calls":[{"id":"call_orphan","type":"function","function":{"name":"lookup","arguments":"{}"}}]},` +
	`{"role":"user","content":"next"}]}`

// 开关打开：出站 body 必须是修复后的形状，消费日志带审计。
func TestTextHelperRepairsOrphanToolHistory(t *testing.T) {
	harness := newToolRepairHarness(t)
	channel := harness.createChannel(t, 4601, dto.ChannelSettings{RepairToolHistory: true})
	previousErrorLogEnabled := constant.ErrorLogEnabled
	constant.ErrorLogEnabled = true
	t.Cleanup(func() { constant.ErrorLogEnabled = previousErrorLogEnabled })

	recorder, _ := harness.run(t, channel, types.RelayFormatOpenAI, "/v1/chat/completions", toolRepairOrphanBody)
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Equal(t, int32(1), harness.upstream.calls.Load())

	sent := harness.upstream.lastBody(t)
	require.NotContains(t, sent, "call_orphan", "孤儿调用不得发往上游")
	require.Contains(t, sent, `"role":"user"`)

	other := logOtherMap(t, harness.latestLog(t, model.LogTypeConsume))
	audit, ok := other["tool_history_repair"].(map[string]interface{})
	require.True(t, ok, "消费日志必须带 tool_history_repair 审计")
	require.Equal(t, "changed", audit["status"])
	require.Equal(t, "openai_chat", audit["entry"])
	require.EqualValues(t, 1, audit["dropped_tool_calls"])
	require.EqualValues(t, 1, audit["dropped_messages"])
}

// 开关关闭：同一请求原样转发，日志里不出现审计字段。
func TestTextHelperLeavesOrphanToolHistoryWhenSwitchOff(t *testing.T) {
	harness := newToolRepairHarness(t)
	channel := harness.createChannel(t, 4602, dto.ChannelSettings{})

	recorder, _ := harness.run(t, channel, types.RelayFormatOpenAI, "/v1/chat/completions", toolRepairOrphanBody)
	require.Equal(t, http.StatusOK, recorder.Code)

	sent := harness.upstream.lastBody(t)
	require.Contains(t, sent, "call_orphan", "开关关闭时不得改写 body")

	other := logOtherMap(t, harness.latestLog(t, model.LogTypeConsume))
	require.NotContains(t, other, "tool_history_repair")
}

// pass-through 语义优先：body 原样转发，审计说明跳过原因。
func TestTextHelperSkipsRepairOnPassThroughBody(t *testing.T) {
	harness := newToolRepairHarness(t)
	channel := harness.createChannel(t, 4603, dto.ChannelSettings{
		RepairToolHistory:      true,
		PassThroughBodyEnabled: true,
	})

	recorder, _ := harness.run(t, channel, types.RelayFormatOpenAI, "/v1/chat/completions", toolRepairOrphanBody)
	require.Equal(t, http.StatusOK, recorder.Code)

	require.Contains(t, harness.upstream.lastBody(t), "call_orphan")

	other := logOtherMap(t, harness.latestLog(t, model.LogTypeConsume))
	audit, ok := other["tool_history_repair"].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, "skipped", audit["status"])
	require.Equal(t, "passthrough", audit["reason"])
}

// 畸形 tool_calls 显式失败：400 + invalid_request，请求不达上游，不换渠道重试。
func TestTextHelperFailsClosedOnMalformedToolHistoryWithoutRetry(t *testing.T) {
	harness := newToolRepairHarness(t)
	channel := harness.createChannel(t, 4604, dto.ChannelSettings{RepairToolHistory: true})
	previousRetryTimes := common.RetryTimes
	previousErrorLogEnabled := constant.ErrorLogEnabled
	common.RetryTimes = 3
	constant.ErrorLogEnabled = true
	t.Cleanup(func() {
		common.RetryTimes = previousRetryTimes
		constant.ErrorLogEnabled = previousErrorLogEnabled
	})

	body := `{"model":"` + toolRepairProbeModel + `","messages":[{"role":"assistant","tool_calls":{"id":"A"}}]}`
	recorder, _ := harness.run(t, channel, types.RelayFormatOpenAI, "/v1/chat/completions", body)
	require.Equal(t, http.StatusBadRequest, recorder.Code)
	require.Contains(t, recorder.Body.String(), types.ErrorCodeInvalidRequest)
	require.Equal(t, int32(0), harness.upstream.calls.Load(), "畸形请求不得发往上游")

	other := logOtherMap(t, harness.latestLog(t, model.LogTypeError))
	audit, ok := other["tool_history_repair"].(map[string]interface{})
	require.True(t, ok, "失败日志必须带修复审计")
	require.Equal(t, "error", audit["status"])
	require.Equal(t, "malformed", audit["reason"])
}

// 修复清空全部消息时按 invalid_request 拒绝，不能发出空历史。
func TestTextHelperRejectsEmptyHistoryAfterRepair(t *testing.T) {
	harness := newToolRepairHarness(t)
	channel := harness.createChannel(t, 4605, dto.ChannelSettings{RepairToolHistory: true})

	body := `{"model":"` + toolRepairProbeModel + `","messages":[{"role":"tool","tool_call_id":"A","content":"ok"}]}`
	recorder, _ := harness.run(t, channel, types.RelayFormatOpenAI, "/v1/chat/completions", body)
	require.Equal(t, http.StatusBadRequest, recorder.Code)
	require.Contains(t, recorder.Body.String(), types.ErrorCodeInvalidRequest)
	require.Equal(t, int32(0), harness.upstream.calls.Load())
}

// 缺 role 的消息经 dto 往返后序列化为 role:""。开关打开时，带 tool_calls 的
// 空 role 消息在修复层显式失败，不把角色非法的请求发给上游。
func TestTextHelperFailsClosedOnToolCallsMessageWithoutRole(t *testing.T) {
	harness := newToolRepairHarness(t)
	channel := harness.createChannel(t, 4633, dto.ChannelSettings{RepairToolHistory: true})
	previousErrorLogEnabled := constant.ErrorLogEnabled
	constant.ErrorLogEnabled = true
	t.Cleanup(func() { constant.ErrorLogEnabled = previousErrorLogEnabled })

	body := `{"model":"` + toolRepairProbeModel + `","messages":[` +
		`{"role":"user","content":"hi"},` +
		`{"content":"no role","tool_calls":[{"id":"call_a","type":"function","function":{"name":"lookup","arguments":"{}"}}]}]}`
	recorder, _ := harness.run(t, channel, types.RelayFormatOpenAI, "/v1/chat/completions", body)
	require.Equal(t, http.StatusBadRequest, recorder.Code)
	require.Contains(t, recorder.Body.String(), types.ErrorCodeInvalidRequest)
	require.Equal(t, int32(0), harness.upstream.calls.Load(), "角色非法的请求不得发往上游")

	other := logOtherMap(t, harness.latestLog(t, model.LogTypeError))
	audit, ok := other["tool_history_repair"].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, "error", audit["status"])
	require.Equal(t, "malformed", audit["reason"])
}

// 缺 role 且完全没有工具字段时不触发修复：按 no_tool_fields 跳过，body 原样
// 转发（role 以空串出现在上游请求里）。
func TestTextHelperSkipsMessageWithoutRoleAndWithoutToolFields(t *testing.T) {
	harness := newToolRepairHarness(t)
	channel := harness.createChannel(t, 4634, dto.ChannelSettings{RepairToolHistory: true})

	body := `{"model":"` + toolRepairProbeModel + `","messages":[` +
		`{"role":"user","content":"hi"},` +
		`{"content":"no role"}]}`
	recorder, _ := harness.run(t, channel, types.RelayFormatOpenAI, "/v1/chat/completions", body)
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Equal(t, int32(1), harness.upstream.calls.Load())
	require.Contains(t, harness.upstream.lastBody(t), `"role":""`)

	other := logOtherMap(t, harness.latestLog(t, model.LogTypeConsume))
	audit, ok := other["tool_history_repair"].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, "skipped", audit["status"])
	require.Equal(t, "no_tool_fields", audit["reason"])
}

// Claude 入站、OpenAI 上游：转换出的孤儿 tool_calls 同样被修复。
func TestClaudeHelperRepairsOrphanToolHistory(t *testing.T) {
	harness := newToolRepairHarness(t)
	channel := harness.createChannel(t, 4606, dto.ChannelSettings{RepairToolHistory: true})

	body := `{"model":"` + toolRepairProbeModel + `","max_tokens":64,"messages":[` +
		`{"role":"user","content":"hi"},` +
		`{"role":"assistant","content":[{"type":"tool_use","id":"call_claude_orphan","name":"lookup","input":{}}]},` +
		`{"role":"user","content":"next"}]}`
	recorder, _ := harness.run(t, channel, types.RelayFormatClaude, "/v1/messages", body)
	require.Equal(t, http.StatusOK, recorder.Code)

	sent := harness.upstream.lastBody(t)
	require.NotContains(t, sent, "call_claude_orphan", "Claude 孤儿 tool_use 不得发往上游")

	other := logOtherMap(t, harness.latestLog(t, model.LogTypeConsume))
	audit, ok := other["tool_history_repair"].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, "changed", audit["status"])
	require.Equal(t, "claude_chat", audit["entry"])
}

// Chat Completions → Responses 桥接：修复发生在协议转换之前。
func TestChatViaResponsesRepairsBeforeConversion(t *testing.T) {
	harness := newToolRepairHarness(t)
	channel := harness.createChannel(t, 4607, dto.ChannelSettings{RepairToolHistory: true})
	settings := model_setting.GetGlobalSettings()
	settings.ChatCompletionsToResponsesPolicy = model_setting.ChatCompletionsToResponsesPolicy{
		Enabled: true,
		Rules: []model_setting.ProtocolConversionRule{{
			Name:           "tool-repair-probe",
			Enabled:        true,
			SourceEndpoint: model_setting.ProtocolEndpointChatCompletions,
			TargetEndpoint: model_setting.ProtocolEndpointResponses,
			ChannelIDs:     []int{channel.Id},
		}},
	}

	// Responses 桥接的上游响应是 Responses 结构，不是 chat.completion。
	harness.upstream.mutex.Lock()
	harness.upstream.bodies = nil
	harness.upstream.mutex.Unlock()
	recorder := &toolRepairStreamRecorder{ResponseRecorder: httptest.NewRecorder(), closeChan: make(chan bool)}
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(toolRepairOrphanBody))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set("relay_mode", relayconstant.RelayModeChatCompletions)
	common.SetContextKey(ctx, constant.ContextKeyUserId, 4601)
	common.SetContextKey(ctx, constant.ContextKeyUserGroup, "default")
	common.SetContextKey(ctx, constant.ContextKeyUsingGroup, "default")
	common.SetContextKey(ctx, constant.ContextKeyTokenGroup, "default")
	common.SetContextKey(ctx, constant.ContextKeyTokenId, 4601)
	common.SetContextKey(ctx, constant.ContextKeyTokenKey, "tool-repair-token")
	common.SetContextKey(ctx, constant.ContextKeyUserSetting, dto.UserSetting{
		AcceptUnsetRatioModel: true,
		BillingPreference:     "wallet_only",
	})
	require.Nil(t, middleware.SetupContextForSelectedChannel(ctx, channel, toolRepairProbeModel))

	// 该用例只关心发往上游的 Responses 请求体；上游返回 200 空即可，桥接后
	// 的响应解析失败不影响"修复先于转换"的断言。
	Relay(ctx, types.RelayFormatOpenAI)

	harness.upstream.mutex.Lock()
	paths := append([]string{}, harness.upstream.paths...)
	bodies := append([]string{}, harness.upstream.bodies...)
	harness.upstream.mutex.Unlock()
	require.NotEmpty(t, bodies, "上游没有收到 Responses 请求")
	require.Contains(t, paths[len(paths)-1], "/v1/responses")
	require.NotContains(t, bodies[len(bodies)-1], "call_orphan", "转换前必须已修复")
}

// 失败日志进程级入口：processChannelError 也会带上修复审计。
func TestProcessChannelErrorRecordsToolHistoryRepairAudit(t *testing.T) {
	db := setupChannelControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Log{}))

	previousErrorLogEnabled := constant.ErrorLogEnabled
	constant.ErrorLogEnabled = true
	t.Cleanup(func() { constant.ErrorLogEnabled = previousErrorLogEnabled })

	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	ctx.Set("id", 1)
	ctx.Set("token_name", "test-token")
	ctx.Set("original_model", toolRepairProbeModel)
	ctx.Set("token_id", 5)
	ctx.Set("group", "default")
	ctx.Set("channel_id", 4608)
	ctx.Set("channel_name", "tool-repair-probe")
	ctx.Set("channel_type", constant.ChannelTypeOpenAI)
	ctx.Set("username", "test-user")
	common.SetContextKey(ctx, constant.ContextKeyRequestStartTime, time.Now())
	common.SetContextKey(ctx, constant.ContextKeyUserSetting, dto.UserSetting{RecordIpLog: false})

	relayInfo := &relaycommon.RelayInfo{
		OriginModelName: toolRepairProbeModel,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:       constant.ChannelTypeOpenAI,
			UpstreamModelName: toolRepairProbeModel,
		},
		ToolHistoryRepair: &relaycommon.ToolHistoryRepairStats{
			Algorithm:        relaycommon.ToolHistoryRepairAlgorithm,
			Entry:            "openai_chat",
			Status:           relaycommon.ToolHistoryRepairStatusChanged,
			DroppedToolCalls: 1,
		},
	}
	processChannelError(
		ctx,
		relayInfo,
		types.ChannelError{ChannelId: 4608, ChannelType: constant.ChannelTypeOpenAI},
		types.NewErrorWithStatusCode(errors.New("upstream rejected repaired request"), types.ErrorCodeBadResponseStatusCode, http.StatusBadRequest),
	)

	var log model.Log
	require.NoError(t, db.Order("id DESC").First(&log).Error)
	other := logOtherMap(t, log)
	audit, ok := other["tool_history_repair"].(map[string]interface{})
	require.True(t, ok, "失败日志必须能看出该请求被修复过")
	require.Equal(t, "changed", audit["status"])
	require.EqualValues(t, 1, audit["dropped_tool_calls"])
}

// 换渠道重试：修复只作用于打开开关的那次尝试。首个渠道修复后上游 500，
// 第二个渠道（关闭开关）必须收到原始历史，且成功日志里不能残留上一条审计。
func TestToolHistoryRepairDoesNotLeakAcrossChannelRetry(t *testing.T) {
	harness := newToolRepairHarness(t)
	harness.upstream.failFirst = true
	first := harness.createChannelWithPriority(t, 4610, dto.ChannelSettings{RepairToolHistory: true}, 10)
	harness.createChannelWithPriority(t, 4611, dto.ChannelSettings{}, 5)
	previousRetryTimes := common.RetryTimes
	common.RetryTimes = 3
	t.Cleanup(func() { common.RetryTimes = previousRetryTimes })

	recorder, _ := harness.run(t, first, types.RelayFormatOpenAI, "/v1/chat/completions", toolRepairOrphanBody)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Equal(t, int32(2), harness.upstream.calls.Load(), "必须发生一次换渠道重试")

	harness.upstream.mutex.Lock()
	firstBody := harness.upstream.bodies[0]
	secondBody := harness.upstream.bodies[1]
	harness.upstream.mutex.Unlock()
	require.NotContains(t, firstBody, "call_orphan", "首个渠道修复了历史")
	require.Contains(t, secondBody, "call_orphan", "第二个渠道未开修复，必须收到原始历史")

	other := logOtherMap(t, harness.latestLog(t, model.LogTypeConsume))
	require.NotContains(t, other, "tool_history_repair", "上一轮审计不得残留到本轮")
}

// 流式修复：出站 body 被修复，客户端正常收流。
func TestTextHelperRepairsToolHistoryOnStream(t *testing.T) {
	harness := newToolRepairHarness(t)
	harness.upstream.stream = true
	channel := harness.createChannel(t, 4612, dto.ChannelSettings{RepairToolHistory: true})

	body := `{"model":"` + toolRepairProbeModel + `","stream":true,"messages":[` +
		`{"role":"user","content":"hi"},` +
		`{"role":"assistant","content":"","tool_calls":[{"id":"call_orphan","type":"function","function":{"name":"lookup","arguments":"{}"}}]},` +
		`{"role":"user","content":"next"}]}`
	recorder, _ := harness.run(t, channel, types.RelayFormatOpenAI, "/v1/chat/completions", body)
	require.Equal(t, http.StatusOK, recorder.Code)
	require.NotContains(t, harness.upstream.lastBody(t), "call_orphan")
	require.Contains(t, recorder.Body.String(), "[DONE]")
	require.Contains(t, recorder.Body.String(), "ok")

	other := logOtherMap(t, harness.latestLog(t, model.LogTypeConsume))
	audit, ok := other["tool_history_repair"].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, "changed", audit["status"])
}

// 上游流不带 usage 时按网关估算结算：修复后的估算必须反映在结算 prompt
// tokens 上，而不是继续沿用入站（含孤儿调用）的估算。
func TestStreamSettlementUsesRepairedEstimate(t *testing.T) {
	harness := newToolRepairHarness(t)
	harness.upstream.stream = true
	harness.upstream.streamNoUsage = true
	channel := harness.createChannel(t, 4613, dto.ChannelSettings{RepairToolHistory: true})

	body := `{"model":"` + toolRepairProbeModel + `","stream":true,"messages":[` +
		`{"role":"user","content":"hi"},` +
		`{"role":"assistant","content":"","tool_calls":[{"id":"call_orphan","type":"function","function":{"name":"lookup","arguments":"{\"long\":\"padding padding padding padding\"}"}}]},` +
		`{"role":"user","content":"next"}]}`

	recorder, _ := harness.run(t, channel, types.RelayFormatOpenAI, "/v1/chat/completions", body)
	require.Equal(t, http.StatusOK, recorder.Code)
	repairedLog := harness.latestLog(t, model.LogTypeConsume)

	// 关掉修复再发同一请求：结算应使用未裁剪历史的估算。
	channel.SetSetting(dto.ChannelSettings{})
	require.NoError(t, harness.db.Save(channel).Error)
	recorder, _ = harness.run(t, channel, types.RelayFormatOpenAI, "/v1/chat/completions", body)
	require.Equal(t, http.StatusOK, recorder.Code)
	unrepairedLog := harness.latestLog(t, model.LogTypeConsume)

	require.Greater(t, repairedLog.PromptTokens, 0)
	require.Greater(t, unrepairedLog.PromptTokens, repairedLog.PromptTokens,
		"修复后历史更短，结算 prompt tokens 必须更少")
}

// param_override 可能删掉工具回复，从而在修复之后重新造出孤儿；修复必须在
// override 之后执行，才能看到最终 body 上的孤儿。
func TestToolHistoryRepairRunsAfterParamOverride(t *testing.T) {
	harness := newToolRepairHarness(t)
	channel := harness.createChannel(t, 4614, dto.ChannelSettings{RepairToolHistory: true})
	override := `{"operations":[{"path":"messages.2","mode":"delete"}]}`
	channel.ParamOverride = &override
	require.NoError(t, harness.db.Save(channel).Error)

	body := `{"model":"` + toolRepairProbeModel + `","messages":[` +
		`{"role":"user","content":"hi"},` +
		`{"role":"assistant","content":"","tool_calls":[{"id":"call_kept","type":"function","function":{"name":"lookup","arguments":"{}"}}]},` +
		`{"role":"tool","tool_call_id":"call_kept","content":"ok"}]}`
	recorder, _ := harness.run(t, channel, types.RelayFormatOpenAI, "/v1/chat/completions", body)
	require.Equal(t, http.StatusOK, recorder.Code)

	sent := harness.upstream.lastBody(t)
	require.NotContains(t, sent, "call_kept", "override 删除回复后留下的孤儿调用必须被修复")
	require.NotContains(t, sent, `"role":"tool"`)

	other := logOtherMap(t, harness.latestLog(t, model.LogTypeConsume))
	audit, ok := other["tool_history_repair"].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, "changed", audit["status"])
	require.EqualValues(t, 1, audit["dropped_tool_calls"])
}
