package model_setting

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

const (
	ProtocolEndpointChatCompletions  = "chat_completions"
	ProtocolEndpointResponses        = "responses"
	ProtocolToolBridgeTypeFunction   = "function"
	ProtocolToolBridgeTypeCustom     = "custom"
	ProtocolToolBridgeTypeNamespace  = "namespace"
	ProtocolToolBridgeTypeToolSearch = "tool_search"
)

type ChatCompletionsToResponsesPolicy struct {
	Enabled       bool                     `json:"enabled"`
	AllChannels   bool                     `json:"all_channels"`
	ChannelIDs    []int                    `json:"channel_ids,omitempty"`
	ChannelTypes  []int                    `json:"channel_types,omitempty"`
	ModelPatterns []string                 `json:"model_patterns,omitempty"`
	Rules         []ProtocolConversionRule `json:"rules,omitempty"`
}

func (p *ChatCompletionsToResponsesPolicy) UnmarshalJSON(data []byte) error {
	type alias ChatCompletionsToResponsesPolicy
	var fields map[string]common.RawMessage
	if err := common.Unmarshal(data, &fields); err != nil {
		return err
	}
	var decoded alias
	if err := common.Unmarshal(data, &decoded); err != nil {
		return err
	}
	if _, ok := fields["enabled"]; !ok && len(decoded.Rules) > 0 {
		decoded.Enabled = true
	}
	*p = ChatCompletionsToResponsesPolicy(decoded)
	return nil
}

func (p ChatCompletionsToResponsesPolicy) IsChannelEnabled(channelID int, channelType int) bool {
	if !p.Enabled {
		return false
	}
	if p.AllChannels {
		return true
	}

	if channelID > 0 && len(p.ChannelIDs) > 0 && slices.Contains(p.ChannelIDs, channelID) {
		return true
	}
	if channelType > 0 && len(p.ChannelTypes) > 0 && slices.Contains(p.ChannelTypes, channelType) {
		return true
	}
	return false
}

type ProtocolConversionRule struct {
	Name           string                     `json:"name,omitempty"`
	Enabled        bool                       `json:"enabled"`
	SourceEndpoint string                     `json:"source_endpoint,omitempty"`
	TargetEndpoint string                     `json:"target_endpoint,omitempty"`
	AllChannels    bool                       `json:"all_channels"`
	ChannelIDs     []int                      `json:"channel_ids,omitempty"`
	ChannelTypes   []int                      `json:"channel_types,omitempty"`
	ModelPatterns  []string                   `json:"model_patterns,omitempty"`
	Options        *ProtocolConversionOptions `json:"options,omitempty"`
}

type ProtocolConversionOptions struct {
	EnableCustomToolBridge     bool     `json:"enable_custom_tool_bridge,omitempty"`
	OnlyWhenToolBridgeRequired bool     `json:"only_when_tool_bridge_required,omitempty"`
	ToolBridgeTypes            []string `json:"tool_bridge_types,omitempty"`
}

func (o *ProtocolConversionOptions) AllowsToolBridgeType(toolType string) bool {
	if o == nil || len(o.ToolBridgeTypes) == 0 {
		return true
	}
	return slices.Contains(o.ToolBridgeTypes, toolType)
}

type RequestBodyLimitPolicy struct {
	Enabled  bool `json:"enabled"`
	TTLHours int  `json:"ttl_hours"`
}

func (p RequestBodyLimitPolicy) Normalize() RequestBodyLimitPolicy {
	if p.TTLHours < 0 {
		p.TTLHours = 0
	}
	return p
}

func (r ProtocolConversionRule) IsChannelEnabled(channelID int, channelType int) bool {
	if !r.Enabled {
		return false
	}
	if r.AllChannels {
		return true
	}

	if channelID > 0 && len(r.ChannelIDs) > 0 && slices.Contains(r.ChannelIDs, channelID) {
		return true
	}
	if channelType > 0 && len(r.ChannelTypes) > 0 && slices.Contains(r.ChannelTypes, channelType) {
		return true
	}
	return false
}

func (p ChatCompletionsToResponsesPolicy) HasRules() bool {
	return len(p.Rules) > 0
}

