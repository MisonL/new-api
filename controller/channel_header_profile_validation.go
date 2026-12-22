package controller

import (
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

var codexHeaderProfileBaseIDs = map[string]struct{}{
	"codex-cli":     {},
	"codex-desktop": {},
}

// validateHeaderProfilePassthrough checks the save-time passthrough contract and
// returns the built-in preset header names the save path must append.
//
// 三档语义（spec §5.8）：
//   - passthrough：没有无条件 pass_headers 时自动并入内置预设，并把补齐的头名回报
//     给调用方；
//   - none / auto：不再要求 param_override 里有 pass_headers；
//   - 非 Codex 的自定义 profile 且标了 PassthroughRequired：保持原有的强制清单契约。
func validateHeaderProfilePassthrough(strategy *dto.HeaderProfileStrategy, passedHeaders map[string]struct{}) ([]string, error) {
	if strategy == nil || !strategy.Enabled {
		return nil, nil
	}
	// marker 未完成即视为迁移没跑完：这时把渠道切成 none / passthrough 会让库里的
	// 旧清单以 manual 身份永远生效，none 静默失效（spec §5.10）。auto（含缺省）
	// 不受影响，升级窗口内渠道行为不变。
	if strategy.PassthroughMode == dto.HeaderProfilePassthroughModeNone ||
		strategy.PassthroughMode == dto.HeaderProfilePassthroughModePassthrough {
		if !model.CodexPassthroughSourceMigrationCompleted() {
			return nil, fmt.Errorf("来源拆分迁移未完成，暂时不能显式指定透传模式")
		}
	}
	addedHeaders := codexPassthroughPresetHeadersToAppend(strategy, passedHeaders)
	requiredHeaders := collectRequiredHeaderProfilePassthroughHeaders(strategy)
	if len(requiredHeaders) == 0 {
		return addedHeaders, nil
	}
	if passedHeaders == nil {
		passedHeaders = map[string]struct{}{}
	}
	if err := requireParamOverridePassHeaders(requiredHeaders, passedHeaders); err != nil {
		return nil, err
	}
	return addedHeaders, nil
}

// codexPassthroughPresetHeadersToAppend returns the built-in preset headers that
// a Codex channel in passthrough mode still needs in param_override.
//
// 只有 passthrough 档需要落库：管理员显式选了透传，把清单固化下来没有歧义；
// none / auto 档不落库，由运行时注入（spec §5.8）。
func codexPassthroughPresetHeadersToAppend(strategy *dto.HeaderProfileStrategy, passedHeaders map[string]struct{}) []string {
	if !hasSelectedCodexHeaderProfile(strategy) {
		return nil
	}
	if strategy.GetPassthroughMode() != dto.HeaderProfilePassthroughModePassthrough {
		return nil
	}
	if len(passedHeaders) > 0 {
		// 已经配了无条件 pass_headers：那是管理员自己写的清单，不再自动并入。
		return nil
	}
	return codexPassthroughPresetHeaders(strategy)
}

// codexPassthroughPresetHeaders returns the current built-in preset of the
// Codex profile the strategy selects.
func codexPassthroughPresetHeaders(strategy *dto.HeaderProfileStrategy) []string {
	for _, profileID := range strategy.SelectedProfileIDs {
		baseID := headerProfileBaseID(profileID)
		if !isCodexHeaderProfileID(profileID) {
			continue
		}
		headers := service.CodexPassthroughPresetHeaders(baseID)
		if len(headers) == 0 {
			continue
		}
		return headers
	}
	return nil
}

func hasSelectedCodexHeaderProfile(strategy *dto.HeaderProfileStrategy) bool {
	if strategy == nil {
		return false
	}
	for _, profileID := range strategy.SelectedProfileIDs {
		if isCodexHeaderProfileID(profileID) {
			return true
		}
	}
	return false
}

func headerProfileBaseID(profileID string) string {
	baseProfileID, _, _ := strings.Cut(strings.TrimSpace(profileID), "@")
	return strings.TrimSpace(baseProfileID)
}

// appendCodexPassthroughPresetToParamOverride writes the built-in preset into
// the channel's param_override as a template-sourced pass_headers operation.
//
// 标成 template 是必须的：标成 manual 的话，之后切到 none 档时它仍始终生效，
// 达不到"关掉模板头"的目的（spec §5.8）。运行期注入时它会被当前内置预设替换，
// 所以落库的这份表达的是"管理员选择了透传"这一意图。
func appendCodexPassthroughPresetToParamOverride(channel *model.Channel, headers []string) error {
	if channel == nil || len(headers) == 0 {
		return nil
	}
	parsed := map[string]interface{}{}
	if channel.ParamOverride != nil {
		if raw := strings.TrimSpace(*channel.ParamOverride); raw != "" {
			if err := common.UnmarshalJsonStr(raw, &parsed); err != nil {
				return fmt.Errorf("param_override 格式错误：%s", err.Error())
			}
		}
	}
	preset := newHeaderNameSet()
	preset.add(headers...)
	templateOperation := map[string]interface{}{
		"mode":        "pass_headers",
		"source":      relaycommon.ParamOperationSourceTemplate,
		"value":       preset.values,
		"keep_origin": true,
	}
	var operations []interface{}
	if rawOperations, exists := parsed["operations"]; exists && rawOperations != nil {
		list, ok := rawOperations.([]interface{})
		if !ok {
			return fmt.Errorf("param_override.operations 格式错误")
		}
		operations = list
	}
	parsed["operations"] = append([]interface{}{templateOperation}, operations...)
	raw, err := common.Marshal(parsed)
	if err != nil {
		return fmt.Errorf("param_override 格式错误：%s", err.Error())
	}
	channel.ParamOverride = common.GetPointer(string(raw))
	return nil
}

// attributeParamOverridePassHeadersSource 按头名归属重标 param_override 里 pass_headers
// 的 source（spec §5.2 第 4 条第 7 轮修订：归类按头名归属，不按整条操作）。
//
// 不这么做会留下两条静默失效路径：
//   - 两前端的参数覆盖编辑器把 tracing / OpenAI SDK / Anthropic runtime 等非 Codex 预设
//     也标成 source=template，运行期按整条摘除模板操作、只补回 Codex 预设，这些自定义
//     头名在任何档位下都不再透传；
//   - 标签批量入口 /api/channel/tag 直接写 channels.param_override，不过单渠道校验。
//
// 归属集合按策略取（渠道选了哪些 Codex profile 就用那几份预设）；strategy 为 nil 时退回
// codex-cli / codex-desktop 并集，供批量入口这种跨渠道写入使用。
func attributeParamOverridePassHeadersSource(channel *model.Channel, strategy *dto.HeaderProfileStrategy) error {
	if channel == nil || channel.ParamOverride == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*channel.ParamOverride)
	if trimmed == "" {
		return nil
	}
	presetNames := relaycommon.CodexPresetHeaderNamesForStrategy(strategy)
	if strategy == nil {
		presetNames = relaycommon.CodexPresetHeaderNames("codex-cli", "codex-desktop")
	}
	if len(presetNames) == 0 {
		return nil
	}

	parsed := map[string]interface{}{}
	if err := common.UnmarshalJsonStr(trimmed, &parsed); err != nil {
		return fmt.Errorf("param_override 格式错误：%s", err.Error())
	}
	operations, ok := parsed["operations"].([]interface{})
	if !ok || len(operations) == 0 {
		return nil
	}

	// 保存期只做一件事：把错误的 template 标记按头名降级。不把管理员手写的、恰好与
	// 预设同名的清单升级成 template——那会让"这些头任何时候都透传"的意图被三档模式
	// 悄悄接管（spec §7 已把同名归属歧义记为遗留项，是否要在保存期收紧由用户决定）。
	normalized := make([]interface{}, 0, len(operations))
	sawTemplateMarked := false
	for _, rawOperation := range operations {
		rawMap, isMap := rawOperation.(map[string]interface{})
		if !isMap {
			normalized = append(normalized, rawOperation)
			continue
		}
		mode, _ := rawMap["mode"].(string)
		source, _ := rawMap["source"].(string)
		if !strings.EqualFold(strings.TrimSpace(mode), "pass_headers") ||
			!strings.EqualFold(strings.TrimSpace(source), relaycommon.ParamOperationSourceTemplate) {
			normalized = append(normalized, rawOperation)
			continue
		}
		sawTemplateMarked = true
		templateOperation, manualOperation := relaycommon.AttributePassThroughOperation(rawMap, presetNames)
		if templateOperation == nil && manualOperation == nil {
			// 条件化操作（以及无法解析头名清单的操作）不参与归属重标：运行期摘除循环
			// 同样按条件跳过，保存期原样保留。丢弃它会让管理员配置的条件透传在一次
			// 保存后静默消失。
			normalized = append(normalized, rawOperation)
			continue
		}
		if templateOperation != nil {
			normalized = append(normalized, templateOperation)
		}
		if manualOperation != nil {
			normalized = append(normalized, manualOperation)
		}
	}
	if !sawTemplateMarked || reflect.DeepEqual(operations, normalized) {
		return nil
	}
	parsed["operations"] = normalized
	raw, err := common.Marshal(parsed)
	if err != nil {
		return fmt.Errorf("param_override 序列化错误：%s", err.Error())
	}
	channel.ParamOverride = common.GetPointer(string(raw))
	return nil
}

