package controller

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"

	"github.com/stretchr/testify/require"
)

// auditUpstreamError 让上游按固定状态/消息拒绝请求，用于观察失败尝试的日志字段。
func newAuditErrorUpstream(t *testing.T, status int, message string) *terminalErrorUpstream {
	t.Helper()
	return newTerminalErrorUpstream(t, status, message, "")
}

func auditMapFromLog(t *testing.T, row model.Log) map[string]interface{} {
	t.Helper()
	other := logOtherMap(t, row)
	raw, ok := other["tool_history_audit"]
	require.True(t, ok, "错误日志必须带 tool_history_audit")
	m, ok := raw.(map[string]interface{})
	require.True(t, ok)
	return m
}

// 渠道修复开关关闭、上游因孤儿历史返回 400 时，错误日志必须带只读审计，
// 且计数指向日志真正要解释的那次出站 body。
func TestRelayErrorLogCarriesToolHistoryAuditForUpstream4xx(t *testing.T) {
	harness := newToolRepairHarness(t)
	withTerminalErrorRetrySettings(t, 0)

	upstream := newAuditErrorUpstream(t, http.StatusBadRequest, "insufficient tool messages following tool_calls message")
	channel := createTerminalErrorChannel(t, harness, 4701, 10, upstream.server.URL)
	// 开关保持关闭：审计是只读诊断，不依赖修复开关。

	body := `{"model":"` + toolRepairProbeModel + `","messages":[` +
		`{"role":"user","content":"hi"},` +
		`{"role":"assistant","content":"","tool_calls":[{"id":"call_orphan","type":"function","function":{"name":"lookup","arguments":"{}"}}]},` +
		`{"role":"user","content":"next"}]}`
	recorder, _ := harness.run(t, channel, types.RelayFormatOpenAI, "/v1/chat/completions", body)
	require.Equal(t, http.StatusBadRequest, recorder.Code)

	rows := errorLogRows(t, harness)
	require.Len(t, rows, 1)
	audit := auditMapFromLog(t, rows[0])
	require.EqualValues(t, true, audit["has_messages"])
	require.NotContains(t, audit, "malformed")
	require.EqualValues(t, 3, audit["message_count"])
	require.EqualValues(t, 1, audit["unanswered_call_ids"])
	require.EqualValues(t, 0, audit["orphan_reply_ids"])
	sequence, ok := audit["role_sequence"].([]interface{})
	require.True(t, ok)
	require.Equal(t, []interface{}{"user", "assistant", "user"}, sequence)
	calls, ok := audit["assistant_call_ids"].([]interface{})
	require.True(t, ok)
	require.Equal(t, []interface{}{"call_orphan"}, calls)

	serialized := fmt.Sprint(audit)
	require.NotContains(t, serialized, "hi")
	require.NotContains(t, serialized, "lookup")
}

// 上游 400 且渠道开关打开时（pass-through 渠道不修复），审计同样挂载：
// 记录的是实际发出去的原始 body。
func TestRelayErrorLogAuditMountedWhenRepairSwitchOn(t *testing.T) {
	harness := newToolRepairHarness(t)
	withTerminalErrorRetrySettings(t, 0)

	upstream := newAuditErrorUpstream(t, http.StatusBadRequest, "upstream rejected tool history")
	repairOn := harness.createChannel(t, 4702, dto.ChannelSettings{RepairToolHistory: true})
	repairOn.BaseURL = &upstream.server.URL
	require.NoError(t, harness.db.Save(repairOn).Error)

	body := `{"model":"` + toolRepairProbeModel + `","messages":[` +
		`{"role":"assistant","content":"","tool_calls":[{"id":"call_ok","type":"function","function":{"name":"lookup","arguments":"{}"}}]},` +
		`{"role":"tool","tool_call_id":"call_ok","content":"ok"}]}`
	recorder, _ := harness.run(t, repairOn, types.RelayFormatOpenAI, "/v1/chat/completions", body)
	require.Equal(t, http.StatusBadRequest, recorder.Code)

	rows := errorLogRows(t, harness)
	require.Len(t, rows, 1)
	audit := auditMapFromLog(t, rows[0])
	require.EqualValues(t, 0, audit["unanswered_call_ids"])
	require.EqualValues(t, 0, audit["orphan_reply_ids"])
}

// 上游 5xx 与成功请求都不产生审计字段：只读审计只服务"上游 4xx 为什么拒绝"。
func TestRelayErrorLogNoAuditWithoutUpstream4xx(t *testing.T) {
	harness := newToolRepairHarness(t)
	withTerminalErrorRetrySettings(t, 0)

	upstream := newAuditErrorUpstream(t, http.StatusBadGateway, "bad gateway")
	channel := createTerminalErrorChannel(t, harness, 4703, 10, upstream.server.URL)

	body := `{"model":"` + toolRepairProbeModel + `","messages":[` +
		`{"role":"assistant","content":"","tool_calls":[{"id":"call_orphan","type":"function","function":{"name":"lookup","arguments":"{}"}}]}]}`
	recorder, _ := harness.run(t, channel, types.RelayFormatOpenAI, "/v1/chat/completions", body)
	require.Equal(t, http.StatusBadGateway, recorder.Code)

	rows := errorLogRows(t, harness)
	require.Len(t, rows, 1)
	other := logOtherMap(t, rows[0])
	require.NotContains(t, other, "tool_history_audit")
}

