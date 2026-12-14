package common

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func repairMessages(t *testing.T, body string) (string, ToolHistoryRepairStats) {
	t.Helper()
	out, stats, _, err := RepairOpenAIToolHistory([]byte(body))
	require.NoError(t, err)
	return string(out), stats
}

func toolCall(id string) string {
	return `{"id":"` + id + `","type":"function","function":{"name":"lookup","arguments":"{}"}}`
}

func toolReply(id string) string {
	return `{"role":"tool","tool_call_id":"` + id + `","content":"ok"}`
}

// S1：完整批次保持零改动，raw 逐字节不变。
func TestRepairToolHistoryKeepsCompleteBatch(t *testing.T) {
	body := `{"model":"m","messages":[
		{"role":"user","content":"hi"},
		{"role":"assistant","content":"","tool_calls":[` + toolCall("A") + `]},
		` + toolReply("A") + `
	]}`
	out, stats, changed, err := RepairOpenAIToolHistory([]byte(body))
	require.NoError(t, err)
	require.False(t, changed)
	require.Equal(t, body, string(out))
	require.Equal(t, ToolHistoryRepairStatusUnchanged, stats.Status)
	require.Zero(t, stats.DroppedToolCalls)
}

// S2：未答复的调用被删除；没有可见内容与推理的 assistant 整条删除。
func TestRepairToolHistoryDropsUnansweredCallAndEmptyAssistant(t *testing.T) {
	body := `{"model":"m","messages":[
		{"role":"user","content":"hi"},
		{"role":"assistant","content":"","tool_calls":[` + toolCall("A") + `]},
		{"role":"user","content":"next"}
	]}`
	out, stats, changed, err := RepairOpenAIToolHistory([]byte(body))
	require.NoError(t, err)
	require.True(t, changed)
	require.JSONEq(t, `{"model":"m","messages":[
		{"role":"user","content":"hi"},
		{"role":"user","content":"next"}
	]}`, string(out))
	require.Equal(t, 1, stats.DroppedToolCalls)
	require.Equal(t, 1, stats.DroppedMessages)
}

// 失去全部调用的 assistant 若仍有可见内容或非空推理，保留消息并删除
// tool_calls 字段。
func TestRepairToolHistoryKeepsAssistantWithVisibleOrReasoningContent(t *testing.T) {
	body := `{"messages":[
		{"role":"assistant","content":"visible answer","tool_calls":[` + toolCall("A") + `]},
		{"role":"user","content":"next"}
	]}`
	out, stats, changed, err := RepairOpenAIToolHistory([]byte(body))
	require.NoError(t, err)
	require.True(t, changed)
	require.JSONEq(t, `{"messages":[
		{"role":"assistant","content":"visible answer"},
		{"role":"user","content":"next"}
	]}`, string(out))
	require.Equal(t, 1, stats.DroppedToolCalls)
	require.Zero(t, stats.DroppedMessages)

	reasoningBody := `{"messages":[
		{"role":"assistant","content":"","reasoning_content":"推理","tool_calls":[` + toolCall("A") + `]},
		{"role":"user","content":"next"}
	]}`
	out, stats, changed, err = RepairOpenAIToolHistory([]byte(reasoningBody))
	require.NoError(t, err)
	require.True(t, changed)
	require.JSONEq(t, `{"messages":[
		{"role":"assistant","content":"","reasoning_content":"推理"},
		{"role":"user","content":"next"}
	]}`, string(out))
	require.Zero(t, stats.DroppedMessages)
}

// 非空媒体内容数组不能因为"字符串为空"被整条删除。
func TestRepairToolHistoryKeepsAssistantWithMediaContent(t *testing.T) {
	body := `{"messages":[
		{"role":"assistant","content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA"}}],"tool_calls":[` + toolCall("A") + `]},
		{"role":"user","content":"next"}
	]}`
	out, stats, changed, err := RepairOpenAIToolHistory([]byte(body))
	require.NoError(t, err)
	require.True(t, changed)
	require.Contains(t, string(out), "image_url")
	require.NotContains(t, string(out), "tool_calls")
	require.Zero(t, stats.DroppedMessages)
}

