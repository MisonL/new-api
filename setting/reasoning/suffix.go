package reasoning

import (
	"strings"

	kitreasoning "github.com/QuantumNous/new-api/relaykit/relayconvert/reasoning"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/samber/lo"
)

var EffortSuffixes = []string{"-max", "-xhigh", "-high", "-medium", "-low", "-minimal"}

// OpenAIEffortSuffixes 与 kit 同源：词表含 -max（本地旧词表缺 -max，
// `gpt-*-max` 不被裁），且只对 gpt-* / o[1-9]* 家族生效（家族白名单在
// kit 的解析器里，宿主本地副本没有，两套答案会让同一个模型名在不同路径上
// 被裁成不同的上游模型名）。
var OpenAIEffortSuffixes = kitreasoning.OpenAIEffortSuffixes

// Keep the richer public suffix vocabulary used by the gateway, and normalize
// it to the effort values accepted by the DeepSeek API. DeepSeek maps
// minimal/low to low, medium/high/xhigh to high, and max/ultra to max.
var DeepSeekV4EffortSuffixes = []string{"-minimal", "-ultra", "-xhigh", "-medium", "-none", "-high", "-low", "-max"}

// TrimEffortSuffix -> modelName level(low) exists
func TrimEffortSuffix(modelName string) (string, string, bool) {
	return TrimEffortSuffixWithSuffixes(modelName, EffortSuffixes)
}

func TrimEffortSuffixWithSuffixes(modelName string, suffixes []string) (string, string, bool) {
	suffix, found := lo.Find(suffixes, func(s string) bool {
		return strings.HasSuffix(modelName, s)
	})
	if !found {
		return modelName, "", false
	}
	return strings.TrimSuffix(modelName, suffix), strings.TrimPrefix(suffix, "-"), true
}

// ParseOpenAIReasoningEffortFromModelSuffix 解析模型名末尾的思考等级后缀。
//
// 两道逃生舱都要守：
//
//   - global.effort_tail_model_ids 登记的真实模型 ID（如 gpt-5.5-high）不裁后缀：
//     它们的名字本身就以等级词结尾。
//
//   - global.thinking_model_blacklist 登记的模型名同样不裁后缀：宿主填充器路径
//     （relay/helper.ApplyReasoningModelSuffix）在解析前先查这份黑名单、命中就
//     保留完整模型名；本函数与同样经它解析的 ParseLegacyModelSuffix 是宿主
//     OpenAI 家族等级尾缀的解析入口，不查同一份黑名单就会让同一个模型名在两条
//     路径上仍是两套答案（上游只认完整名字时，裁出的基础名会 404）。上游在
//     chat 与 responses 两个 OpenAI 适配器落点都按 ShouldPreserveThinkingSuffix
//     置空 effort，口径与本条一致。
//
//     黑名单条目按「完整名 + 去命名空间裸名」两形式匹配（与 effort_tail_model_ids
//     同口径，方向为单向覆盖：裸名条目覆盖带命名空间的请求，带命名空间的条目
//     不覆盖裸名请求）：本入口被 chat/responses 适配器以完整名（如
//     openai/gpt-5.1-high）调用，被 ParseLegacyModelSuffix 以拆出的裸名调用；只认
//     一种形式时，同一个模型会填充器保留、适配器裁剪。
//
// 解析整体转出 kit（与 upstream/main 同形）：家族白名单只认 gpt-* / o[1-9]*，
// 词表含 -max。宿主此前用自己的副本解析（无白名单、词表少 -max），而同仓库
// 的填充器路径走 kit 的白名单解析，同一个模型名因此有两套答案：例如
// `qwen3-32b-high` 在兼容渠道被裁成 `qwen3-32b` 并写 reasoning_effort=high，
// 在填充器路径却保持原样，上游只认完整名字时会 404。
func ParseOpenAIReasoningEffortFromModelSuffix(modelName string) (string, string) {
	if model_setting.ShouldPreserveThinkingSuffix(modelName) {
		return "", modelName
	}
	return kitreasoning.ParseOpenAIReasoningEffortFromModelSuffix(modelName, model_setting.ShouldPreserveEffortTail)
}

func ParseDeepSeekV4ThinkingSuffix(modelName string) (baseModel string, thinkingType string, effort string, ok bool) {
	baseModel, suffix, ok := TrimEffortSuffixWithSuffixes(modelName, DeepSeekV4EffortSuffixes)
	if !ok {
		return modelName, "", "", false
	}
	normalizedBaseModel := strings.ToLower(baseModel)
	normalizedModel := strings.TrimPrefix(normalizedBaseModel, "deepseek-ai/")
	if !strings.HasPrefix(normalizedModel, "deepseek-v4-") && normalizedModel != "deepseek-flash" {
		return modelName, "", "", false
	}
	switch suffix {
	case "none":
		return baseModel, "disabled", "", true
	case "minimal", "low":
		return baseModel, "enabled", "low", true
	case "medium", "high", "xhigh":
		return baseModel, "enabled", "high", true
	case "max", "ultra":
		return baseModel, "enabled", "max", true
	default:
		return modelName, "", "", false
	}
}

// ParseLegacyModelSuffix parses the old naked aliases only for positively
// matched GPT/o-series, Claude, and Gemini model families. The provider prefix
// before the final path segment is kept opaque.
func ParseLegacyModelSuffix(modelName string, allowClaudeThinkingAlias bool, allowGeminiThinkingAlias bool) (string, kitreasoning.Intent, bool, error) {
	prefix, bare := splitModelNamespace(modelName)

	var (
		base   string
		intent kitreasoning.Intent
		found  bool
		err    error
	)
	switch {
	case strings.HasPrefix(bare, "claude-"):
		base, intent, found, err = kitreasoning.ParseClaudeModelSuffix(bare, allowClaudeThinkingAlias)
	case strings.HasPrefix(bare, "gemini-"):
		base, intent, found, err = kitreasoning.ParseGeminiModelSuffix(bare, allowGeminiThinkingAlias)
	default:
		effort, openAIBase := ParseOpenAIReasoningEffortFromModelSuffix(bare)
		if effort == "" {
			return modelName, kitreasoning.Intent{}, false, nil
		}
		parsedEffort, parseErr := kitreasoning.ParseEffort(effort)
		if parseErr != nil {
			return modelName, kitreasoning.Intent{}, false, parseErr
		}
		mode := kitreasoning.ModeEnabled
		if parsedEffort == kitreasoning.EffortNone {
			mode = kitreasoning.ModeDisabled
		}
		base = openAIBase
		intent = kitreasoning.Intent{Mode: mode, Effort: parsedEffort, Source: kitreasoning.SourceSuffix}
		found = true
	}
	if err != nil || !found {
		return modelName, kitreasoning.Intent{}, false, err
	}
	return prefix + base, intent, true, nil
}

func splitModelNamespace(modelName string) (string, string) {
	if slash := strings.LastIndex(modelName, "/"); slash >= 0 {
		return modelName[:slash+1], modelName[slash+1:]
	}
	return "", modelName
}