// 成功路径（200）不产生错误日志，消费日志里也不得出现 tool_history_audit：
// 该字段只服务失败尝试的诊断。
func TestRelaySuccessLogHasNoToolHistoryAudit(t *testing.T) {
	harness := newToolRepairHarness(t)
	channel := harness.createChannel(t, 4705, dto.ChannelSettings{})

	body := `{"model":"` + toolRepairProbeModel + `","messages":[` +
		`{"role":"assistant","content":"","tool_calls":[{"id":"call_orphan","type":"function","function":{"name":"lookup","arguments":"{}"}}]}]}`
	recorder, _ := harness.run(t, channel, types.RelayFormatOpenAI, "/v1/chat/completions", body)
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Empty(t, errorLogRows(t, harness))

	other := logOtherMap(t, harness.latestLog(t, model.LogTypeConsume))
	require.NotContains(t, other, "tool_history_audit")
}

// 无工具字段的普通请求即便失败也不挂载审计（渠道开关关闭时 mount 直接跳过），
// 日志里不出现该字段。
func TestRelayErrorLogNoAuditForPlainBody(t *testing.T) {
	harness := newToolRepairHarness(t)
	withTerminalErrorRetrySettings(t, 0)

	upstream := newAuditErrorUpstream(t, http.StatusBadRequest, "plain rejection")
	channel := createTerminalErrorChannel(t, harness, 4704, 10, upstream.server.URL)

	recorder, _ := harness.run(t, channel, types.RelayFormatOpenAI, "/v1/chat/completions", terminalErrorRequestBody)
	require.Equal(t, http.StatusBadRequest, recorder.Code)

	rows := errorLogRows(t, harness)
	require.Len(t, rows, 1)
	other := logOtherMap(t, rows[0])
	require.NotContains(t, other, "tool_history_audit")
}

// pass-through 渠道（开关打开）不修复 body，但失败日志的审计必须描述原样
// 发出去的 body：孤儿计数照记。
func TestRelayErrorLogAuditForPassThroughBody(t *testing.T) {
	harness := newToolRepairHarness(t)
	withTerminalErrorRetrySettings(t, 0)

	upstream := newAuditErrorUpstream(t, http.StatusBadRequest, "upstream rejected tool history")
	channel := harness.createChannel(t, 4706, dto.ChannelSettings{
		RepairToolHistory:      true,
		PassThroughBodyEnabled: true,
	})
	channel.BaseURL = &upstream.server.URL
	require.NoError(t, harness.db.Save(channel).Error)

	body := `{"model":"` + toolRepairProbeModel + `","messages":[` +
		`{"role":"assistant","content":"","tool_calls":[{"id":"call_orphan","type":"function","function":{"name":"lookup","arguments":"{}"}}]},` +
		`{"role":"user","content":"next"}]}`
	recorder, _ := harness.run(t, channel, types.RelayFormatOpenAI, "/v1/chat/completions", body)
	require.Equal(t, http.StatusBadRequest, recorder.Code)
	require.Equal(t, 1, upstream.callCount())
	// pass-through 不改写 body 由 TestTextHelperSkipsRepairOnPassThroughBody 钉住。

	rows := errorLogRows(t, harness)
	require.Len(t, rows, 1)
	audit := auditMapFromLog(t, rows[0])
	require.EqualValues(t, 1, audit["unanswered_call_ids"])
}

// body 存在但 messages 缺失/非数组时审计仍落盘：malformed 就是失败原因本身。
func TestAppendToolHistoryAuditForLogMalformed(t *testing.T) {
	info := &relaycommon.RelayInfo{}
	info.OutboundRequestBodyForAudit = []byte(`{"model":"m","messages":"nope"}`)
	other := map[string]interface{}{}
	appendToolHistoryAuditForLog(info, other)

	audit, ok := other["tool_history_audit"].(relaycommon.ToolHistoryAudit)
	require.True(t, ok)
	require.True(t, audit.Malformed)

	// 完全没有挂载（普通流量）时不写字段。
	other2 := map[string]interface{}{}
	appendToolHistoryAuditForLog(&relaycommon.RelayInfo{}, other2)
	require.NotContains(t, other2, "tool_history_audit")
}

// 跳过的审计（请求体过大）也要落日志：运维需要区分"没有消息数组"与
// "有消息但审计被跳过"。
func TestAppendToolHistoryAuditForLogIncludesSkippedAudit(t *testing.T) {
	info := &relaycommon.RelayInfo{
		OutboundRequestBodyForAudit: []byte(`{"messages":[{"role":"user","content":"` +
			strings.Repeat("x", 4<<20) + `"}]}`),
	}
	other := map[string]interface{}{}
	appendToolHistoryAuditForLog(info, other)

	audit, ok := other["tool_history_audit"].(relaycommon.ToolHistoryAudit)
	require.True(t, ok)
	require.Equal(t, "body_too_large", audit.Skipped)
}

// 没有 messages 数组的请求体不产生审计字段。
func TestAppendToolHistoryAuditForLogSkipsNonMessagesBody(t *testing.T) {
	info := &relaycommon.RelayInfo{
		OutboundRequestBodyForAudit: []byte(`{"input":"hi"}`),
	}
	other := map[string]interface{}{}
	appendToolHistoryAuditForLog(info, other)
	require.NotContains(t, other, "tool_history_audit")
}