// S3：只保留有紧邻回复的调用，未答复的删除。
func TestRepairToolHistoryKeepsOnlyAnsweredCalls(t *testing.T) {
	body := `{"messages":[
		{"role":"assistant","content":"","tool_calls":[` + toolCall("A") + `,` + toolCall("B") + `]},
		` + toolReply("A") + `
	]}`
	out, stats, changed, err := RepairOpenAIToolHistory([]byte(body))
	require.NoError(t, err)
	require.True(t, changed)
	require.Contains(t, string(out), `"id":"A"`)
	require.NotContains(t, string(out), `"id":"B"`)
	require.Equal(t, 1, stats.DroppedToolCalls)
	require.Zero(t, stats.DroppedToolMessages)
}

// S4：回复不在紧邻段内（被 user 隔开）时，调用与回复都被删除，user 保留。
func TestRepairToolHistoryDropsReplySeparatedByUser(t *testing.T) {
	body := `{"messages":[
		{"role":"user","content":"hi"},
		{"role":"assistant","content":"","tool_calls":[` + toolCall("A") + `]},
		{"role":"user","content":"interrupt"},
		` + toolReply("A") + `
	]}`
	out, stats, changed, err := RepairOpenAIToolHistory([]byte(body))
	require.NoError(t, err)
	require.True(t, changed)
	require.JSONEq(t, `{"messages":[
		{"role":"user","content":"hi"},
		{"role":"user","content":"interrupt"}
	]}`, string(out))
	require.Equal(t, 1, stats.DroppedToolCalls)
	require.Equal(t, 1, stats.DroppedToolMessages)
	require.Equal(t, 1, stats.DroppedMessages)
}

// S5：无前置调用的独立 tool 消息删除。
func TestRepairToolHistoryDropsStandaloneToolMessage(t *testing.T) {
	body := `{"messages":[
		{"role":"user","content":"hi"},
		` + toolReply("A") + `
	]}`
	out, stats, changed, err := RepairOpenAIToolHistory([]byte(body))
	require.NoError(t, err)
	require.True(t, changed)
	require.JSONEq(t, `{"messages":[{"role":"user","content":"hi"}]}`, string(out))
	require.Equal(t, 1, stats.DroppedToolMessages)
}

// S7：回复顺序无关，同批次回复可乱序。
func TestRepairToolHistoryAcceptsAnyReplyOrder(t *testing.T) {
	body := `{"messages":[
		{"role":"assistant","content":"","tool_calls":[` + toolCall("A") + `,` + toolCall("B") + `]},
		` + toolReply("B") + `,
		` + toolReply("A") + `
	]}`
	out, stats, changed, err := RepairOpenAIToolHistory([]byte(body))
	require.NoError(t, err)
	require.False(t, changed)
	require.Equal(t, body, string(out))
	require.Equal(t, ToolHistoryRepairStatusUnchanged, stats.Status)
}

// S8：同一 id 回复两次只保留第一条；不匹配 id 的回复删除。
func TestRepairToolHistoryKeepsFirstReplyOnly(t *testing.T) {
	body := `{"messages":[
		{"role":"assistant","content":"","tool_calls":[` + toolCall("A") + `]},
		{"role":"tool","tool_call_id":"A","content":"first"},
		{"role":"tool","tool_call_id":"A","content":"second"},
		{"role":"tool","tool_call_id":"B","content":"malformed"}
	]}`
	out, stats, changed, err := RepairOpenAIToolHistory([]byte(body))
	require.NoError(t, err)
	require.True(t, changed)
	require.Contains(t, string(out), "first")
	require.NotContains(t, string(out), "second")
	require.NotContains(t, string(out), `"tool_call_id":"B"`)
	require.Equal(t, 2, stats.DroppedToolMessages)
}

// 重复 call id：该 id 的全部调用整组丢弃并计数（歧义），回复随之删除。
func TestRepairToolHistoryDropsAmbiguousCallIDs(t *testing.T) {
	body := `{"messages":[
		{"role":"assistant","content":"","tool_calls":[` + toolCall("A") + `,` + toolCall("A") + `,` + toolCall("B") + `]},
		` + toolReply("A") + `,
		` + toolReply("B") + `
	]}`
	out, stats, changed, err := RepairOpenAIToolHistory([]byte(body))
	require.NoError(t, err)
	require.True(t, changed)
	require.NotContains(t, string(out), `"id":"A"`)
	require.Contains(t, string(out), `"id":"B"`)
	require.Equal(t, 1, stats.AmbiguousCallIDs)
	require.Equal(t, 2, stats.DroppedToolCalls)
	require.Equal(t, 1, stats.DroppedToolMessages)
}

