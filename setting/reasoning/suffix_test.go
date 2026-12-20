package reasoning

import (
	"testing"

	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/stretchr/testify/require"
)

func TestParseDeepSeekV4ThinkingSuffixUsesModelSpecificEfforts(t *testing.T) {
	tests := []struct {
		name      string
		model     string
		baseModel string
		thinking  string
		effort    string
	}{
		{name: "flash medium maps to high", model: "deepseek-v4-flash-medium", baseModel: "deepseek-v4-flash", thinking: "enabled", effort: "high"},
		{name: "flash max", model: "deepseek-v4-flash-max", baseModel: "deepseek-v4-flash", thinking: "enabled", effort: "max"},
		{name: "flash none", model: "deepseek-v4-flash-none", baseModel: "deepseek-v4-flash", thinking: "disabled"},
		{name: "pro medium maps to high", model: "deepseek-v4-pro-medium", baseModel: "deepseek-v4-pro", thinking: "enabled", effort: "high"},
		{name: "pro max", model: "deepseek-v4-pro-max", baseModel: "deepseek-v4-pro", thinking: "enabled", effort: "max"},
		{name: "vision flash max", model: "deepseek-v4-flash-vision-exp-max", baseModel: "deepseek-v4-flash-vision-exp", thinking: "enabled", effort: "max"},
		{name: "new flash low", model: "deepseek-flash-low", baseModel: "deepseek-flash", thinking: "enabled", effort: "low"},
		{name: "new flash none", model: "deepseek-flash-none", baseModel: "deepseek-flash", thinking: "disabled"},
		{name: "new flash medium maps to high", model: "deepseek-flash-medium", baseModel: "deepseek-flash", thinking: "enabled", effort: "high"},
		{name: "new flash ultra maps to max", model: "deepseek-flash-ultra", baseModel: "deepseek-flash", thinking: "enabled", effort: "max"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			baseModel, thinking, effort, ok := ParseDeepSeekV4ThinkingSuffix(tt.model)
			if !ok {
				t.Fatalf("ParseDeepSeekV4ThinkingSuffix(%q) returned ok=false", tt.model)
			}
			if baseModel != tt.baseModel || thinking != tt.thinking || effort != tt.effort {
				t.Fatalf("ParseDeepSeekV4ThinkingSuffix(%q) = (%q, %q, %q), want (%q, %q, %q)", tt.model, baseModel, thinking, effort, tt.baseModel, tt.thinking, tt.effort)
			}
		})
	}
}

func TestParseOpenAIReasoningEffortFromModelSuffixHonorsEffortTailEscapeHatch(t *testing.T) {
	settings := model_setting.GetGlobalSettings()
	original := append([]string(nil), settings.EffortTailModelIDs...)
	t.Cleanup(func() { settings.EffortTailModelIDs = original })
	settings.EffortTailModelIDs = append([]string(nil), original...)
	settings.EffortTailModelIDs = append(settings.EffortTailModelIDs, "gpt-5.5-high")

	effort, baseModel := ParseOpenAIReasoningEffortFromModelSuffix("gpt-5.5-high")
	require.Equal(t, "", effort)
	require.Equal(t, "gpt-5.5-high", baseModel)

	// 未登记进逃生舱的模型名仍按后缀解析。
	effort, baseModel = ParseOpenAIReasoningEffortFromModelSuffix("gpt-5.6-high")
	require.Equal(t, "high", effort)
	require.Equal(t, "gpt-5.6", baseModel)
}

// 思考等级黑名单（global.thinking_model_blacklist）登记的模型名必须同时豁免
// 等级尾缀解析：宿主填充器路径（relay/helper.ApplyReasoningModelSuffix）在
// 解析前先查黑名单、命中就保留完整模型名；等级尾缀解析走的是另一个入口，
// 若不查同一份黑名单，同一个模型名在两条路径上仍是两套答案——上游只认完整
// 名字时，适配器裁出的基础名会 404。上游在两个 OpenAI 适配器落点都按
// ShouldPreserveThinkingSuffix 置空 effort，口径与本条一致。
func TestParseOpenAIReasoningEffortFromModelSuffixHonorsThinkingBlacklist(t *testing.T) {
	settings := model_setting.GetGlobalSettings()
	original := append([]string(nil), settings.ThinkingModelBlacklist...)
	t.Cleanup(func() { settings.ThinkingModelBlacklist = original })
	settings.ThinkingModelBlacklist = append([]string(nil), original...)
	settings.ThinkingModelBlacklist = append(settings.ThinkingModelBlacklist, "gpt-5.1-high")

	effort, baseModel := ParseOpenAIReasoningEffortFromModelSuffix("gpt-5.1-high")
	require.Equal(t, "", effort)
	require.Equal(t, "gpt-5.1-high", baseModel)

	// 未登记进黑名单的模型名仍按后缀解析。
	effort, baseModel = ParseOpenAIReasoningEffortFromModelSuffix("gpt-5.6-high")
	require.Equal(t, "high", effort)
	require.Equal(t, "gpt-5.6", baseModel)
}

