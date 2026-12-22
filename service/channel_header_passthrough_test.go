package service

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/require"
)

func codexPassthroughStrategy() *dto.HeaderProfileStrategy {
	return &dto.HeaderProfileStrategy{
		Enabled:            true,
		Mode:               dto.HeaderProfileModeFixed,
		SelectedProfileIDs: []string{"codex-cli"},
	}
}

func passthroughParamOverride(operations ...map[string]interface{}) map[string]interface{} {
	return map[string]interface{}{"operations": operations}
}

func mustParseOperations(t *testing.T, raw map[string]interface{}) []relaycommon.ParamOperation {
	t.Helper()
	ops, ok := relaycommon.ParseParamOperations(raw)
	require.True(t, ok, "operations must parse")
	return ops
}

func operationNames(t *testing.T, ops []relaycommon.ParamOperation, index int) []string {
	t.Helper()
	names, err := relaycommon.ParseHeaderPassThroughNames(ops[index].Value)
	require.NoError(t, err)
	return names
}

// 预设清单保留原始大小写，运行时解析出的头名统一小写，比较时按小写对齐。
func lowerAll(names []string) []string {
	out := make([]string, len(names))
	for i, name := range names {
		out[i] = strings.ToLower(name)
	}
	return out
}

// 存量判据只看无条件操作：带 conditions 的 pass_headers 在条件不满足时根本不会
// 执行，把它当成"该渠道已经在透传"会让不匹配条件的请求也收到整份预设动态头。
func TestHasUnconditionalPassthroughConfigExcludesConditionalOps(t *testing.T) {
	conditional := passthroughParamOverride(map[string]interface{}{
		"mode":       "pass_headers",
		"value":      []interface{}{"X-Codex-Window-Id"},
		"conditions": []interface{}{map[string]interface{}{"path": "metadata.user_fields.send_identity", "mode": "equals", "value": "true"}},
	})
	require.False(t, HasUnconditionalPassthroughConfig(codexPassthroughStrategy(), conditional))

	unconditionalManual := passthroughParamOverride(map[string]interface{}{
		"mode":  "pass_headers",
		"value": []interface{}{"X-Codex-Window-Id"},
	})
	require.True(t, HasUnconditionalPassthroughConfig(codexPassthroughStrategy(), unconditionalManual))
}

// 只手写业务自定义头不构成"已有透传配置"，否则新建渠道会被判成存量。
func TestHasUnconditionalPassthroughConfigRequiresCodexDynamicHeader(t *testing.T) {
	customOnly := passthroughParamOverride(map[string]interface{}{
		"mode":  "pass_headers",
		"value": []interface{}{"X-Custom-Trace"},
	})
	require.False(t, HasUnconditionalPassthroughConfig(codexPassthroughStrategy(), customOnly))

	templateSourced := passthroughParamOverride(map[string]interface{}{
		"mode":   "pass_headers",
		"source": "template",
		"value":  []interface{}{"Thread-Id"},
	})
	require.True(t, HasUnconditionalPassthroughConfig(codexPassthroughStrategy(), templateSourced))
}

// 非 Codex 模板不受本机制约束：没有选中 Codex 模板时一律不注入。
func TestHasUnconditionalPassthroughConfigIgnoresNonCodexStrategy(t *testing.T) {
	strategy := &dto.HeaderProfileStrategy{Enabled: true, SelectedProfileIDs: []string{"claude-code"}}
	unconditional := passthroughParamOverride(map[string]interface{}{
		"mode":  "pass_headers",
		"value": []interface{}{"X-Claude-Code-Session-Id"},
	})
	require.False(t, HasUnconditionalPassthroughConfig(strategy, unconditional))
	require.False(t, StrategyHasCodexProfile(strategy))
	require.False(t, ShouldInjectCodexPassthrough(strategy, true))
}

// 注入必须"先摘除旧模板操作，再追加当前预设"，且模板操作排在最前——旧前端
// 只并入第一条无条件操作，顺序决定回滚时旧清单被写进哪一条。
func TestBuildEffectiveParamOverrideStripsTemplateThenAppendsPreset(t *testing.T) {
	base := passthroughParamOverride(
		map[string]interface{}{"mode": "pass_headers", "source": "template", "value": []interface{}{"Thread-Id"}},
		map[string]interface{}{"mode": "pass_headers", "value": []interface{}{"X-Custom-Trace"}, "keep_origin": true},
	)

	effective := BuildEffectiveParamOverride(codexPassthroughStrategy(), true, base)
	ops := mustParseOperations(t, effective)

	require.Len(t, ops, 2)
	require.True(t, ops[0].IsTemplateSourced(), "template 操作必须排在最前")
	require.Equal(t, lowerAll(CodexPassthroughPresetHeaders("codex-cli")), operationNames(t, ops, 0))
	require.Equal(t, []string{"x-custom-trace"}, operationNames(t, ops, 1))
	require.Equal(t, relaycommon.ParamOperationSourceManual, ops[1].EffectiveSource())
	require.True(t, ops[1].KeepOrigin, "非来源字段必须原样保留")
}