func (p ChatCompletionsToResponsesPolicy) LegacyRule() ProtocolConversionRule {
	return ProtocolConversionRule{
		Name:           "legacy-chat-completions-to-responses",
		Enabled:        p.Enabled,
		SourceEndpoint: ProtocolEndpointChatCompletions,
		TargetEndpoint: ProtocolEndpointResponses,
		AllChannels:    p.AllChannels,
		ChannelIDs:     append([]int(nil), p.ChannelIDs...),
		ChannelTypes:   append([]int(nil), p.ChannelTypes...),
		ModelPatterns:  append([]string(nil), p.ModelPatterns...),
	}
}

type GlobalSettings struct {
	PassThroughRequestEnabled bool     `json:"pass_through_request_enabled"`
	ThinkingModelBlacklist    []string `json:"thinking_model_blacklist"`
	// EffortTailModelIDs lists real model IDs that sit inside the GPT/o-series
	// family whitelist but whose names already end in an effort word.
	EffortTailModelIDs               []string                         `json:"effort_tail_model_ids"`
	ChatCompletionsToResponsesPolicy ChatCompletionsToResponsesPolicy `json:"chat_completions_to_responses_policy"`
	RequestBodyLimitPolicy           RequestBodyLimitPolicy           `json:"request_body_limit_policy"`
}

// 默认配置
var defaultOpenaiSettings = GlobalSettings{
	PassThroughRequestEnabled: false,
	ThinkingModelBlacklist: []string{
		"moonshotai/kimi-k2-thinking",
		"kimi-k2-thinking",
	},
	EffortTailModelIDs: []string{
		"gpt-5.1-codex-max",
		"qwen-image-edit-max",
		"qwen-max",
		"stable-diffusion-3-medium",
		"yi-medium",
	},
	ChatCompletionsToResponsesPolicy: ChatCompletionsToResponsesPolicy{
		Enabled:     false,
		AllChannels: true,
	},
	RequestBodyLimitPolicy: RequestBodyLimitPolicy{
		Enabled:  false,
		TTLHours: 0,
	},
}

// 全局实例
var globalSettings = defaultOpenaiSettings

func init() {
	// 注册到全局配置管理器
	config.GlobalConfig.Register("global", &globalSettings)
}

func GetGlobalSettings() *GlobalSettings {
	return &globalSettings
}

// readGlobalSettings 在配置管理器读锁内把当前配置交给 fn。直接读包级变量
// 会与管理端 Update 构成数据竞争；写入方发布的是全新的切片/映射，旧对象
// 替换后不再被改写，因此把切片头复制出去后在锁外读取是安全的。
func readGlobalSettings(fn func(*GlobalSettings)) {
	if fn == nil {
		return
	}
	applied := config.GlobalConfig.ReadLive("global", func(cfg interface{}) {
		if settings, ok := cfg.(*GlobalSettings); ok && settings != nil {
			fn(settings)
		}
	})
	if !applied {
		fn(&globalSettings)
	}
}

// GlobalSettingsSnapshot 返回当前全局配置的浅拷贝。slice 字段的底层数组在
// 发布后不再被改写，浅拷贝足以让调用方在锁外安全读取。
func GlobalSettingsSnapshot() GlobalSettings {
	var snapshot GlobalSettings
	readGlobalSettings(func(settings *GlobalSettings) {
		snapshot = *settings
	})
	return snapshot
}

func GetRequestBodyLimitPolicy() RequestBodyLimitPolicy {
	var policy RequestBodyLimitPolicy
	readGlobalSettings(func(settings *GlobalSettings) {
		policy = settings.RequestBodyLimitPolicy
	})
	return policy.Normalize()
}

func ValidateAndNormalizeRequestBodyLimitPolicy(policy *RequestBodyLimitPolicy) error {
	if policy == nil {
		return nil
	}
	if policy.TTLHours < 0 {
		return fmt.Errorf("请求体限制记录有效期不能小于 0")
	}
	return nil
}

func NormalizeRequestBodyLimitPolicyJSON(raw string) (string, error) {
	policyRaw := strings.TrimSpace(raw)
	if policyRaw == "" {
		policyRaw = "{}"
	}

	var policy RequestBodyLimitPolicy
	if err := common.UnmarshalJsonStr(policyRaw, &policy); err != nil {
		return "", fmt.Errorf("请求体限制策略 JSON 解析失败: %w", err)
	}
	if err := ValidateAndNormalizeRequestBodyLimitPolicy(&policy); err != nil {
		return "", err
	}

	bytes, err := common.Marshal(policy.Normalize())
	if err != nil {
		return "", fmt.Errorf("请求体限制策略 JSON 序列化失败: %w", err)
	}
	return string(bytes), nil
}

