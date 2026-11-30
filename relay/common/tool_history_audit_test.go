package common

import (
	"strings"
	"testing"
	"unicode/utf8"

	rootcommon "github.com/QuantumNous/new-api/common"

	"github.com/stretchr/testify/require"
)

// 合法历史：一个调用一个回复，所有异常计数为 0，序列完整。
func TestAnalyzeOpenAIToolHistoryValid(t *testing.T) {
	body := []byte(`{"model":"m","messages":[` +
		`{"role":"user","content":"hi"},` +
		`{"role":"assistant","content":"","tool_calls":[{"id":"call_A","type":"function","function":{"name":"lookup","arguments":"{}"}}]},` +
		`{"role":"tool","tool_call_id":"call_A","content":"ok"}]}`)

	audit := AnalyzeOpenAIToolHistory(body)
	require.True(t, audit.HasMessages)
	require.False(t, audit.Malformed)
	require.Equal(t, 3, audit.MessageCount)
	require.Equal(t, []string{"user", "assistant", "tool"}, audit.RoleSequence)
	require.Equal(t, []string{"call_A"}, audit.AssistantCallIDs)
	require.Equal(t, []string{"call_A"}, audit.ToolReplyIDs)
	require.Equal(t, 0, audit.UnansweredCallIDs)
	require.Equal(t, 0, audit.OrphanReplyIDs)
	require.Equal(t, 0, audit.DuplicateCallIDs)
	require.Equal(t, 0, audit.DuplicateReplyIDs)
}

// 孤儿调用：assistant 的 tool_call 没有相邻回复。
func TestAnalyzeOpenAIToolHistoryCountsOrphanCall(t *testing.T) {
	body := []byte(`{"messages":[` +
		`{"role":"user","content":"hi"},` +
		`{"role":"assistant","content":"x","tool_calls":[{"id":"call_orphan","type":"function","function":{"name":"f","arguments":"{}"}}]}]}`)

	audit := AnalyzeOpenAIToolHistory(body)
	require.Equal(t, 1, audit.UnansweredCallIDs)
	require.Equal(t, 0, audit.OrphanReplyIDs)
	require.Equal(t, []string{"call_orphan"}, audit.AssistantCallIDs)
	require.Empty(t, audit.ToolReplyIDs)
}

// 孤儿回复：tool 消息前面没有带调用的 assistant，答复无处归属。
func TestAnalyzeOpenAIToolHistoryCountsOrphanReply(t *testing.T) {
	body := []byte(`{"messages":[` +
		`{"role":"user","content":"hi"},` +
		`{"role":"tool","tool_call_id":"call_ghost","content":"orphan reply"}]}`)

	audit := AnalyzeOpenAIToolHistory(body)
	require.Equal(t, 1, audit.OrphanReplyIDs)
	require.Equal(t, []string{"call_ghost"}, audit.ToolReplyIDs)
	require.Empty(t, audit.AssistantCallIDs)
}

// 重复回复：同一调用被回复两次，第二条计入重复，第一条正常归属。
func TestAnalyzeOpenAIToolHistoryCountsDuplicateReply(t *testing.T) {
	body := []byte(`{"messages":[` +
		`{"role":"assistant","content":"","tool_calls":[{"id":"call_A","type":"function","function":{"name":"f","arguments":"{}"}}]},` +
		`{"role":"tool","tool_call_id":"call_A","content":"1"},` +
		`{"role":"tool","tool_call_id":"call_A","content":"2"}]}`)

	audit := AnalyzeOpenAIToolHistory(body)
	require.Equal(t, 1, audit.DuplicateReplyIDs)
	require.Equal(t, 0, audit.UnansweredCallIDs)
	require.Equal(t, 0, audit.OrphanReplyIDs)
	require.Equal(t, []string{"call_A", "call_A"}, audit.ToolReplyIDs)
}

// 重复调用 id：整组按歧义处理，计入 duplicate_call_ids；两个回复都不再算作
// 归属成功（第一条因 id 歧义成孤儿，第二条算重复）。
func TestAnalyzeOpenAIToolHistoryCountsDuplicateCall(t *testing.T) {
	body := []byte(`{"messages":[` +
		`{"role":"assistant","content":"","tool_calls":[` +
		`{"id":"call_A","type":"function","function":{"name":"f","arguments":"{}"}},` +
		`{"id":"call_A","type":"function","function":{"name":"g","arguments":"{}"}}]},` +
		`{"role":"tool","tool_call_id":"call_A","content":"1"},` +
		`{"role":"tool","tool_call_id":"call_A","content":"2"}]}`)

	audit := AnalyzeOpenAIToolHistory(body)
	require.Equal(t, 1, audit.DuplicateCallIDs)
	require.Equal(t, 1, audit.OrphanReplyIDs)
	require.Equal(t, 1, audit.DuplicateReplyIDs)
	require.Equal(t, 0, audit.UnansweredCallIDs)
}

