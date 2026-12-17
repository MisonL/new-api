package relay

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const orphanToolHistoryBody = `{"model":"m","messages":[` +
	`{"role":"user","content":"hi"},` +
	`{"role":"assistant","content":"","tool_calls":[{"id":"A","type":"function","function":{"name":"f","arguments":"{}"}}]},` +
	`{"role":"user","content":"next"}]}`

func newToolRepairInfo(repair bool) *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		RelayMode: relayconstant.RelayModeChatCompletions,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelSetting: dto.ChannelSettings{RepairToolHistory: repair},
		},
	}
}

func newToolRepairContext() *gin.Context {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	return c
}

// 开关关闭时修复不可见：body 原样返回，不产生审计，也不动估算。
func TestApplyToolHistoryRepairDisabledLeavesBodyAndAuditUntouched(t *testing.T) {
	c := newToolRepairContext()
	info := newToolRepairInfo(false)
	info.SetEstimatePromptTokens(120)
	info.SetBaselineEstimatePromptTokens(120)

	out, newAPIError := applyToolHistoryRepair(c, info, toolHistoryRepairEntryOpenAIChat, []byte(orphanToolHistoryBody))
	require.Nil(t, newAPIError)
	require.Equal(t, orphanToolHistoryBody, string(out))
	require.Nil(t, info.ToolHistoryRepair)
	require.Equal(t, 120, info.GetEstimatePromptTokens())
}

// pass-through 不重写 body，但开关打开时必须留下 skipped/passthrough 审计，
// 否则日志里无法区分"没修"和"不该修"。
func TestApplyToolHistoryRepairSkipsPassThrough(t *testing.T) {
	c := newToolRepairContext()
	info := newToolRepairInfo(true)
	info.ChannelSetting.PassThroughBodyEnabled = true

	out, newAPIError := applyToolHistoryRepair(c, info, toolHistoryRepairEntryOpenAIChat, []byte(orphanToolHistoryBody))
	require.Nil(t, newAPIError)
	require.Equal(t, orphanToolHistoryBody, string(out))
	require.NotNil(t, info.ToolHistoryRepair)
	require.Equal(t, relaycommon.ToolHistoryRepairStatusSkipped, info.ToolHistoryRepair.Status)
	require.Equal(t, relaycommon.ToolHistoryRepairReasonPassthrough, info.ToolHistoryRepair.Reason)
	require.Equal(t, toolHistoryRepairEntryOpenAIChat, info.ToolHistoryRepair.Entry)
}

// Claude 原生块形状没有消息级 tool_calls，跳过并在 reason 里标出块形状。
func TestApplyToolHistoryRepairSkipsNonOpenAIShape(t *testing.T) {
	c := newToolRepairContext()
	info := newToolRepairInfo(true)
	claudeBody := `{"system":"s","messages":[{"role":"assistant","content":[{"type":"tool_use","id":"A","name":"f","input":{}}]}]}`

	out, newAPIError := applyToolHistoryRepair(c, info, toolHistoryRepairEntryClaudeChat, []byte(claudeBody))
	require.Nil(t, newAPIError)
	require.Equal(t, claudeBody, string(out))
	require.NotNil(t, info.ToolHistoryRepair)
	require.Equal(t, relaycommon.ToolHistoryRepairStatusSkipped, info.ToolHistoryRepair.Status)
	require.Equal(t, relaycommon.ToolHistoryRepairReasonClaudeShape, info.ToolHistoryRepair.Reason)
	require.Equal(t, toolHistoryRepairEntryClaudeChat, info.ToolHistoryRepair.Entry)
}

// 完全不含工具字段的普通 OpenAI body 也跳过，但 reason 区分成 no_tool_fields。
func TestApplyToolHistoryRepairSkipsPlainBodyWithoutToolFields(t *testing.T) {
	c := newToolRepairContext()
	info := newToolRepairInfo(true)
	plainBody := `{"model":"m","messages":[{"role":"user","content":"hi"}]}`

	out, newAPIError := applyToolHistoryRepair(c, info, toolHistoryRepairEntryOpenAIChat, []byte(plainBody))
	require.Nil(t, newAPIError)
	require.Equal(t, plainBody, string(out))
	require.NotNil(t, info.ToolHistoryRepair)
	require.Equal(t, relaycommon.ToolHistoryRepairStatusSkipped, info.ToolHistoryRepair.Status)
	require.Equal(t, relaycommon.ToolHistoryRepairReasonNoToolFields, info.ToolHistoryRepair.Reason)
}