// thinkingBlacklistRegexPrefix 标记思考等级黑名单里的正则条目。
const thinkingBlacklistRegexPrefix = "re:"

type thinkingBlacklistCompiled struct {
	source  string
	exact   []string
	regexes []*regexp.Regexp
}

var (
	thinkingBlacklistMu    sync.RWMutex
	thinkingBlacklistCache thinkingBlacklistCompiled
)

// compiledThinkingBlacklist 编译并缓存思考等级黑名单。ShouldPreserveThinkingSuffix
// 被多个每请求路径调用（relay_info 构造、各通道 adaptor、填充器、等级尾缀解析），
// 逐次调用重新 regexp.Compile 会把正则编译成本压到每个请求一次（实测
// compile+match 5.7µs/次，命中已编译正则 0.9µs/次）。缓存以条目拼出的 source
// key 判定失效；与上游 upstream/main:setting/model_setting/global.go:96 的
// compiledThinkingBlacklist 同形，差别是条目本身在配置管理器读锁内取。
// 返回的切片与正则在发布后不再改写，调用方只读。
func compiledThinkingBlacklist() ([]string, []*regexp.Regexp) {
	var key string
	readGlobalSettings(func(settings *GlobalSettings) {
		key = strings.Join(settings.ThinkingModelBlacklist, "\x00")
	})

	thinkingBlacklistMu.RLock()
	if thinkingBlacklistCache.source == key {
		exact, regexes := thinkingBlacklistCache.exact, thinkingBlacklistCache.regexes
		thinkingBlacklistMu.RUnlock()
		return exact, regexes
	}
	thinkingBlacklistMu.RUnlock()

	thinkingBlacklistMu.Lock()
	defer thinkingBlacklistMu.Unlock()
	if thinkingBlacklistCache.source == key {
		return thinkingBlacklistCache.exact, thinkingBlacklistCache.regexes
	}

	// 未命中：在同一个读锁内重新取条目并重算 key，保证缓存内容与 source 一致
	// （上面算 key 与这里取条目之间黑名单可能已被改写）。
	var entries []string
	readGlobalSettings(func(settings *GlobalSettings) {
		entries = append([]string(nil), settings.ThinkingModelBlacklist...)
		key = strings.Join(entries, "\x00")
	})

	exact := make([]string, 0, len(entries))
	regexes := make([]*regexp.Regexp, 0, len(entries))
	for _, entry := range entries {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if after, ok := strings.CutPrefix(entry, thinkingBlacklistRegexPrefix); ok {
			if after == "" {
				continue
			}
			re, err := regexp.Compile(after)
			if err != nil {
				continue
			}
			regexes = append(regexes, re)
			continue
		}
		exact = append(exact, entry)
	}
	thinkingBlacklistCache = thinkingBlacklistCompiled{source: key, exact: exact, regexes: regexes}
	return exact, regexes
}

// ShouldPreserveThinkingSuffix 判断模型是否配置为保留 thinking/-nothinking/-low/-high/-medium 后缀。
// 与 EffortTailModelIDs 同口径：对请求名（完整名）与它的去命名空间裸名做匹配——
// 裸名条目因此同时覆盖带命名空间前缀的同一模型；反过来，带命名空间的条目只覆盖
// 同名请求，不会命中裸名请求（填充器路径经 ParseLegacyModelSuffix 拆命名空间后按
// 裸名查，OpenAI chat/responses 适配器按完整名查，只认一种形式时同一个模型在两条
// 路径上一留一裁）；以 re: 开头的条目按 Go 正则对两种名字形式匹配。尾随斜杠产生的
// 空裸名不参与判定。
func ShouldPreserveThinkingSuffix(modelName string) bool {
	target := strings.TrimSpace(modelName)
	if target == "" {
		return false
	}
	bare := target
	if slash := strings.LastIndex(target, "/"); slash >= 0 {
		bare = target[slash+1:]
	}
	exact, regexes := compiledThinkingBlacklist()
	if slices.Contains(exact, target) || bare != target && slices.Contains(exact, bare) {
		return true
	}
	for _, re := range regexes {
		if re.MatchString(target) || bare != target && bare != "" && re.MatchString(bare) {
			return true
		}
	}
	return false
}