func TestBuildEffectiveParamOverrideWithoutInjectionDropsTemplateOnly(t *testing.T) {
	base := passthroughParamOverride(
		map[string]interface{}{"mode": "pass_headers", "source": "template", "value": []interface{}{"Thread-Id"}},
		map[string]interface{}{"mode": "pass_headers", "value": []interface{}{"X-Custom-Trace"}},
	)

	effective := BuildEffectiveParamOverride(codexPassthroughStrategy(), false, base)
	ops := mustParseOperations(t, effective)

	require.Len(t, ops, 1)
	require.Equal(t, []string{"x-custom-trace"}, operationNames(t, ops, 0))
	require.False(t, ops[0].IsTemplateSourced())
}

// 同一份入参重复应用必须得到同样结果：选渠预检与出站构建会对同一请求各算一次。
func TestBuildEffectiveParamOverrideIsIdempotent(t *testing.T) {
	base := passthroughParamOverride(map[string]interface{}{
		"mode":  "pass_headers",
		"value": []interface{}{"X-Custom-Trace"},
	})
	strategy := codexPassthroughStrategy()

	once := BuildEffectiveParamOverride(strategy, true, base)
	twice := BuildEffectiveParamOverride(strategy, true, once)

	onceJSON, err := common.Marshal(once)
	require.NoError(t, err)
	twiceJSON, err := common.Marshal(twice)
	require.NoError(t, err)
	require.Equal(t, string(onceJSON), string(twiceJSON))
	require.Len(t, mustParseOperations(t, twice), 2, "重复应用不得再追加一条模板操作")
}

// 非 pass_headers 的操作必须原样保留且保持相对顺序。
func TestBuildEffectiveParamOverrideKeepsOtherOperations(t *testing.T) {
	base := passthroughParamOverride(
		map[string]interface{}{"mode": "prune_objects", "path": "tools", "value": map[string]interface{}{"type": "image_generation"}},
		map[string]interface{}{"mode": "pass_headers", "source": "template", "value": []interface{}{"Thread-Id"}},
		map[string]interface{}{"mode": "set_header", "path": "X-Trace", "value": "1"},
	)

	effective := BuildEffectiveParamOverride(codexPassthroughStrategy(), true, base)
	ops := mustParseOperations(t, effective)

	require.Len(t, ops, 3)
	require.Equal(t, "pass_headers", ops[0].Mode)
	require.True(t, ops[0].IsTemplateSourced(), "模板操作整体排在最前：旧前端只并入第一条无条件 pass_headers")
	require.Equal(t, "prune_objects", ops[1].Mode)
	require.Equal(t, "set_header", ops[2].Mode)
}

// 库里 pass_headers 的 value 有多种合法写法，判定必须与现有解析器同口径，
// 否则遇到没覆盖的形态会漏摘除或误归类。
func TestPresetMatchingCoversAllValueShapes(t *testing.T) {
	shapes := []interface{}{
		"Thread-Id,X-Codex-Window-Id",
		`["Thread-Id","X-Codex-Window-Id"]`,
		`{"headers":["Thread-Id","X-Codex-Window-Id"]}`,
		`{"names":["Thread-Id","X-Codex-Window-Id"]}`,
		`{"header":["Thread-Id","X-Codex-Window-Id"]}`,
		[]interface{}{"Thread-Id", "X-Codex-Window-Id"},
		[]string{"Thread-Id", "X-Codex-Window-Id"},
	}
	for _, value := range shapes {
		raw := passthroughParamOverride(map[string]interface{}{"mode": "pass_headers", "value": value})
		require.True(t, HasUnconditionalPassthroughConfig(codexPassthroughStrategy(), raw), "shape %#v", value)
	}
}