// 畸形 tool_calls（不是数组）复用修复器的严格解析口径：标记 malformed，
// 不 panic。
func TestAnalyzeOpenAIToolHistoryMalformed(t *testing.T) {
	body := []byte(`{"messages":[{"role":"assistant","tool_calls":{"id":"A"}}]}`)

	audit := AnalyzeOpenAIToolHistory(body)
	require.True(t, audit.Malformed)
	require.True(t, audit.HasMessages)
}

// tool_calls 出现在非 assistant 角色上，同样按 malformed 记账。
func TestAnalyzeOpenAIToolHistoryToolCallsOnWrongRole(t *testing.T) {
	body := []byte(`{"messages":[{"role":"user","tool_calls":[{"id":"A","type":"function","function":{"name":"f","arguments":"{}"}}]}]}`)

	audit := AnalyzeOpenAIToolHistory(body)
	require.True(t, audit.Malformed)
}

// messages 不是数组时只标 malformed，不去猜内容。
func TestAnalyzeOpenAIToolHistoryMessagesNotArray(t *testing.T) {
	audit := AnalyzeOpenAIToolHistory([]byte(`{"messages":"nope"}`))
	require.True(t, audit.Malformed)
	require.False(t, audit.HasMessages)
}

// 没有 messages 字段：has_messages=false，其余全部零值。
func TestAnalyzeOpenAIToolHistoryNoMessages(t *testing.T) {
	audit := AnalyzeOpenAIToolHistory([]byte(`{"model":"m"}`))
	require.False(t, audit.HasMessages)
	require.False(t, audit.Malformed)
	require.Equal(t, 0, audit.MessageCount)
}

// 超限截断：role序列与两类 id 列表都按 50 上限截断并置位 truncated，
// 但 MessageCount 与异常计数仍统计全量。
func TestAnalyzeOpenAIToolHistoryTruncatesLongFields(t *testing.T) {
	var calls []string
	var replies []string
	for i := 0; i < 60; i++ {
		id := "call_" + itoa(i)
		calls = append(calls, `{"id":"`+id+`","type":"function","function":{"name":"f","arguments":"{}"}}`)
		replies = append(replies, `{"role":"tool","tool_call_id":"`+id+`","content":"r"}`)
	}
	body := []byte(`{"messages":[{"role":"assistant","content":"","tool_calls":[` +
		strings.Join(calls, ",") + `]},` + strings.Join(replies, ",") + `]}`)

	audit := AnalyzeOpenAIToolHistory(body)
	require.Equal(t, 61, audit.MessageCount)
	require.Len(t, audit.RoleSequence, 50)
	require.True(t, audit.RoleSequenceTruncated)
	require.Len(t, audit.AssistantCallIDs, 50)
	require.True(t, audit.AssistantCallIDsTruncated)
	require.Len(t, audit.ToolReplyIDs, 50)
	require.True(t, audit.ToolReplyIDsTruncated)
	require.Equal(t, 0, audit.UnansweredCallIDs)
}

// 审计只记录 id 与计数，绝不带出消息内容、函数名或 arguments。
func TestAnalyzeOpenAIToolHistoryNeverLeaksContent(t *testing.T) {
	body := []byte(`{"messages":[` +
		`{"role":"user","content":"SECRET_CONTENT_MARKER"},` +
		`{"role":"assistant","content":"SECRET_ASSISTANT_MARKER","tool_calls":[{"id":"call_visible","type":"function","function":{"name":"SECRET_NAME_MARKER","arguments":"SECRET_ARGS_MARKER"}}]},` +
		`{"role":"tool","tool_call_id":"call_visible","content":"SECRET_REPLY_MARKER"}]}`)

	audit := AnalyzeOpenAIToolHistory(body)
	serialized := marshalForAuditTest(t, audit)
	for _, marker := range []string{
		"SECRET_CONTENT_MARKER", "SECRET_ASSISTANT_MARKER",
		"SECRET_NAME_MARKER", "SECRET_ARGS_MARKER", "SECRET_REPLY_MARKER",
	} {
		require.NotContains(t, serialized, marker)
	}
	require.Contains(t, serialized, "call_visible")
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	digits := ""
	for n > 0 {
		digits = string(rune('0'+n%10)) + digits
		n /= 10
	}
	return digits
}

func marshalForAuditTest(t *testing.T, audit ToolHistoryAudit) string {
	t.Helper()
	data, err := rootcommon.Marshal(audit)
	require.NoError(t, err)
	return string(data)
}