// ShouldPreserveEffortTail reports whether modelName is a real model ID whose
// name already ends in an effort word. Entries match the complete name and the
// de-namespaced bare name.
func ShouldPreserveEffortTail(modelName string) bool {
	target := strings.TrimSpace(modelName)
	if target == "" {
		return false
	}
	bare := target
	if slash := strings.LastIndex(target, "/"); slash >= 0 {
		bare = target[slash+1:]
	}

	found := false
	readGlobalSettings(func(settings *GlobalSettings) {
		for _, entry := range settings.EffortTailModelIDs {
			entry = strings.TrimSpace(entry)
			if entry == "" {
				continue
			}
			if entry == target || entry == bare {
				found = true
				return
			}
		}
	})
	return found
}

func normalizeProtocolEndpoint(endpoint string) string {
	switch strings.ToLower(strings.TrimSpace(endpoint)) {
	case "openai", "chat", "chat_completions", "chat-completions", "/v1/chat/completions":
		return ProtocolEndpointChatCompletions
	case "responses", "response", "openai-response", "openai-responses", "/v1/responses":
		return ProtocolEndpointResponses
	default:
		return strings.ToLower(strings.TrimSpace(endpoint))
	}
}

func normalizePositiveIntList(values []int) []int {
	if len(values) == 0 {
		return nil
	}
	result := make([]int, 0, len(values))
	seen := make(map[int]struct{}, len(values))
	for _, value := range values {
		if value <= 0 {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}

func validatePositiveIntList(label string, values []int) error {
	for _, value := range values {
		if value <= 0 {
			return fmt.Errorf("%s 必须是正整数", label)
		}
	}
	return nil
}

func normalizeStringList(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	result := make([]string, 0, len(values))
	for _, value := range values {
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			continue
		}
		result = append(result, trimmed)
	}
	return result
}

func normalizeUniqueStringList(values []string) []string {
	normalized := normalizeStringList(values)
	if len(normalized) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(normalized))
	result := make([]string, 0, len(normalized))
	for _, value := range normalized {
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}

func validateRegexList(label string, values []string) error {
	for _, value := range values {
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			continue
		}
		if _, err := regexp.Compile(trimmed); err != nil {
			return fmt.Errorf("%s 正则不合法: %s", label, trimmed)
		}
	}
	return nil
}