// 空 / 空白 call id：丢弃该调用并计数，不报错；空 id 的回复同样删除。
func TestRepairToolHistoryDropsBlankCallIDsWithoutError(t *testing.T) {
	body := `{"messages":[
		{"role":"assistant","content":"answer","tool_calls":[{"id":"","type":"function","function":{"name":"f","arguments":"{}"}},{"id":"  ","type":"function","function":{"name":"f","arguments":"{}"}},` + toolCall("A") + `]},
		` + toolReply("A") + `
	]}`
	out, stats, changed, err := RepairOpenAIToolHistory([]byte(body))
	require.NoError(t, err)
	require.True(t, changed)
	require.Contains(t, string(out), `"id":"A"`)
	require.Equal(t, 2, stats.DroppedToolCalls)
	require.Zero(t, stats.AmbiguousCallIDs)
}

// 空列表 / null：只删除字段本身，消息保留（不能按"失去全部调用"整条删除）。
func TestRepairToolHistoryRemovesEmptyToolCallsField(t *testing.T) {
	for _, field := range []string{`[]`, `null`} {
		body := `{"messages":[{"role":"assistant","content":"","tool_calls":` + field + `}]}`
		out, stats, changed, err := RepairOpenAIToolHistory([]byte(body))
		require.NoError(t, err, field)
		require.True(t, changed, field)
		require.JSONEq(t, `{"messages":[{"role":"assistant","content":""}]}`, string(out), field)
		require.Zero(t, stats.DroppedMessages, field)
		require.Zero(t, stats.DroppedToolCalls, field)
	}
}

// 畸形调用结构必须显式报错，不能被当成"没有调用"。
func TestRepairToolHistoryRejectsMalformedToolCalls(t *testing.T) {
	cases := map[string]string{
		"object":       `{"id":"A"}`,
		"string":       `"A"`,
		"null element": `[null]`,
		"non-object":   `["A"]`,
		"missing id":   `[{"type":"function"}]`,
		"numeric id":   `[{"id":7,"type":"function"}]`,
	}
	for name, field := range cases {
		body := `{"messages":[{"role":"assistant","tool_calls":` + field + `}]}`
		_, _, _, err := RepairOpenAIToolHistory([]byte(body))
		require.Error(t, err, name)
	}
}

// 合法输入零改动：无工具字段的消息、legacy function_call 都不触碰。
func TestRepairToolHistoryLeavesNonToolHistoryAlone(t *testing.T) {
	body := `{"model":"m","messages":[
		{"role":"user","content":"hi"},
		{"role":"assistant","function_call":{"name":"f","arguments":"{}"},"content":"x"},
		{"role":"function","name":"f","content":"ok"}
	]}`
	out, stats, changed, err := RepairOpenAIToolHistory([]byte(body))
	require.NoError(t, err)
	require.False(t, changed)
	require.Equal(t, body, string(out))
	require.Equal(t, ToolHistoryRepairStatusUnchanged, stats.Status)
}

// 幸存 call 的扩展字段与原始参数文本必须原样保留。
func TestRepairToolHistoryPreservesSurvivingCallExtensionFields(t *testing.T) {
	extended := `{"id":"A","type":"function","x_extra":{"k":"v"},"function":{"name":"lookup","arguments":" {\"a\" : 1} "}}`
	body := `{"messages":[
		{"role":"assistant","content":"","tool_calls":[` + extended + `,` + toolCall("B") + `]},
		` + toolReply("A") + `
	]}`
	out, stats, changed, err := RepairOpenAIToolHistory([]byte(body))
	require.NoError(t, err)
	require.True(t, changed)
	require.Contains(t, string(out), `"x_extra":{"k":"v"}`)
	require.Contains(t, string(out), `"arguments":" {\"a\" : 1} "`)
	require.Equal(t, 1, stats.DroppedToolCalls)
}