func validateChannelParamOverride(channel *model.Channel) (map[string]struct{}, error) {
	if channel == nil {
		return map[string]struct{}{}, nil
	}
	passedHeaders, err := collectParamOverridePassHeaders(channel.ParamOverride)
	if err != nil {
		return nil, fmt.Errorf("param_override pass_headers 格式错误: %s", err.Error())
	}
	return passedHeaders, nil
}

func collectRequiredHeaderProfilePassthroughHeaders(strategy *dto.HeaderProfileStrategy) []string {
	headers := newHeaderNameSet()
	for _, profileID := range strategy.SelectedProfileIDs {
		profile, exists := resolveHeaderProfileForPassthrough(profileID, strategy.Profiles)
		if !exists || !profile.PassthroughRequired {
			continue
		}
		// Sub2API's Codex gate requires at least one non-empty x-codex-*
		// request header. The remaining Codex signals are optional and are
		// checked against the actual request at relay time, so a saved channel
		// does not need to enumerate every possible signal here.
		if isCodexHeaderProfileID(profile.ID) {
			continue
		}
		headers.add(requiredPassthroughHeadersForProfile(profile)...)
	}
	return headers.values
}

func isCodexHeaderProfileID(profileID string) bool {
	_, ok := codexHeaderProfileBaseIDs[headerProfileBaseID(profileID)]
	return ok
}