func ValidateAndNormalizeChatCompletionsToResponsesPolicy(policy *ChatCompletionsToResponsesPolicy) error {
	if policy == nil {
		return nil
	}

	if err := validatePositiveIntList("顶层 channel_ids", policy.ChannelIDs); err != nil {
		return err
	}
	if err := validatePositiveIntList("顶层 channel_types", policy.ChannelTypes); err != nil {
		return err
	}
	if err := validateRegexList("顶层 model_patterns", policy.ModelPatterns); err != nil {
		return err
	}
	policy.ChannelIDs = normalizePositiveIntList(policy.ChannelIDs)
	policy.ChannelTypes = normalizePositiveIntList(policy.ChannelTypes)
	policy.ModelPatterns = normalizeStringList(policy.ModelPatterns)

	if len(policy.Rules) == 0 {
		return nil
	}

	for i := range policy.Rules {
		rule := &policy.Rules[i]
		rule.Name = strings.TrimSpace(rule.Name)
		rule.SourceEndpoint = normalizeProtocolEndpoint(rule.SourceEndpoint)
		rule.TargetEndpoint = normalizeProtocolEndpoint(rule.TargetEndpoint)
		if err := validatePositiveIntList(fmt.Sprintf("规则 #%d channel_ids", i+1), rule.ChannelIDs); err != nil {
			return err
		}
		if err := validatePositiveIntList(fmt.Sprintf("规则 #%d channel_types", i+1), rule.ChannelTypes); err != nil {
			return err
		}
		if err := validateRegexList(fmt.Sprintf("规则 #%d model_patterns", i+1), rule.ModelPatterns); err != nil {
			return err
		}
		rule.ChannelIDs = normalizePositiveIntList(rule.ChannelIDs)
		rule.ChannelTypes = normalizePositiveIntList(rule.ChannelTypes)
		rule.ModelPatterns = normalizeStringList(rule.ModelPatterns)

		switch rule.SourceEndpoint {
		case ProtocolEndpointChatCompletions, ProtocolEndpointResponses:
		default:
			return fmt.Errorf("规则 #%d 源协议不支持: %s", i+1, rule.SourceEndpoint)
		}
		switch rule.TargetEndpoint {
		case ProtocolEndpointChatCompletions, ProtocolEndpointResponses:
		default:
			return fmt.Errorf("规则 #%d 目标协议不支持: %s", i+1, rule.TargetEndpoint)
		}
		if rule.SourceEndpoint == rule.TargetEndpoint {
			return fmt.Errorf("规则 #%d 源协议和目标协议不能相同", i+1)
		}
		if rule.Options != nil && rule.Options.EnableCustomToolBridge &&
			(rule.SourceEndpoint != ProtocolEndpointResponses || rule.TargetEndpoint != ProtocolEndpointChatCompletions) {
			return fmt.Errorf("规则 #%d enable_custom_tool_bridge 仅支持 responses 到 chat_completions", i+1)
		}
		if rule.Options != nil && rule.Options.OnlyWhenToolBridgeRequired {
			if !rule.Options.EnableCustomToolBridge {
				return fmt.Errorf("规则 #%d only_when_tool_bridge_required 需要 enable_custom_tool_bridge", i+1)
			}
			if rule.SourceEndpoint != ProtocolEndpointResponses || rule.TargetEndpoint != ProtocolEndpointChatCompletions {
				return fmt.Errorf("规则 #%d only_when_tool_bridge_required 仅支持 responses 到 chat_completions", i+1)
			}
		}
		if rule.Options != nil {
			rule.Options.ToolBridgeTypes = normalizeUniqueStringList(rule.Options.ToolBridgeTypes)
			if len(rule.Options.ToolBridgeTypes) > 0 && !rule.Options.OnlyWhenToolBridgeRequired {
				return fmt.Errorf("规则 #%d tool_bridge_types 需要 only_when_tool_bridge_required", i+1)
			}
			for _, toolType := range rule.Options.ToolBridgeTypes {
				switch toolType {
				case ProtocolToolBridgeTypeFunction,
					ProtocolToolBridgeTypeCustom,
					ProtocolToolBridgeTypeNamespace,
					ProtocolToolBridgeTypeToolSearch:
				default:
					return fmt.Errorf("规则 #%d tool_bridge_types 不支持: %s", i+1, toolType)
				}
			}
		}
	}

	return nil
}

func ChatCompletionsToResponsesPolicyWarnings(policy ChatCompletionsToResponsesPolicy, passThroughEnabled bool) []string {
	var warnings []string
	rules := policy.Rules
	if len(rules) == 0 {
		rules = []ProtocolConversionRule{policy.LegacyRule()}
	}

	if !policy.Enabled && len(rules) > 0 {
		warnings = append(warnings, "协议转换总开关已关闭，所有规则不会参与匹配")
	}
	for i, rule := range rules {
		label := fmt.Sprintf("规则 #%d", i+1)
		if strings.TrimSpace(rule.Name) != "" {
			label = strings.TrimSpace(rule.Name)
		}
		if !rule.Enabled {
			warnings = append(warnings, fmt.Sprintf("%s 已停用，不会参与匹配", label))
		}
		if !rule.AllChannels && len(rule.ChannelIDs) == 0 && len(rule.ChannelTypes) == 0 {
			warnings = append(warnings, fmt.Sprintf("%s 渠道范围为空，不会命中", label))
		}
	}
	if passThroughEnabled && len(rules) > 0 {
		warnings = append(warnings, "全局请求透传已开启，协议转换运行时会被跳过")
	}
	return warnings
}

var protocolPolicyKnownFields = []string{
	"enabled",
	"all_channels",
	"channel_ids",
	"channel_types",
	"model_patterns",
}

var protocolRuleKnownFields = []string{
	"name",
	"enabled",
	"source_endpoint",
	"target_endpoint",
	"all_channels",
	"channel_ids",
	"channel_types",
	"model_patterns",
}