// Ids and roles come from the request body verbatim; the audit must clip each
// recorded value so an oversized id cannot be persisted into logs.other near
// the request-body limit on every upstream 4xx.
func TestAnalyzeOpenAIToolHistoryTruncatesRecordedValues(t *testing.T) {
	longID := strings.Repeat("a", 4096)
	wideID := strings.Repeat("宽", 200) // 3 bytes per rune: the cap lands mid-rune
	body := []byte(`{"messages":[` +
		`{"role":"assistant","content":"","tool_calls":[` +
		`{"id":"` + longID + `","type":"function","function":{"name":"lookup","arguments":"{}"}},` +
		`{"id":"` + wideID + `","type":"function","function":{"name":"lookup","arguments":"{}"}}]},` +
		`{"role":"tool","tool_call_id":"` + longID + `","content":"ok"},` +
		`{"role":"tool","tool_call_id":"` + wideID + `","content":"ok"}]}`)

	audit := AnalyzeOpenAIToolHistory(body)
	require.Len(t, audit.AssistantCallIDs, 2)
	for _, id := range audit.AssistantCallIDs {
		require.LessOrEqual(t, len(id), toolHistoryAuditValueCap+len("..."))
		require.True(t, strings.HasSuffix(id, "..."))
		require.True(t, utf8.ValidString(id), "truncation must not split a UTF-8 rune")
	}
	require.Len(t, audit.ToolReplyIDs, 2)
	require.True(t, utf8.ValidString(audit.ToolReplyIDs[1]))

	payload, err := rootcommon.Marshal(audit)
	require.NoError(t, err)
	require.Less(t, len(payload), 4096, "the audit payload must stay far below the request body it describes")
}

// Short ids are recorded unchanged.
func TestAnalyzeOpenAIToolHistoryKeepsShortValues(t *testing.T) {
	body := []byte(`{"messages":[` +
		`{"role":"assistant","content":"","tool_calls":[{"id":"call_A","type":"function","function":{"name":"lookup","arguments":"{}"}}]},` +
		`{"role":"tool","tool_call_id":"call_A","content":"ok"}]}`)
	audit := AnalyzeOpenAIToolHistory(body)
	require.Equal(t, []string{"call_A"}, audit.AssistantCallIDs)
	require.Equal(t, []string{"call_A"}, audit.ToolReplyIDs)
}

// 体积超限的请求体不做分析：审计是诊断信息，不值得为它把内存按请求体
// 大小线性放大（gjson 展开数组与逐条字符串拷贝的常数倍放大）。
func TestAnalyzeOpenAIToolHistorySkipsOversizedBody(t *testing.T) {
	filler := strings.Repeat("x", toolHistoryAuditBodyLimit)
	body := []byte(`{"messages":[{"role":"user","content":"` + filler + `"}]}`)
	require.Greater(t, len(body), toolHistoryAuditBodyLimit)

	audit := AnalyzeOpenAIToolHistory(body)
	require.Equal(t, "body_too_large", audit.Skipped)
	require.False(t, audit.HasMessages)
	require.Empty(t, audit.RoleSequence)
}

// 消息条数超限时只记录总数与跳过原因，不逐条展开。
func TestAnalyzeOpenAIToolHistorySkipsTooManyMessages(t *testing.T) {
	count := toolHistoryAuditMessageLimit + 1
	messages := make([]string, 0, count)
	for i := 0; i < count; i++ {
		messages = append(messages, `{"role":"user","content":"hi"}`)
	}
	body := []byte(`{"messages":[` + strings.Join(messages, ",") + `]}`)

	audit := AnalyzeOpenAIToolHistory(body)
	require.Equal(t, "too_many_messages", audit.Skipped)
	require.True(t, audit.HasMessages)
	require.Equal(t, count, audit.MessageCount)
	require.Empty(t, audit.RoleSequence)
	require.Empty(t, audit.AssistantCallIDs)
}

// 恰好等于条数上限的消息仍完整分析。
func TestAnalyzeOpenAIToolHistoryAnalyzesAtMessageLimit(t *testing.T) {
	count := toolHistoryAuditMessageLimit
	messages := make([]string, 0, count)
	for i := 0; i < count; i++ {
		messages = append(messages, `{"role":"user","content":"hi"}`)
	}
	body := []byte(`{"messages":[` + strings.Join(messages, ",") + `]}`)

	audit := AnalyzeOpenAIToolHistory(body)
	require.Empty(t, audit.Skipped)
	require.Equal(t, count, audit.MessageCount)
	require.True(t, audit.RoleSequenceTruncated)
	require.Len(t, audit.RoleSequence, toolHistoryAuditListCap)
}

