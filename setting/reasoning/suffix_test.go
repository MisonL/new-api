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