var protocolOptionsKnownFields = []string{
	"enable_custom_tool_bridge",
	"only_when_tool_bridge_required",
	"tool_bridge_types",
}

func replaceKnownRawFields(dst map[string]common.RawMessage, src map[string]common.RawMessage, keys []string) {
	for _, key := range keys {
		if value, ok := src[key]; ok {
			dst[key] = value
		} else {
			delete(dst, key)
		}
	}
}

func rawObjectFromBytes(data []byte) map[string]common.RawMessage {
	var out map[string]common.RawMessage
	if err := common.Unmarshal(data, &out); err != nil || out == nil {
		return map[string]common.RawMessage{}
	}
	return out
}

func rawObjectFromMessage(data common.RawMessage) map[string]common.RawMessage {
	return rawObjectFromBytes(data)
}

func normalizeProtocolRuleOptionsRaw(originalRule map[string]common.RawMessage, normalizedRule map[string]common.RawMessage) error {
	originalOptions, hadOriginalOptions := originalRule["options"]
	normalizedOptions, hasNormalizedOptions := normalizedRule["options"]
	if !hadOriginalOptions && !hasNormalizedOptions {
		return nil
	}

	optionsRaw := rawObjectFromMessage(originalOptions)
	normalizedOptionsRaw := rawObjectFromMessage(normalizedOptions)
	replaceKnownRawFields(optionsRaw, normalizedOptionsRaw, protocolOptionsKnownFields)
	if len(optionsRaw) == 0 {
		delete(originalRule, "options")
		return nil
	}

	encoded, err := common.Marshal(optionsRaw)
	if err != nil {
		return fmt.Errorf("策略规则 options 序列化失败: %w", err)
	}
	originalRule["options"] = encoded
	return nil
}

func rawTrimmedString(data common.RawMessage) (string, bool) {
	var value string
	if err := common.Unmarshal(data, &value); err != nil {
		return "", false
	}
	return strings.TrimSpace(value), true
}

func rawNormalizedProtocolField(data common.RawMessage, key string) (string, bool) {
	value, ok := rawTrimmedString(data)
	if !ok {
		return "", false
	}
	if key == "source_endpoint" || key == "target_endpoint" {
		return normalizeProtocolEndpoint(value), true
	}
	return value, true
}

func rawProtocolFieldsEqual(left common.RawMessage, right common.RawMessage, key string) bool {
	leftValue, leftOk := rawNormalizedProtocolField(left, key)
	rightValue, rightOk := rawNormalizedProtocolField(right, key)
	return leftOk && rightOk && leftValue == rightValue
}

func rawNamePresenceMatches(originalValue common.RawMessage, hasOriginal bool, normalizedValue common.RawMessage, hasNormalized bool) bool {
	if hasOriginal == hasNormalized {
		return true
	}
	if hasOriginal {
		originalName, ok := rawTrimmedString(originalValue)
		return ok && originalName == ""
	}
	normalizedName, ok := rawTrimmedString(normalizedValue)
	return ok && normalizedName == ""
}

func protocolRuleIdentityMatches(originalRule map[string]common.RawMessage, normalizedRule map[string]common.RawMessage) bool {
	for _, key := range []string{"name", "source_endpoint", "target_endpoint"} {
		originalValue, hasOriginal := originalRule[key]
		normalizedValue, hasNormalized := normalizedRule[key]
		if !hasOriginal && !hasNormalized {
			continue
		}
		if key == "name" && hasOriginal != hasNormalized {
			if !rawNamePresenceMatches(originalValue, hasOriginal, normalizedValue, hasNormalized) {
				return false
			}
			continue
		}
		if hasOriginal != hasNormalized {
			return false
		}
		if !rawProtocolFieldsEqual(originalValue, normalizedValue, key) {
			return false
		}
	}
	return true
}