// 通配条目按字面归属：X-Codex-* 本身就是预设的一项，因此算 Codex 动态头；
// 管理员手写的其它通配不在预设集合内，不构成存量透传配置。运行时也不得
// 擅自删改 manual 操作的内容——那是拆分迁移的职责。
func TestWildcardHeaderAssignedByLiteralMembership(t *testing.T) {
	require.Contains(t, CodexPassthroughPresetHeaders("codex-cli"), "X-Codex-*")

	customWildcard := passthroughParamOverride(map[string]interface{}{
		"mode":  "pass_headers",
		"value": []interface{}{"X-Custom-*"},
	})
	require.False(t, HasUnconditionalPassthroughConfig(codexPassthroughStrategy(), customWildcard))

	mixed := passthroughParamOverride(map[string]interface{}{
		"mode":  "pass_headers",
		"value": []interface{}{"X-Custom-Trace", "X-Codex-Turn-Metadata"},
	})
	effective := BuildEffectiveParamOverride(codexPassthroughStrategy(), false, mixed)
	ops := mustParseOperations(t, effective)

	require.Len(t, ops, 1)
	// 运行时解析出的头名统一小写：头名大小写不敏感，落库前再统一可以避免
	// 同一头名出现两种写法。
	require.Equal(t, []string{"x-custom-trace", "x-codex-turn-metadata"}, operationNames(t, ops, 0))
}

// 三档模式的注入口径：passthrough 恒注入，none 恒不注入，auto 取决于存量配置。
func TestShouldInjectCodexPassthroughByMode(t *testing.T) {
	withMode := func(mode dto.HeaderProfilePassthroughMode) *dto.HeaderProfileStrategy {
		strategy := codexPassthroughStrategy()
		strategy.PassthroughMode = mode
		return strategy
	}

	require.False(t, ShouldInjectCodexPassthrough(withMode(dto.HeaderProfilePassthroughModeNone), true))
	require.False(t, ShouldInjectCodexPassthrough(withMode(dto.HeaderProfilePassthroughModeNone), false))
	require.True(t, ShouldInjectCodexPassthrough(withMode(dto.HeaderProfilePassthroughModePassthrough), false))
	require.True(t, ShouldInjectCodexPassthrough(withMode(dto.HeaderProfilePassthroughModeAuto), true))
	require.False(t, ShouldInjectCodexPassthrough(withMode(dto.HeaderProfilePassthroughModeAuto), false))
	// 缺省即 auto：存量渠道行为不能因为升级而改变
	require.True(t, ShouldInjectCodexPassthrough(codexPassthroughStrategy(), true))
	require.False(t, ShouldInjectCodexPassthrough(codexPassthroughStrategy(), false))
}

// 完整性检查的覆盖集合 = 当前预设 ∪ 无条件 manual 清单，大小写不敏感去重。
func TestCodexDynamicHeaderNamesCoveredUnionsPresetAndManual(t *testing.T) {
	base := passthroughParamOverride(map[string]interface{}{
		"mode":  "pass_headers",
		"value": []interface{}{"X-Custom-Trace", "x-codex-window-id"},
	})
	effective := BuildEffectiveParamOverride(codexPassthroughStrategy(), true, base)

	covered := CodexDynamicHeaderNamesCovered(codexPassthroughStrategy(), effective)
	for _, name := range operation_setting.CodexCliPassThroughHeaders {
		require.Contains(t, covered, strings.ToLower(name))
	}
	require.Contains(t, covered, "x-custom-trace")
}

// 头名归属拆分是迁移与 affinity 归类的唯一口径：预设内的头归 template，
// 其余留在 manual，且保留原始拼写与顺序——拆分只判归属，绝不改写头名。
func TestSplitPresetHeaderNamesKeepsOriginalSpellingAndOrder(t *testing.T) {
	templateNames, manualNames := SplitPresetHeaderNames([]string{
		"X-Custom-Trace", "x-codex-window-id", "Thread-Id", "X-Codex-Turn-State",
	})
	require.Equal(t, []string{"x-codex-window-id", "Thread-Id", "X-Codex-Turn-State"}, templateNames)
	require.Equal(t, []string{"X-Custom-Trace"}, manualNames)
}

// 通配条目按字面归属、不展开：X-Codex-* 是预设的一项，X-Custom-* 不是。
func TestSplitPresetHeaderNamesMatchesWildcardsLiterally(t *testing.T) {
	templateNames, manualNames := SplitPresetHeaderNames([]string{"X-Codex-*", "X-Custom-*"})
	require.Equal(t, []string{"X-Codex-*"}, templateNames)
	require.Equal(t, []string{"X-Custom-*"}, manualNames)
}