func resolveHeaderProfileForPassthrough(profileID string, profiles []dto.HeaderProfile) (dto.HeaderProfile, bool) {
	trimmedID := strings.TrimSpace(profileID)
	if trimmedID == "" {
		return dto.HeaderProfile{}, false
	}
	baseProfileID := headerProfileBaseID(trimmedID)
	if _, ok := operation_setting.HeaderProfilePassThroughHeaders[baseProfileID]; ok {
		if builtinProfile, exists := dto.ResolveHeaderProfile(trimmedID, nil); exists {
			return builtinProfile, true
		}
	}
	return dto.ResolveHeaderProfile(trimmedID, profiles)
}

func requiredPassthroughHeadersForProfile(profile dto.HeaderProfile) []string {
	if headers, ok := operation_setting.HeaderProfilePassThroughHeaders[headerProfileBaseID(profile.ID)]; ok {
		return headers
	}
	headers := make([]string, 0, len(profile.Headers))
	for header := range profile.Headers {
		headers = append(headers, header)
	}
	sort.Strings(headers)
	return headers
}

func requireParamOverridePassHeaders(required []string, passed map[string]struct{}) error {
	missing := make([]string, 0)
	for _, header := range required {
		if _, exists := passed[strings.ToLower(header)]; exists {
			continue
		}
		missing = append(missing, header)
	}
	if len(missing) == 0 {
		return nil
	}
	return fmt.Errorf("header_profile_strategy 选择了需要真实客户端请求头透传的 Profile，必须在 param_override.operations 配置 pass_headers: %s", strings.Join(missing, ", "))
}

