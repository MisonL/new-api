package service

import (
	"sort"
	"strings"

	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

// Codex 动态请求头的透传策略与身份模板是两件事：模板决定"上游看到的是谁"，
// 透传策略决定"客户端这一次的会话/窗口/turn 标识要不要一起送过去"。
//
// 这里的判定全部基于内置预设（operation_setting.HeaderProfilePassThroughHeaders），
// 而不是渠道里存下来的那份清单——后者是保存时的快照，会随着客户端新增请求头
// 而过时，正是生产上高优先级渠道被选渠预检跳过的根因。

const (
	codexHeaderProfileBaseCLI     = relaycommon.CodexHeaderProfileBaseCLI
	codexHeaderProfileBaseDesktop = relaycommon.CodexHeaderProfileBaseDesktop
)

// CodexPassthroughPresetHeaders returns the dynamic header names the current
// build forwards for the given profile. The list is resolved at call time so a
// client that adds new x-codex-* headers is covered without touching stored
// channel configuration.
func CodexPassthroughPresetHeaders(profileBaseID string) []string {
	headers, ok := operation_setting.HeaderProfilePassThroughHeaders[strings.TrimSpace(profileBaseID)]
	if !ok || len(headers) == 0 {
		return nil
	}
	out := make([]string, len(headers))
	copy(out, headers)
	return out
}

// CodexPresetHeaderNames returns the lower-cased header names of the current
// Codex presets. Membership in this set is the criterion for attributing a
// stored header to the template rather than to the administrator.
//
// Only the Codex profiles are included on purpose: the passthrough mode only
// governs Codex channels, so a header listed by another profile's preset must
// not be claimed by the Codex presets.
//
// 归属判定只有这一份实现：运行期接线与存量迁移都必须用它。
func CodexPresetHeaderNames() map[string]struct{} {
	return relaycommon.CodexPresetHeaderNames(codexHeaderProfileBaseCLI, codexHeaderProfileBaseDesktop)
}

// SplitPresetHeaderNames splits header names into the ones that belong to the
// current Codex preset (template) and the ones that do not (manual). The
// returned names keep their original spelling and order: the split only
// decides the attribution, it never rewrites a header name.
//
// A wildcard entry is matched literally: "X-Codex-*" is an item of the preset
// itself, while a hand-written "X-Custom-*" is not part of it and stays
// manual. Wildcards are never expanded.
func SplitPresetHeaderNames(names []string) (templateNames, manualNames []string) {
	return relaycommon.SplitPresetHeaderNames(names, CodexPresetHeaderNames())
}

// StrategyHasCodexProfile reports whether the strategy selects a Codex header
// identity profile. Channels without one are not affected by the passthrough
// mode at all.
func StrategyHasCodexProfile(strategy *dto.HeaderProfileStrategy) bool {
	if strategy == nil || !strategy.Enabled {
		return false
	}
	for _, profileID := range strategy.SelectedProfileIDs {
		switch headerProfileBaseID(profileID) {
		case codexHeaderProfileBaseCLI, codexHeaderProfileBaseDesktop:
			return true
		}
	}
	return false
}

func headerProfileBaseID(profileID string) string {
	base, _, _ := strings.Cut(strings.TrimSpace(profileID), "@")
	return strings.TrimSpace(base)
}

// rawPassHeadersOperation is one stored pass_headers operation together with
// the raw map it came from. The raw map is needed because "when" is not part of
// the typed operation and still decides whether the operation is conditional.
type rawPassHeadersOperation struct {
	index       int
	op          relaycommon.ParamOperation
	conditional bool
}

func collectPassHeadersOperations(base map[string]interface{}) []rawPassHeadersOperation {
	if base == nil {
		return nil
	}
	ops, ok := relaycommon.ParseParamOperations(base)
	if !ok {
		return nil
	}
	rawOperations, _ := rawOperationsList(base)
	collected := make([]rawPassHeadersOperation, 0, len(ops))
	for index, op := range ops {
		if !strings.EqualFold(strings.TrimSpace(op.Mode), "pass_headers") {
			continue
		}
		collected = append(collected, rawPassHeadersOperation{
			index:       index,
			op:          op,
			conditional: len(op.Conditions) > 0 || isConditionalRawOperation(rawOperationAt(rawOperations, index)),
		})
	}
	return collected
}

// rawOperationsList normalises the two shapes ParseParamOperations accepts
// (JSON-decoded []interface{} and Go-built []map[string]interface{}) into one
// list, so a stored operation is recognised no matter how the caller built it.
func rawOperationsList(base map[string]interface{}) ([]interface{}, bool) {
	switch ops := base["operations"].(type) {
	case []interface{}:
		return ops, true
	case []map[string]interface{}:
		out := make([]interface{}, 0, len(ops))
		for _, operation := range ops {
			out = append(out, operation)
		}
		return out, true
	default:
		return nil, false
	}
}

func rawOperationAt(rawOperations []interface{}, index int) map[string]interface{} {
	if index < 0 || index >= len(rawOperations) {
		return nil
	}
	raw, _ := rawOperations[index].(map[string]interface{})
	return raw
}

// isConditionalRawOperation mirrors the existing save-time rule: an operation
// with a non-empty "conditions" list or a non-empty "when" is evaluated per
// request and must not be treated as an unconditional forwarding switch.
//
// 判定口径与存量迁移共用同一份实现，避免两处对"条件型操作"的理解分叉。
func isConditionalRawOperation(raw map[string]interface{}) bool {
	return relaycommon.IsConditionalRawOperation(raw)
}

// HasUnconditionalPassthroughConfig reports whether the channel already had a
// forwarding configuration before the passthrough mode existed. Only
// unconditional operations count: a conditional pass_headers is evaluated per
// request and does not mean the channel forwards dynamic headers today.
//
// A template-sourced operation counts by definition (it came from the preset);
// a manual operation counts when it forwards at least one Codex dynamic header.
func HasUnconditionalPassthroughConfig(strategy *dto.HeaderProfileStrategy, base map[string]interface{}) bool {
	if !StrategyHasCodexProfile(strategy) {
		return false
	}
	for _, candidate := range collectPassHeadersOperations(base) {
		if candidate.conditional {
			continue
		}
		if candidate.op.IsTemplateSourced() {
			return true
		}
		names, err := relaycommon.ParseHeaderPassThroughNames(candidate.op.Value)
		if err != nil {
			continue
		}
		for _, name := range names {
			if operation_setting.IsCodexDynamicRequestHeader(name) {
				return true
			}
		}
	}
	return false
}

// ShouldInjectCodexPassthrough decides whether the current preset dynamic
// headers are injected for this request.
//
//   - passthrough always injects;
//   - none never injects;
//   - auto keeps the channel's existing behaviour: a channel that already
//     forwarded dynamic headers keeps forwarding, a channel that never did
//     (a new one) does not.
func ShouldInjectCodexPassthrough(strategy *dto.HeaderProfileStrategy, hasExistingConfig bool) bool {
	if !StrategyHasCodexProfile(strategy) {
		return false
	}
	return ShouldInjectCodexPassthroughForMode(strategy.GetPassthroughMode(), hasExistingConfig)
}

// ShouldInjectCodexPassthroughForMode is the mode-parameterised form of
// ShouldInjectCodexPassthrough. 已经按 §5.8 优先级解析出本次生效模式时用它。
func ShouldInjectCodexPassthroughForMode(mode dto.HeaderProfilePassthroughMode, hasExistingConfig bool) bool {
	switch mode {
	case dto.HeaderProfilePassthroughModeNone:
		return false
	case dto.HeaderProfilePassthroughModePassthrough:
		return true
	default:
		return hasExistingConfig
	}
}

// EffectivePassthroughMode resolves the passthrough mode that actually governs
// this request.
//
// 第 7 轮复评确定的优先级（spec §5.8）：passthrough_mode 显式为 none 或
// passthrough 时忽略 allow_missing；缺省或 auto 且 allow_missing=true 时，本次
// 行为按 none 走——不注入、不做完整性校验。GetPassthroughMode 把缺省值折叠为
// auto，所以"缺省或 auto"只需判断 auto。
func EffectivePassthroughMode(strategy *dto.HeaderProfileStrategy, allowMissing bool) dto.HeaderProfilePassthroughMode {
	mode := strategy.GetPassthroughMode()
	if mode == dto.HeaderProfilePassthroughModeAuto && allowMissing {
		return dto.HeaderProfilePassthroughModeNone
	}
	return mode
}

// BuildEffectiveChannelParamOverride resolves the param override that actually
// applies to this request for the selected channel, and reports whether the
// built-in Codex preset was injected into it.
//
// 选渠后的注入点（middleware/distributor.go）与后续的补头重试共用这一个入口：
// 两处各算一遍必然漂移（spec §5.7）。
func BuildEffectiveChannelParamOverride(strategy *dto.HeaderProfileStrategy, allowMissing bool, base map[string]interface{}) (map[string]interface{}, bool) {
	if !StrategyHasCodexProfile(strategy) {
		return base, false
	}
	mode := EffectivePassthroughMode(strategy, allowMissing)
	hasExisting := false
	if mode == dto.HeaderProfilePassthroughModeAuto {
		hasExisting = HasUnconditionalPassthroughConfig(strategy, base)
	}
	inject := ShouldInjectCodexPassthroughForMode(mode, hasExisting)
	return BuildEffectiveParamOverride(strategy, inject, base), inject
}

// BuildEffectiveParamOverride returns the param override that applies to this
// request.
//
// Template-sourced pass_headers operations are always dropped: they are stale
// snapshots of a preset. When injectPreset is set, the current preset is added
// back as a template-sourced operation. The template operations come first so
// that a client which appends its preset to the first unconditional
// pass_headers operation still writes into the template one and not into a
// hand-written list.
//
// Manual operations are never removed or rewritten here; splitting a mixed
// stored operation into its template and manual parts is the migration's job.
func BuildEffectiveParamOverride(strategy *dto.HeaderProfileStrategy, injectPreset bool, base map[string]interface{}) map[string]interface{} {
	if !StrategyHasCodexProfile(strategy) {
		return base
	}
	rawOperations, hasOperations := rawOperationsList(base)
	if !hasOperations {
		if base != nil {
			if value, exists := base["operations"]; exists && value != nil {
				// operations 存在但不是可识别的列表形态：既有解析器会整体判失败，
				// 这里不替它重写，原样返回。
				return base
			}
		}
		if !injectPreset {
			return base
		}
		rawOperations = nil
	}

	templateOps := make([]interface{}, 0, 1)
	keptOps := make([]interface{}, 0, len(rawOperations))
	for _, rawOperation := range rawOperations {
		rawMap, isMap := rawOperation.(map[string]interface{})
		if !isMap {
			keptOps = append(keptOps, rawOperation)
			continue
		}
		mode, _ := rawMap["mode"].(string)
		source, _ := rawMap["source"].(string)
		// 条件型操作不受模式控制（spec §5.10）：摘除它会把"命中条件才透传"变成
		// 恒透传（注入档补的是无条件预设）或整条失效（不注入档），两种都不是管理员
		// 写下的语义。归属与迁移同样跳过条件型，口径保持一致。
		if strings.EqualFold(strings.TrimSpace(mode), "pass_headers") &&
			strings.EqualFold(strings.TrimSpace(source), relaycommon.ParamOperationSourceTemplate) &&
			!relaycommon.IsConditionalRawOperation(rawMap) {
			continue
		}
		keptOps = append(keptOps, rawOperation)
	}

	if injectPreset {
		templateOps = append(templateOps, buildTemplatePassthroughOperation(strategy))
	}
	operations := append(templateOps, keptOps...)

	effective := make(map[string]interface{}, len(base)+1)
	for key, value := range base {
		effective[key] = value
	}
	effective["operations"] = operations
	return effective
}

func buildTemplatePassthroughOperation(strategy *dto.HeaderProfileStrategy) map[string]interface{} {
	preset := make([]string, 0, 2)
	for _, profileID := range strategy.SelectedProfileIDs {
		base := headerProfileBaseID(profileID)
		if base != codexHeaderProfileBaseCLI && base != codexHeaderProfileBaseDesktop {
			continue
		}
		preset = CodexPassthroughPresetHeaders(base)
		break
	}
	return map[string]interface{}{
		"mode":        "pass_headers",
		"source":      relaycommon.ParamOperationSourceTemplate,
		"value":       preset,
		"keep_origin": true,
	}
}

// CodexDynamicHeaderNamesCovered returns the lower-cased header names this
// request actually forwards: the current preset plus every unconditional
// manual pass_headers list. It is the coverage set the runtime completeness
// check compares against the client's dynamic headers.
func CodexDynamicHeaderNamesCovered(strategy *dto.HeaderProfileStrategy, effective map[string]interface{}) []string {
	covered := map[string]struct{}{}
	if StrategyHasCodexProfile(strategy) {
		for _, profileID := range strategy.SelectedProfileIDs {
			base := headerProfileBaseID(profileID)
			if base != codexHeaderProfileBaseCLI && base != codexHeaderProfileBaseDesktop {
				continue
			}
			for _, name := range CodexPassthroughPresetHeaders(base) {
				covered[strings.ToLower(strings.TrimSpace(name))] = struct{}{}
			}
			break
		}
	}
	for _, candidate := range collectPassHeadersOperations(effective) {
		if candidate.conditional {
			continue
		}
		names, err := relaycommon.ParseHeaderPassThroughNames(candidate.op.Value)
		if err != nil {
			continue
		}
		for _, name := range names {
			key := strings.ToLower(strings.TrimSpace(name))
			if key == "" {
				continue
			}
			covered[key] = struct{}{}
		}
	}

	out := make([]string, 0, len(covered))
	for name := range covered {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}