func findOriginalProtocolRule(
	originalRules []common.RawMessage,
	usedOriginalRules []bool,
	normalizedRule map[string]common.RawMessage,
	preferredIndex int,
) map[string]common.RawMessage {
	if preferredIndex < len(originalRules) && !usedOriginalRules[preferredIndex] {
		originalRule := rawObjectFromMessage(originalRules[preferredIndex])
		if protocolRuleIdentityMatches(originalRule, normalizedRule) {
			usedOriginalRules[preferredIndex] = true
			return originalRule
		}
	}
	for index, originalRuleRaw := range originalRules {
		if usedOriginalRules[index] {
			continue
		}
		originalRule := rawObjectFromMessage(originalRuleRaw)
		if protocolRuleIdentityMatches(originalRule, normalizedRule) {
			usedOriginalRules[index] = true
			return originalRule
		}
	}
	return map[string]common.RawMessage{}
}

func normalizeProtocolRulesRaw(original map[string]common.RawMessage, normalized map[string]common.RawMessage) error {
	normalizedRulesRaw, ok := normalized["rules"]
	if !ok {
		delete(original, "rules")
		return nil
	}

	var originalRules []common.RawMessage
	if raw, ok := original["rules"]; ok {
		_ = common.Unmarshal(raw, &originalRules)
	}
	var normalizedRules []common.RawMessage
	if err := common.Unmarshal(normalizedRulesRaw, &normalizedRules); err != nil {
		return err
	}

	mergedRules := make([]map[string]common.RawMessage, 0, len(normalizedRules))
	usedOriginalRules := make([]bool, len(originalRules))
	for i, normalizedRuleRaw := range normalizedRules {
		normalizedRule := rawObjectFromMessage(normalizedRuleRaw)
		originalRule := findOriginalProtocolRule(originalRules, usedOriginalRules, normalizedRule, i)
		replaceKnownRawFields(originalRule, normalizedRule, protocolRuleKnownFields)
		if err := normalizeProtocolRuleOptionsRaw(originalRule, normalizedRule); err != nil {
			return err
		}
		mergedRules = append(mergedRules, originalRule)
	}

	encoded, err := common.Marshal(mergedRules)
	if err != nil {
		return err
	}
	original["rules"] = encoded
	return nil
}

func validateProtocolRuleOptionsRaw(policy map[string]common.RawMessage) error {
	rulesRaw, ok := policy["rules"]
	if !ok {
		return nil
	}

	var rules []map[string]common.RawMessage
	if err := common.Unmarshal(rulesRaw, &rules); err != nil {
		return fmt.Errorf("策略 rules 必须是对象数组: %w", err)
	}
	for i, rule := range rules {
		if rule == nil {
			return fmt.Errorf("规则 #%d 不能为 null", i+1)
		}
		optionsRaw, ok := rule["options"]
		if !ok {
			continue
		}
		var options map[string]common.RawMessage
		if err := common.Unmarshal(optionsRaw, &options); err != nil || options == nil {
			return fmt.Errorf("规则 #%d options 必须是对象（不接受 null）", i+1)
		}
	}
	return nil
}

func NormalizeChatCompletionsToResponsesPolicyJSON(raw string) (string, error) {
	policyRaw := strings.TrimSpace(raw)
	if policyRaw == "" {
		policyRaw = "{}"
	}

	var original map[string]common.RawMessage
	if err := common.UnmarshalJsonStr(policyRaw, &original); err != nil {
		return "", fmt.Errorf("策略 JSON 解析失败: %w", err)
	}
	if original == nil {
		original = map[string]common.RawMessage{}
	}
	if err := validateProtocolRuleOptionsRaw(original); err != nil {
		return "", err
	}

	var policy ChatCompletionsToResponsesPolicy
	if err := common.UnmarshalJsonStr(policyRaw, &policy); err != nil {
		return "", fmt.Errorf("策略 JSON 解析失败: %w", err)
	}
	if err := ValidateAndNormalizeChatCompletionsToResponsesPolicy(&policy); err != nil {
		return "", err
	}

	bytes, err := common.Marshal(policy)
	if err != nil {
		return "", fmt.Errorf("策略 JSON 序列化失败: %w", err)
	}

	normalized := rawObjectFromBytes(bytes)
	if err := normalizeProtocolRulesRaw(original, normalized); err != nil {
		return "", fmt.Errorf("策略 rules 序列化失败: %w", err)
	}
	replaceKnownRawFields(original, normalized, protocolPolicyKnownFields)

	mergedBytes, err := common.Marshal(original)
	if err != nil {
		return "", fmt.Errorf("策略 JSON 序列化失败: %w", err)
	}
	return string(mergedBytes), nil
}