// 畸形 tool_calls 必须显式失败且跳过重试：畸形结构换个渠道也一样失败。
func TestApplyToolHistoryRepairRejectsMalformedWithSkipRetry(t *testing.T) {
	c := newToolRepairContext()
	info := newToolRepairInfo(true)
	body := `{"model":"m","messages":[{"role":"assistant","tool_calls":{"id":"A"}}]}`

	out, newAPIError := applyToolHistoryRepair(c, info, toolHistoryRepairEntryOpenAIChat, []byte(body))
	require.NotNil(t, newAPIError)
	require.Equal(t, types.ErrorCodeInvalidRequest, newAPIError.GetErrorCode())
	require.Equal(t, http.StatusBadRequest, newAPIError.StatusCode)
	require.True(t, types.IsSkipRetryError(newAPIError))
	require.Equal(t, body, string(out), "失败时不得改动出站 body")
	require.NotNil(t, info.ToolHistoryRepair)
	require.Equal(t, relaycommon.ToolHistoryRepairStatusError, info.ToolHistoryRepair.Status)
	require.Equal(t, "malformed", info.ToolHistoryRepair.Reason)
}

// 修复清空全部消息时报错，不能发出空历史。
func TestApplyToolHistoryRepairEmptyHistoryFailsClosed(t *testing.T) {
	c := newToolRepairContext()
	info := newToolRepairInfo(true)
	body := `{"model":"m","messages":[{"role":"tool","tool_call_id":"A","content":"ok"}]}`

	_, newAPIError := applyToolHistoryRepair(c, info, toolHistoryRepairEntryOpenAIChat, []byte(body))
	require.NotNil(t, newAPIError)
	require.Equal(t, types.ErrorCodeInvalidRequest, newAPIError.GetErrorCode())
	require.True(t, types.IsSkipRetryError(newAPIError))
	require.NotNil(t, info.ToolHistoryRepair)
	require.Equal(t, "empty_history", info.ToolHistoryRepair.Reason)
}

// 发生改动时审计带计数，出站 body 为修复结果。
func TestApplyToolHistoryRepairRecordsChangedCounts(t *testing.T) {
	c := newToolRepairContext()
	info := newToolRepairInfo(true)

	out, newAPIError := applyToolHistoryRepair(c, info, toolHistoryRepairEntryChatViaResponses, []byte(orphanToolHistoryBody))
	require.Nil(t, newAPIError)
	require.NotContains(t, string(out), "tool_calls")
	require.Contains(t, string(out), `"role":"user"`)
	require.NotNil(t, info.ToolHistoryRepair)
	require.Equal(t, relaycommon.ToolHistoryRepairStatusChanged, info.ToolHistoryRepair.Status)
	require.Equal(t, relaycommon.ToolHistoryRepairAlgorithm, info.ToolHistoryRepair.Algorithm)
	require.Equal(t, toolHistoryRepairEntryChatViaResponses, info.ToolHistoryRepair.Entry)
	require.Equal(t, 1, info.ToolHistoryRepair.DroppedToolCalls)
	require.Equal(t, 1, info.ToolHistoryRepair.DroppedMessages)
}

// CountToken 关闭时绝不把估算写成 0：预扣、结算都靠这个数字。
func TestApplyToolHistoryRepairKeepsEstimateWhenCountTokenOff(t *testing.T) {
	previousCountToken := constant.CountToken
	constant.CountToken = false
	t.Cleanup(func() { constant.CountToken = previousCountToken })

	c := newToolRepairContext()
	info := newToolRepairInfo(true)
	info.SetEstimatePromptTokens(1000)
	info.SetBaselineEstimatePromptTokens(1000)

	out, newAPIError := applyToolHistoryRepair(c, info, toolHistoryRepairEntryOpenAIChat, []byte(orphanToolHistoryBody))
	require.Nil(t, newAPIError)
	require.Contains(t, string(out), `"role":"user"`)
	require.Equal(t, relaycommon.ToolHistoryRepairStatusChanged, info.ToolHistoryRepair.Status)
	require.Equal(t, 1000, info.GetEstimatePromptTokens(), "CountToken 关闭时不得覆盖入站估算")
	require.False(t, info.RepairEstimateOverridden())
}