// 归属集合只取 Codex 两份预设：别的 profile 预设里的头名不得被 Codex 抢走，
// 否则迁移会把非 Codex 渠道的头标成 template，而运行期永远不为它摘除。
func TestCodexPresetHeaderNamesExcludesOtherProfilePresets(t *testing.T) {
	preset := CodexPresetHeaderNames()
	for _, name := range operation_setting.ClaudeCliPassThroughHeaders {
		require.NotContains(t, preset, strings.ToLower(name), "非 Codex 预设的头名不得进入归属集合")
	}
	require.Contains(t, preset, "x-codex-window-id")
}

// 非 Codex profile 的渠道（复刻生产渠道 160：claude-code + 整份 Codex 清单）
// 必须完全不受本机制影响：不摘除、不追加、不判存量。
func TestNonCodexProfileChannelIsLeftUntouched(t *testing.T) {
	strategy := &dto.HeaderProfileStrategy{
		Enabled:            true,
		SelectedProfileIDs: []string{"claude-code@latest"},
	}
	base := passthroughParamOverride(map[string]interface{}{
		"mode":  "pass_headers",
		"value": []interface{}{"Originator", "Thread-Id", "X-Codex-Window-Id"},
	})

	require.False(t, HasUnconditionalPassthroughConfig(strategy, base))
	require.False(t, ShouldInjectCodexPassthrough(strategy, true))

	withTemplateMark := passthroughParamOverride(map[string]interface{}{
		"mode":   "pass_headers",
		"source": "template",
		"value":  []interface{}{"Thread-Id"},
	})
	require.Equal(t, withTemplateMark, BuildEffectiveParamOverride(strategy, true, withTemplateMark),
		"非 Codex 渠道的 param_override 必须原样返回")
	require.Equal(t, withTemplateMark, BuildEffectiveParamOverride(strategy, false, withTemplateMark))
}

// 没有任何 operations 的 Codex 渠道（GetParamOverride 返回空 map）在
// passthrough 档也必须注入当前预设；不注入的档位原样返回，避免凭空多出空数组键。
func TestBuildEffectiveParamOverrideInjectsWhenNoStoredOperations(t *testing.T) {
	empty := map[string]interface{}{}
	injected := BuildEffectiveParamOverride(codexPassthroughStrategy(), true, empty)
	ops := mustParseOperations(t, injected)
	require.Len(t, ops, 1)
	require.True(t, ops[0].IsTemplateSourced())
	require.Equal(t, lowerAll(CodexPassthroughPresetHeaders("codex-cli")), operationNames(t, ops, 0))

	untouched := BuildEffectiveParamOverride(codexPassthroughStrategy(), false, empty)
	require.Len(t, untouched, 0, "不注入时不得凭空写入 operations 键")
}

// operations 形态非法时原样返回，交由既有解析失败路径处理，不静默改写。
func TestBuildEffectiveParamOverrideLeavesMalformedOperationsUntouched(t *testing.T) {
	malformed := map[string]interface{}{"operations": "not-a-list"}
	require.Equal(t, malformed, BuildEffectiveParamOverride(codexPassthroughStrategy(), true, malformed))
}

// 条件型操作不参与模式控制（spec §5.10）：管理员给一条 template 操作加了 conditions，
// 意图是"命中条件时才透传"。按整条无条件摘除会让条件失效——none 档下整条消失，
// passthrough 档下被无条件预设替换，等于把有条件透传放宽成恒透传。
func TestBuildEffectiveParamOverrideKeepsConditionalTemplateOperation(t *testing.T) {
	conditional := map[string]interface{}{
		"mode":       "pass_headers",
		"source":     "template",
		"value":      []interface{}{"Thread-Id"},
		"conditions": []interface{}{map[string]interface{}{"path": "model", "mode": "prefix", "value": "gpt-5"}},
	}

	for _, injectPreset := range []bool{true, false} {
		effective := BuildEffectiveParamOverride(codexPassthroughStrategy(), injectPreset, passthroughParamOverride(conditional))
		ops := mustParseOperations(t, effective)

		var kept bool
		for index := range ops {
			if len(ops[index].Conditions) == 0 {
				continue
			}
			kept = true
			require.Truef(t, ops[index].IsTemplateSourced(), "inject=%v: 条件型 template 操作的标记必须保留", injectPreset)
			require.Equalf(t, []string{"thread-id"}, operationNames(t, ops, index), "inject=%v", injectPreset)
		}
		require.Truef(t, kept, "inject=%v: 条件型操作不得被模式摘除", injectPreset)

		if injectPreset {
			require.Len(t, ops, 2, "注入档应另外补一条无条件预设")
			require.True(t, ops[0].IsTemplateSourced())
			require.Empty(t, ops[0].Conditions)
		} else {
			require.Len(t, ops, 1, "不注入档只应保留原来的条件操作")
		}
	}
}