// gjson 不校验 UTF-8，请求体可直接携带非法字节。非法字节之后的合法内容
// 必须保留：整值退化为 "..." 会丢失全部诊断信息。
func TestTruncateAuditValueKeepsContentAfterInvalidBytes(t *testing.T) {
	value := "\xff" + strings.Repeat("a", 200)
	got := truncateAuditValue(value)
	require.True(t, utf8.ValidString(got))
	require.True(t, strings.HasPrefix(got, "?aa"))
	require.True(t, strings.HasSuffix(got, "..."))
	require.LessOrEqual(t, len(got), toolHistoryAuditValueCap+len("..."))

	// 非法字节以 "?" 占位，避免拼接后的值与真实 id 混淆；短值不加省略号。
	require.Equal(t, "a?b", truncateAuditValue("a\xffb"))

	// 合法的 U+FFFD 不是非法字节，必须原样保留。
	fffd := strings.Repeat("a", 10) + "\uFFFD" + strings.Repeat("b", 200)
	got = truncateAuditValue(fffd)
	require.Contains(t, got, "\uFFFD")
	require.True(t, utf8.ValidString(got))
}

// 单条 assistant 消息可以携带海量 tool_calls，绕过消息条数上限。遍历前
// 必须同样计数：超限只落跳过原因，不逐条物化。
func TestAnalyzeOpenAIToolHistorySkipsTooManyToolCalls(t *testing.T) {
	count := toolHistoryAuditToolCallLimit + 1
	calls := make([]string, 0, count)
	for i := 0; i < count; i++ {
		calls = append(calls, `{"id":"call_`+itoa(i)+`","type":"function","function":{"name":"f","arguments":"{}"}}`)
	}
	body := []byte(`{"messages":[{"role":"assistant","content":"","tool_calls":[` +
		strings.Join(calls, ",") + `]}]}`)

	audit := AnalyzeOpenAIToolHistory(body)
	require.Equal(t, "too_many_tool_calls", audit.Skipped)
	require.True(t, audit.HasMessages)
	require.Equal(t, 1, audit.MessageCount)
	require.Empty(t, audit.AssistantCallIDs)
	require.Empty(t, audit.RoleSequence)
}

// 恰好等于 tool_calls 上限的消息仍完整分析。
func TestAnalyzeOpenAIToolHistoryAnalyzesAtToolCallLimit(t *testing.T) {
	count := toolHistoryAuditToolCallLimit
	calls := make([]string, 0, count)
	for i := 0; i < count; i++ {
		calls = append(calls, `{"id":"call_`+itoa(i)+`","type":"function","function":{"name":"f","arguments":"{}"}}`)
	}
	body := []byte(`{"messages":[{"role":"assistant","content":"","tool_calls":[` +
		strings.Join(calls, ",") + `]}]}`)

	audit := AnalyzeOpenAIToolHistory(body)
	require.Empty(t, audit.Skipped)
	require.Equal(t, 1, audit.MessageCount)
	require.True(t, audit.AssistantCallIDsTruncated)
	require.Len(t, audit.AssistantCallIDs, toolHistoryAuditListCap)
}

// 单条上限可按消息重复：多条 assistant 各 1024 个调用在 4MiB 内仍可累积
// 数万次遍历（实测约 20MB 分配）。总调用数必须有独立上限。
func TestAnalyzeOpenAIToolHistorySkipsTooManyToolCallsInTotal(t *testing.T) {
	call := `{"id":"c","type":"function","function":{"name":"f","arguments":"{}"}}`
	joined := strings.TrimSuffix(strings.Repeat(call+",", toolHistoryAuditToolCallLimit), ",")
	var b strings.Builder
	b.WriteString(`{"messages":[`)
	messages := toolHistoryAuditTotalToolCallLimit/toolHistoryAuditToolCallLimit + 1
	for i := 0; i < messages; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(`{"role":"assistant","content":"","tool_calls":[` + joined + `]}`)
	}
	b.WriteString(`]}`)

	audit := AnalyzeOpenAIToolHistory([]byte(b.String()))
	require.Equal(t, "too_many_tool_calls", audit.Skipped)
	require.Equal(t, messages, audit.MessageCount)
	require.Empty(t, audit.AssistantCallIDs)
}

// 恰好等于总调用上限仍完整分析。
func TestAnalyzeOpenAIToolHistoryAnalyzesAtTotalToolCallLimit(t *testing.T) {
	call := `{"id":"c","type":"function","function":{"name":"f","arguments":"{}"}}`
	joined := strings.TrimSuffix(strings.Repeat(call+",", toolHistoryAuditToolCallLimit), ",")
	var b strings.Builder
	b.WriteString(`{"messages":[`)
	messages := toolHistoryAuditTotalToolCallLimit / toolHistoryAuditToolCallLimit
	for i := 0; i < messages; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(`{"role":"assistant","content":"","tool_calls":[` + joined + `]}`)
	}
	b.WriteString(`]}`)

	audit := AnalyzeOpenAIToolHistory([]byte(b.String()))
	require.Empty(t, audit.Skipped)
	require.Equal(t, messages, audit.MessageCount)
	require.True(t, audit.AssistantCallIDsTruncated)
}