func collectParamOverridePassHeaders(raw *string) (map[string]struct{}, error) {
	headers := map[string]struct{}{}
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return headers, nil
	}

	var parsed map[string]interface{}
	if err := common.Unmarshal([]byte(*raw), &parsed); err != nil {
		return nil, err
	}
	for _, operation := range paramOverrideOperations(parsed) {
		if !strings.EqualFold(strings.TrimSpace(fmt.Sprintf("%v", operation["mode"])), "pass_headers") {
			continue
		}
		if paramOverrideOperationIsConditional(operation) {
			continue
		}
		names, err := parseParamOverridePassHeaderNames(operation["value"])
		if err != nil {
			return nil, err
		}
		for _, name := range names {
			headers[strings.ToLower(name)] = struct{}{}
		}
	}
	return headers, nil
}

func paramOverrideOperationIsConditional(operation map[string]interface{}) bool {
	if rawConditions, exists := operation["conditions"]; exists {
		if rawConditions == nil {
			// treat explicit null as absent
		} else if conditions, ok := rawConditions.([]interface{}); ok {
			if len(conditions) > 0 {
				return true
			}
		} else {
			return true
		}
	}
	if rawWhen, exists := operation["when"]; exists {
		switch value := rawWhen.(type) {
		case nil:
			return false
		case string:
			return strings.TrimSpace(value) != ""
		default:
			return true
		}
	}
	return false
}

func paramOverrideOperations(parsed map[string]interface{}) []map[string]interface{} {
	rawOperations, _ := parsed["operations"].([]interface{})
	operations := make([]map[string]interface{}, 0, len(rawOperations))
	for _, raw := range rawOperations {
		operation, ok := raw.(map[string]interface{})
		if ok {
			operations = append(operations, operation)
		}
	}
	return operations
}

func parseParamOverridePassHeaderNames(value interface{}) ([]string, error) {
	switch raw := value.(type) {
	case nil:
		return nil, fmt.Errorf("pass_headers value is required")
	case string:
		return parseParamOverridePassHeaderString(raw)
	case []interface{}:
		values := make([]string, 0, len(raw))
		for _, item := range raw {
			values = append(values, fmt.Sprintf("%v", item))
		}
		return normalizeParamOverridePassHeaderNames(values)
	case map[string]interface{}:
		return parseParamOverridePassHeaderObject(raw)
	default:
		return nil, fmt.Errorf("pass_headers value must be string, array or object")
	}
}

func parseParamOverridePassHeaderString(raw string) ([]string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, fmt.Errorf("pass_headers value is required")
	}
	if strings.HasPrefix(trimmed, "[") || strings.HasPrefix(trimmed, "{") {
		var parsed interface{}
		if err := common.UnmarshalJsonStr(trimmed, &parsed); err != nil {
			return nil, err
		}
		return parseParamOverridePassHeaderNames(parsed)
	}
	return normalizeParamOverridePassHeaderNames(strings.Split(trimmed, ","))
}

func parseParamOverridePassHeaderObject(raw map[string]interface{}) ([]string, error) {
	values := make([]string, 0)
	for _, key := range []string{"headers", "names", "header"} {
		value, exists := raw[key]
		if !exists {
			continue
		}
		names, err := parseParamOverridePassHeaderNames(value)
		if err != nil {
			return nil, fmt.Errorf("pass_headers value.%s is invalid: %s", key, err.Error())
		}
		values = append(values, names...)
	}
	return normalizeParamOverridePassHeaderNames(values)
}

func normalizeParamOverridePassHeaderNames(values []string) ([]string, error) {
	names := newHeaderNameSet()
	names.add(values...)
	if len(names.values) == 0 {
		return nil, fmt.Errorf("pass_headers value is invalid")
	}
	return names.values, nil
}

type headerNameSet struct {
	seen   map[string]struct{}
	values []string
}

func newHeaderNameSet() headerNameSet {
	return headerNameSet{seen: map[string]struct{}{}}
}

func (set *headerNameSet) add(values ...string) {
	for _, value := range values {
		name := strings.TrimSpace(value)
		if name == "" {
			continue
		}
		key := strings.ToLower(name)
		if _, exists := set.seen[key]; exists {
			continue
		}
		set.seen[key] = struct{}{}
		set.values = append(set.values, name)
	}
}
