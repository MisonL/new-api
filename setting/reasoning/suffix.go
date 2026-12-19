package reasoning

import (
	"strings"

	kitreasoning "github.com/QuantumNous/new-api/relaykit/relayconvert/reasoning"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/samber/lo"
)

var EffortSuffixes = []string{"-max", "-xhigh", "-high", "-medium", "-low", "-minimal"}

var OpenAIEffortSuffixes = []string{"-high", "-minimal", "-low", "-medium", "-none", "-xhigh"}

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
// 逃生舱 global.effort_tail_model_ids 登记的真实模型 ID（如 gpt-5.5-high）
// 不裁后缀：它们的名字本身就以等级词结尾。旧后缀解析器（ParseLegacyModelSuffix）
// 一直遵守该逃生舱，这里此前没有遵守，Responses 方向与 OpenAI 适配器仍会裁掉
// 后缀，两条路径口径不一致。
func ParseOpenAIReasoningEffortFromModelSuffix(modelName string) (string, string) {
	if model_setting.ShouldPreserveEffortTail(modelName) {
		return "", modelName
	}
	baseModel, effort, ok := TrimEffortSuffixWithSuffixes(modelName, OpenAIEffortSuffixes)
	if !ok {
		return "", modelName
	}
	return effort, baseModel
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
		effort, openAIBase := kitreasoning.ParseOpenAIReasoningEffortFromModelSuffix(bare, model_setting.ShouldPreserveEffortTail)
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