// ParseLegacyModelSuffix 的默认分支（OpenAI 家族）必须与宿主入口
// ParseOpenAIReasoningEffortFromModelSuffix 同一口径：黑名单登记的模型名
// 不得被当作「基础名 + 等级后缀」拆开。上游的 ParseLegacyModelSuffix 调的就是
// 宿主包装函数；宿主此前直连 kit 解析器、绕开了黑名单判定。
func TestParseLegacyModelSuffixHonorsThinkingBlacklist(t *testing.T) {
	settings := model_setting.GetGlobalSettings()
	original := append([]string(nil), settings.ThinkingModelBlacklist...)
	t.Cleanup(func() { settings.ThinkingModelBlacklist = original })
	settings.ThinkingModelBlacklist = append([]string(nil), original...)
	settings.ThinkingModelBlacklist = append(settings.ThinkingModelBlacklist, "gpt-5.1-high")

	base, _, found, err := ParseLegacyModelSuffix("gpt-5.1-high", false, false)
	require.NoError(t, err)
	require.False(t, found, "黑名单登记的模型名不得被解析成基础名加等级后缀")
	require.Equal(t, "gpt-5.1-high", base, "未命中解析时模型名保持原样")

	// 对照：未登记进黑名单的同形状模型仍按旧别名解析。
	base, _, found, err = ParseLegacyModelSuffix("gpt-5.6-high", false, false)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "gpt-5.6", base)
}

// 带命名空间前缀的同一个模型（如 openai/gpt-5.1-high）在两条路径上必须是同一
// 答案：填充器经 ParseLegacyModelSuffix 拆命名空间后按裸名查黑名单（本用例），
// OpenAI chat/responses 适配器按完整名经 ParseOpenAIReasoningEffortFromModelSuffix
// 查（下一用例）。黑名单条目按「完整名 + 裸名」两形式匹配（与 EffortTailModelIDs
// 同口径，方向为单向覆盖：裸名条目覆盖带命名空间的请求，反之不成立），两条路径
// 才会同时保留。
func TestParseLegacyModelSuffixHonorsThinkingBlacklistForNamespacedModel(t *testing.T) {
	settings := model_setting.GetGlobalSettings()
	original := append([]string(nil), settings.ThinkingModelBlacklist...)
	t.Cleanup(func() { settings.ThinkingModelBlacklist = original })
	settings.ThinkingModelBlacklist = append([]string(nil), original...)
	settings.ThinkingModelBlacklist = append(settings.ThinkingModelBlacklist, "gpt-5.1-high")

	base, _, found, err := ParseLegacyModelSuffix("openai/gpt-5.1-high", false, false)
	require.NoError(t, err)
	require.False(t, found, "黑名单登记的裸名不得让带命名空间的同一模型被拆开后缀")
	require.Equal(t, "openai/gpt-5.1-high", base, "未命中解析时模型名保持原样（含前缀）")
}

// 适配器路径按完整名调用本入口：黑名单只登记了裸名时也必须保留，否则
// 填充器保留、适配器裁剪，上游只认完整名字时会 404。
func TestParseOpenAIReasoningEffortFromModelSuffixHonorsThinkingBlacklistForNamespacedModel(t *testing.T) {
	settings := model_setting.GetGlobalSettings()
	original := append([]string(nil), settings.ThinkingModelBlacklist...)
	t.Cleanup(func() { settings.ThinkingModelBlacklist = original })
	settings.ThinkingModelBlacklist = append([]string(nil), original...)
	settings.ThinkingModelBlacklist = append(settings.ThinkingModelBlacklist, "gpt-5.1-high")

	effort, baseModel := ParseOpenAIReasoningEffortFromModelSuffix("openai/gpt-5.1-high")
	require.Equal(t, "", effort, "黑名单登记裸名时不得注入 reasoning_effort")
	require.Equal(t, "openai/gpt-5.1-high", baseModel, "带命名空间的模型名不得被裁成基础名")

	// 对照：未登记的同形状带命名空间模型仍按后缀解析。
	effort, baseModel = ParseOpenAIReasoningEffortFromModelSuffix("openai/gpt-5.6-high")
	require.Equal(t, "high", effort)
	require.Equal(t, "openai/gpt-5.6", baseModel)
}

// 宿主侧解析器必须与 kit 同口径（设计稿 §12.19 判据第 3、4 条）：
// 词表含 -max，且只对 gpt-* / o[1-9]* 家族生效。宿主与 kit 两套答案会让
// 同一个模型名在不同路径上被裁成不同的上游模型名。
func TestParseOpenAIReasoningEffortFromModelSuffixMatchesKitFamilyWhitelist(t *testing.T) {
	// 判据 3：gpt-*-max 现在被裁。
	effort, baseModel := ParseOpenAIReasoningEffortFromModelSuffix("gpt-5.1-max")
	require.Equal(t, "max", effort)
	require.Equal(t, "gpt-5.1", baseModel)

	// 判据 4：非 gpt/o 系列的名字带 -high 时保持原样不裁。
	effort, baseModel = ParseOpenAIReasoningEffortFromModelSuffix("qwen3-32b-high")
	require.Equal(t, "", effort)
	require.Equal(t, "qwen3-32b-high", baseModel)

	// o 系列仍在白名单内。
	effort, baseModel = ParseOpenAIReasoningEffortFromModelSuffix("o3-minimal")
	require.Equal(t, "minimal", effort)
	require.Equal(t, "o3", baseModel)
}