// 幂等：对修复结果再跑一次必须零改动；原输入不被修改。
func TestRepairToolHistoryIsIdempotentAndDoesNotMutateInput(t *testing.T) {
	body := `{"messages":[
		{"role":"assistant","content":"","tool_calls":[` + toolCall("A") + `,` + toolCall("B") + `]},
		` + toolReply("A") + `,
		` + toolReply("B") + `
	]}`
	input := []byte(body)
	_, stats, changed, err := RepairOpenAIToolHistory(input)
	require.NoError(t, err)
	require.False(t, changed, "完整历史不应有改动")
	require.Equal(t, body, string(input), "输入切片不得被修改")
	require.Equal(t, ToolHistoryRepairStatusUnchanged, stats.Status)

	broken := `{"messages":[
		{"role":"assistant","content":"","tool_calls":[` + toolCall("A") + `]},
		{"role":"user","content":"next"}
	]}`
	input2 := []byte(broken)
	out1, _, changed1, err := RepairOpenAIToolHistory(input2)
	require.NoError(t, err)
	require.True(t, changed1)
	require.Equal(t, broken, string(input2))
	out2, stats2, changed2, err := RepairOpenAIToolHistory(out1)
	require.NoError(t, err)
	require.False(t, changed2)
	require.Equal(t, string(out1), string(out2))
	require.Equal(t, ToolHistoryRepairStatusUnchanged, stats2.Status)
}

// 清理后 messages 为空必须报错，不能发出空历史。
func TestRepairToolHistoryRejectsEmptyResult(t *testing.T) {
	body := `{"messages":[` + toolReply("A") + `]}`
	_, _, _, err := RepairOpenAIToolHistory([]byte(body))
	require.ErrorIs(t, err, ErrToolHistoryRepairEmptyHistory)
}

// 形状判定：OpenAI 逻辑消息带 tool 字段才处理；Claude 原生块不算命中。
func TestHasOpenAIToolHistoryMarkers(t *testing.T) {
	require.True(t, HasOpenAIToolHistoryMarkers([]byte(`{"messages":[{"role":"assistant","tool_calls":[]}]}`)))
	require.True(t, HasOpenAIToolHistoryMarkers([]byte(`{"messages":[{"role":"tool","tool_call_id":"A"}]}`)))
	require.False(t, HasOpenAIToolHistoryMarkers([]byte(`{"messages":[{"role":"user","content":"hi"}]}`)))
	require.False(t, HasOpenAIToolHistoryMarkers([]byte(`{"system":"s","messages":[{"role":"assistant","content":[{"type":"tool_use","id":"A","name":"f","input":{}}]}]}`)))
	require.False(t, HasOpenAIToolHistoryMarkers([]byte(`not-json`)))
	require.True(t, LooksLikeClaudeMessagesBody([]byte(`{"system":"s","messages":[]}`)))
	require.True(t, LooksLikeClaudeMessagesBody([]byte(`{"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"A","content":"x"}]}]}`)))
	require.False(t, LooksLikeClaudeMessagesBody([]byte(`{"messages":[{"role":"assistant","tool_calls":[]}]}`)))
}

// 连续 assistant 与混入其他角色：批次边界以原始相邻关系为准，删除中间消息
// 不能让回复跨过原始边界被重新认领。
func TestRepairToolHistoryRespectsOriginalBatchBoundaries(t *testing.T) {
	body := `{"messages":[
		{"role":"assistant","content":"first","tool_calls":[` + toolCall("A") + `]},
		{"role":"assistant","content":"second","tool_calls":[` + toolCall("B") + `]},
		` + toolReply("A") + `,
		` + toolReply("B") + `
	]}`
	out, stats, changed, err := RepairOpenAIToolHistory([]byte(body))
	require.NoError(t, err)
	require.True(t, changed)
	require.NotContains(t, string(out), `"id":"A"`)
	require.Contains(t, string(out), `"id":"B"`)
	require.Contains(t, string(out), "first")
	require.Equal(t, 1, stats.DroppedToolCalls)
	require.Equal(t, 1, stats.DroppedToolMessages)
}