// 重试换渠道：上一轮替换过的估算必须回到入站基线，未修复的渠道不能继承
// 被裁剪过的数字。
func TestApplyToolHistoryRepairRestoresBaselineOnNonRepairingAttempt(t *testing.T) {
	c := newToolRepairContext()
	info := newToolRepairInfo(true)
	info.SetBaselineEstimatePromptTokens(1000)
	// 模拟上一渠道修复后的工作估算。
	info.SetEstimatePromptTokens(400)
	info.MarkRepairEstimateOverride()

	completeBody := `{"model":"m","messages":[` +
		`{"role":"assistant","content":"","tool_calls":[{"id":"A","type":"function","function":{"name":"f","arguments":"{}"}}]},` +
		`{"role":"tool","tool_call_id":"A","content":"ok"}]}`
	out, newAPIError := applyToolHistoryRepair(c, info, toolHistoryRepairEntryOpenAIChat, []byte(completeBody))
	require.Nil(t, newAPIError)
	require.Equal(t, completeBody, string(out))
	require.Equal(t, relaycommon.ToolHistoryRepairStatusUnchanged, info.ToolHistoryRepair.Status)
	require.Equal(t, 1000, info.GetEstimatePromptTokens(), "未修复的渠道必须恢复入站基线")
	require.False(t, info.RepairEstimateOverridden())
}

// InitChannelMeta 是每轮渠道尝试的入口：必须回滚上一轮的工作估算并清掉审计。
func TestInitChannelMetaRestoresBaselineAndResetsAudit(t *testing.T) {
	c := newToolRepairContext()
	info := newToolRepairInfo(true)
	info.SetBaselineEstimatePromptTokens(1000)
	info.SetEstimatePromptTokens(400)
	info.MarkRepairEstimateOverride()
	info.ToolHistoryRepair = &relaycommon.ToolHistoryRepairStats{Status: relaycommon.ToolHistoryRepairStatusChanged}
	info.OutboundRequestBodyForAudit = []byte(`{"messages":[]}`)

	info.InitChannelMeta(c)

	require.Equal(t, 1000, info.GetEstimatePromptTokens())
	require.False(t, info.RepairEstimateOverridden())
	require.Nil(t, info.ToolHistoryRepair)
	require.Nil(t, info.OutboundRequestBodyForAudit, "重试不得复用上一渠道的审计 body")
}

// 挂载真值表：repair 开关 × 三种 body 形状。合并扫描后每条路径的挂载
// 决策必须与旧实现逐位一致（开关关：仅 OpenAI 标记挂载；开关开：Claude
// 形状与无工具字段都不挂载，其余挂载）。
func TestMountOutboundBodyForAuditTruthTable(t *testing.T) {
	claudeBody := []byte(`{"system":"s","messages":[{"role":"assistant","content":[{"type":"tool_use","id":"A","name":"f","input":{}}]}]}`)
	plainBody := []byte(`{"model":"m","messages":[{"role":"user","content":"hi"}]}`)
	openAIBody := []byte(orphanToolHistoryBody)

	cases := []struct {
		name        string
		repair      bool
		body        []byte
		wantMounted bool
	}{
		{"repair-off/openai-markers", false, openAIBody, true},
		{"repair-off/claude-shape", false, claudeBody, false},
		{"repair-off/plain", false, plainBody, false},
		{"repair-on/openai-markers", true, openAIBody, true},
		{"repair-on/claude-shape", true, claudeBody, false},
		{"repair-on/plain", true, plainBody, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			info := newToolRepairInfo(tc.repair)
			mountOutboundBodyForAudit(info, tc.body)
			if tc.wantMounted {
				require.Equal(t, tc.body, info.OutboundRequestBodyForAudit)
			} else {
				require.Nil(t, info.OutboundRequestBodyForAudit)
			}
		})
	}

	// nil info 不得 panic。
	mountOutboundBodyForAudit(nil, openAIBody)
}