// ScanOutboundToolMarkers 必须在一次遍历内得出与两个旧函数逐位一致的标记，
// 供审计挂载路径合并扫描；needClaudeBit=false 时不得触碰 content 块。
func TestScanOutboundToolMarkersMatchesLegacy(t *testing.T) {
	bodies := []string{
		// OpenAI 消息级工具字段
		`{"messages":[{"role":"assistant","tool_calls":[]}]}`,
		`{"messages":[{"role":"tool","tool_call_id":"A"}]}`,
		`{"messages":[{"role":"assistant","tool_calls":null}]}`,
		`{"messages":[{"role":"tool","tool_call_id":""}]}`,
		`{"messages":[{"role":"user","content":"hi"},{"role":"assistant","tool_calls":[{"id":"A"}]}]}`,
		// Claude 形状：顶层 system 或 content 块类型
		`{"system":"s","messages":[]}`,
		`{"system":null,"messages":[]}`,
		`{"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"A","content":"x"}]}]}`,
		`{"messages":[{"role":"assistant","content":[{"type":"thinking","thinking":"t"},{"type":"text","text":"x"}]}]}`,
		`{"messages":[{"role":"assistant","content":[{"type":"redacted_thinking"}]}]}`,
		`{"messages":[{"role":"assistant","content":[{"type":"tool_use","id":"A","name":"f","input":{}}]}]}`,
		// 无标记
		`{"messages":[{"role":"user","content":"hi"}]}`,
		`{"messages":[{"role":"assistant","content":"plain string"}]}`,
		`{"messages":[]}`,
		`{"system":"s"}`,
		// 非对象/非数组边界
		`{"messages":"not-an-array"}`,
		`{"messages":[null,1,"str",{"role":"user"}]}`,
		`{"messages":[{"content":[{"type":"text"}]}]}`,
		`not-json`,
		``,
		// 两个标记同时出现
		`{"system":"s","messages":[{"role":"assistant","tool_calls":[]},{"role":"user","content":[{"type":"tool_result"}]}]}`,
	}
	for _, body := range bodies {
		wantOpenAI := HasOpenAIToolHistoryMarkers([]byte(body))
		wantClaude := LooksLikeClaudeMessagesBody([]byte(body))

		gotOpenAI, gotClaude := ScanOutboundToolMarkers([]byte(body), true)
		require.Equal(t, wantOpenAI, gotOpenAI, "openAIMarkers body=%s", body)
		// claudeLike 只在 openAIMarkers 未命中时计算：命中后扫描提前退出
		// （mount 不使用该位），旧实现的提前返回也不会调用 Claude 判定。
		if !wantOpenAI {
			require.Equal(t, wantClaude, gotClaude, "claudeLike body=%s", body)
		}

		gotOpenAILite, gotClaudeLite := ScanOutboundToolMarkers([]byte(body), false)
		require.Equal(t, wantOpenAI, gotOpenAILite, "openAIMarkers(lite) body=%s", body)
		require.False(t, gotClaudeLite, "needClaudeBit=false 时 claude 位必须恒 false body=%s", body)
	}
}

func benchToolMarkerBody() []byte {
	var sb strings.Builder
	// 无 system 的纯普通 body：repair 开启时旧实现必须完整扫两遍
	// （HasOpenAIToolHistoryMarkers 全扫 + LooksLikeClaudeMessagesBody
	// 对每条消息的 content 块再全扫），合并版只扫一遍。带 system 的
	// 形状会让 Claude 判定 O(1) 短路，测不出单遍收益。
	sb.WriteString(`{"messages":[`)
	for i := 0; i < 2000; i++ {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString(`{"role":"user","content":[{"type":"text","text":"`)
		sb.WriteString(strings.Repeat("中", 30))
		sb.WriteString(`"}]}`)
	}
	sb.WriteString(`]}`)
	return []byte(sb.String())
}

func BenchmarkScanOutboundToolMarkersLegacy(b *testing.B) {
	body := benchToolMarkerBody()
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if HasOpenAIToolHistoryMarkers(body) {
			b.Fatal("unexpected markers")
		}
		if LooksLikeClaudeMessagesBody(body) {
			b.Fatal("unexpected claude shape")
		}
	}
}

func BenchmarkScanOutboundToolMarkersMerged(b *testing.B) {
	body := benchToolMarkerBody()
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		openAI, claude := ScanOutboundToolMarkers(body, true)
		if openAI || claude {
			b.Fatal("unexpected result")
		}
	}
}
