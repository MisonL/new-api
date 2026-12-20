package operation_setting

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

// ---------------------------------------------------------------------------
// 内置搜索设置（AI 工具客户端的网关自建搜索）
// DB 键前缀: search_setting.
//
// 设计依据 docs/architecture/ai-tools-search-support-plan-v2.md §3.2/§3.9。
// 该模块只描述配置与校验，后端调用与计费在 service/search 与
// service/search_billing.go。
// ---------------------------------------------------------------------------

const ConfigName = "search_setting"

// 数值边界。timeout_ms 与 total_timeout_ms 各自独立校验：总预算是硬上限，
// 不要求 >= 单后端超时（45s 的模型内置后端在默认 30s 总预算下最多用剩余预算，
// 与 dsh 一致）。
const (
	MinTimeoutMs             = 500
	MaxTimeoutMs             = 60000
	MinTotalTimeoutMs        = 1000
	MaxTotalTimeoutMs        = 120000
	MinMaxResults            = 1
	MaxMaxResults            = 20
	MinMaxFetchChars         = 1
	MaxMaxFetchChars         = 60000
	MinFetchTimeoutMs        = 1000
	MaxFetchTimeoutMs        = 60000
	MinCacheTTLMinutes       = 0
	MaxCacheTTLMinutes       = 5
	DefaultCacheTTLMinutes   = 5
	MinMultiMaxEngines       = 1
	MaxMultiMaxEngines       = 10
	DefaultMultiMaxEngines   = 3
	DefaultTimeoutMs         = 30000
	DefaultTotalTimeoutMs    = 30000
	DefaultMaxResults        = 8
	DefaultMaxFetchChars     = 20000
	DefaultFetchTimeoutMs    = 15000
	DefaultLanguage          = "zh"
	DefaultProvider          = "searxng"
	DefaultBillingToolName   = "web_search"
	DefaultSearxngMode       = "local"
	DefaultZhipuEngine       = "search_pro"
	DefaultMetasoScope       = "webpage"
	DefaultBingMarket        = "zh-CN"
	DefaultUnmatchedToolMode = "reject"
)

// virtualProviderAuto / virtualProviderMulti 是编排层的虚拟模式，不是 Provider，
// 不得出现在 providers / provider_order / disabled_providers 之外的清单里。
const (
	ProviderAuto  = "auto"
	ProviderMulti = "multi"
)

// FailureClass 是回退链的失败类别（§3.9.3）。config 侧只校验取值集合，
// 判定逻辑在 service/search/fallback.go。
var FallbackClasses = []string{"quota", "auth", "bot-wall", "transient", "invalid-response", "unknown"}

// PlatformIDs 是平台搜索的 10 个平台 id。默认 platforms 为空即全部禁用，
// 避免未经管理员同意就向第三方平台发请求。
var PlatformIDs = []string{"github", "v2ex", "bilibili", "reddit", "hn", "stackoverflow", "wikipedia", "npm", "youtube", "vimeo"}

// 首批免费/免 key 后端。
var firstBatchProviders = []string{"searxng", "bing", "ddg", "ddg_lite", "anysearch", "exa", "tavily", "keenable", "firecrawl", "parallel"}

// 付费后端（tinyfish 有匿名档，仍需管理员显式启用）。
var paidProviders = []string{"perplexity", "deepseek_official", "kimi", "aliyun", "doubao", "baidu", "bocha", "zhipu", "metaso", "zhihu_global", "zhihu_site", "you", "serpbase", "serply", "tinyfish"}

// ModelBuiltinProviders 是模型内置搜索引擎，显式专用：永不进入 auto/multi 默认集，
// 也不得写进 provider_order（调用上游模型产生 token 成本，只有显式指定才发请求）。
var ModelBuiltinProviders = []string{"openai", "gemini", "claude", "grok"}

var (
	envNamePattern         = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)
	bingMarketPat          = regexp.MustCompile(`^[a-z]{2}(-[A-Z]{2})?$`)
	ddgRegionPat           = regexp.MustCompile(`^[a-z]{2}-[a-z]{2}$`)
	isoAlpha2Pat           = regexp.MustCompile(`^[A-Za-z]{2}$`)
	safeSearchValues       = []string{"off", "moderate", "strict"}
	unmatchedPolicies      = []string{"reject", "strip"}
	searxngModes           = []string{"local", "custom", "public"}
	perplexitySearchTypes  = []string{"web", "fast"}
	maxPerplexityLanguages = 20
)

// SearchProviderSetting 是单个后端的配置。密钥一律不入库：credential_env 只存
// 环境变量名，实际取值在调用时 os.Getenv。
type SearchProviderSetting struct {
	CredentialEnv   string   `json:"credential_env"`
	Endpoint        string   `json:"endpoint"`
	Endpoints       []string `json:"endpoints"`
	SearxngMode     string   `json:"searxng_mode"`
	SearxngLanguage string   `json:"searxng_language"`
	BingMarket      string   `json:"bing_market"`
	Region          string   `json:"region"`
	SafeSearch      string   `json:"safe_search"`
	Model           string   `json:"model"`
	BaseURL         string   `json:"base_url"`
	ZhipuEngine     string   `json:"zhipu_engine"`
	MetasoScope     string   `json:"metaso_scope"`
	// perplexity 专用可选参数（方案 §3.9.1）。search_type 只开放 web/fast；
	// country 是 ISO 3166-1 alpha-2；search_language_filter 是 ISO 639-1 语言码。
	SearchType           string   `json:"search_type"`
	Country              string   `json:"country"`
	SearchLanguageFilter []string `json:"search_language_filter"`
}

type SearchSetting struct {
	Enabled                 bool                             `json:"enabled"`
	Provider                string                           `json:"provider"`
	ProviderOrder           []string                         `json:"provider_order"`
	DisabledProviders       []string                         `json:"disabled_providers"`
	Providers               map[string]SearchProviderSetting `json:"providers"`
	FallbackOn              []string                         `json:"fallback_on"`
	TimeoutMs               int                              `json:"timeout_ms"`
	TotalTimeoutMs          int                              `json:"total_timeout_ms"`
	MaxResults              int                              `json:"max_results"`
	MaxFetchChars           int                              `json:"max_fetch_chars"`
	FetchAllowPrivate       bool                             `json:"fetch_allow_private"`
	FetchTimeoutMs          int                              `json:"fetch_timeout_ms"`
	FetchCookieEnabled      bool                             `json:"fetch_cookie_enabled"`
	FetchCookieGroups       []string                         `json:"fetch_cookie_groups"`
	FetchUserAgent          string                           `json:"fetch_user_agent"`
	FetchReferer            string                           `json:"fetch_referer"`
	FetchCookieMapEnv       string                           `json:"fetch_cookie_map_env"`
	CacheEnabled            bool                             `json:"cache_enabled"`
	ExplicitEngineAllowlist []string                         `json:"explicit_engine_allowlist"`
	CacheTTLMinutes         int                              `json:"cache_ttl_minutes"`
	MultiMaxEngines         int                              `json:"multi_max_engines"`
	Platforms               []string                         `json:"platforms"`
	Language                string                           `json:"language"`
	AllowFetch              bool                             `json:"allow_fetch"`
	EnableSearchAPI         bool                             `json:"enable_search_api"`
	EnableVideoSearch       bool                             `json:"enable_video_search"`
	EnableCodingEndpoints   bool                             `json:"enable_coding_endpoints"`
	EnableWorkerEndpoints   bool                             `json:"enable_worker_endpoints"`
	EnableCodexStandalone   bool                             `json:"enable_codex_standalone"`
	EnableAnthropicSidecar  bool                             `json:"enable_anthropic_sidecar"`
	BillingToolName         string                           `json:"billing_tool_name"`
	UnmatchedToolPolicy     string                           `json:"unmatched_tool_policy"`
}

var searchSetting = SearchSetting{
	Enabled:           false,
	Provider:          DefaultProvider,
	ProviderOrder:     []string{},
	DisabledProviders: []string{},
	Providers:         map[string]SearchProviderSetting{},
	// FallbackOn 默认六类全开；显式保存为 [] 才是"任何失败立即中止"，
	// 因此运行时必须区分 nil 与空切片（EffectiveFallbackOn）。
	FallbackOn:              append([]string(nil), FallbackClasses...),
	TimeoutMs:               DefaultTimeoutMs,
	TotalTimeoutMs:          DefaultTotalTimeoutMs,
	MaxResults:              DefaultMaxResults,
	MaxFetchChars:           DefaultMaxFetchChars,
	FetchAllowPrivate:       false,
	FetchTimeoutMs:          DefaultFetchTimeoutMs,
	FetchCookieEnabled:      false,
	FetchCookieGroups:       []string{},
	FetchCookieMapEnv:       "",
	CacheEnabled:            false,
	ExplicitEngineAllowlist: []string{},
	CacheTTLMinutes:         DefaultCacheTTLMinutes,
	MultiMaxEngines:         DefaultMultiMaxEngines,
	Platforms:               []string{},
	Language:                DefaultLanguage,
	BillingToolName:         DefaultBillingToolName,
	UnmatchedToolPolicy:     DefaultUnmatchedToolMode,
}

func init() {
	config.GlobalConfig.Register(ConfigName, &searchSetting)
}

// GetSearchSetting 返回当前搜索设置的浅拷贝。直接读包级变量会与管理端写入构成
// 数据竞争（providers/platforms 等切片与 map 由 updateConfigFromMap 整体替换）。
func GetSearchSetting() SearchSetting {
	if snapshot, ok := config.SnapshotOf[SearchSetting](ConfigName); ok {
		return snapshot
	}
	return searchSetting
}

// EffectiveFallbackOn 把 nil 视为"六类全开"，把显式空切片视为"任何失败立即中止"。
// 配置管理器只会写入调用方提供的 JSON，字段缺失时保持默认（六类），显式 []
// 则原样发布为空切片。
func EffectiveFallbackOn(classes []string) map[string]bool {
	set := make(map[string]bool, len(classes))
	if classes == nil {
		for _, c := range FallbackClasses {
			set[c] = true
		}
		return set
	}
	for _, c := range classes {
		set[c] = true
	}
	return set
}

// ---------------------------------------------------------------------------
// 后端 id 与字段白名单
// ---------------------------------------------------------------------------

// AllProviderIDs 返回全部 29 个后端 id（不含 auto/multi 虚拟模式）。
func AllProviderIDs() []string {
	ids := make([]string, 0, len(firstBatchProviders)+len(paidProviders)+len(ModelBuiltinProviders))
	ids = append(ids, firstBatchProviders...)
	ids = append(ids, paidProviders...)
	ids = append(ids, ModelBuiltinProviders...)
	return ids
}

// ChainProviderIDs 返回可写进 provider_order 的 25 个后端 id（排除模型内置）。
func ChainProviderIDs() []string {
	ids := make([]string, 0, len(firstBatchProviders)+len(paidProviders))
	ids = append(ids, firstBatchProviders...)
	ids = append(ids, paidProviders...)
	return ids
}

func IsKnownProvider(id string) bool {
	for _, v := range AllProviderIDs() {
		if v == id {
			return true
		}
	}
	return false
}

func IsModelBuiltinProvider(id string) bool {
	for _, v := range ModelBuiltinProviders {
		if v == id {
			return true
		}
	}
	return false
}

func isKnownPlatform(id string) bool {
	for _, v := range PlatformIDs {
		if v == id {
			return true
		}
	}
	return false
}

// IsKnownPlatform 报告平台 id 是否在 10 个平台清单内（搜索包与 handler 校验用）。
func IsKnownPlatform(id string) bool {
	return isKnownPlatform(id)
}

// providerFieldWhitelist 决定每个后端允许出现的配置字段。字段出现在不允许的
// 后端上会被拒绝：拼错后端或把 searxng 的 endpoint 写到别处，都会静默失效，
// 不如在保存时报错。
var providerFieldWhitelist = map[string]map[string]bool{
	"searxng":           fieldSet("credential_env", "endpoint", "endpoints", "searxng_mode", "searxng_language"),
	"bing":              fieldSet("credential_env", "bing_market", "safe_search"),
	"ddg":               fieldSet("credential_env", "region", "safe_search"),
	"ddg_lite":          fieldSet("credential_env", "safe_search"),
	"anysearch":         fieldSet("credential_env"),
	"exa":               fieldSet("credential_env"),
	"tavily":            fieldSet("credential_env"),
	"keenable":          fieldSet("credential_env"),
	"firecrawl":         fieldSet("credential_env"),
	"parallel":          fieldSet("credential_env"),
	"perplexity":        fieldSet("credential_env", "search_type", "country", "search_language_filter"),
	"deepseek_official": fieldSet("credential_env"),
	"kimi":              fieldSet("credential_env", "base_url"),
	"tinyfish":          fieldSet("credential_env"),
	"serpbase":          fieldSet("credential_env"),
	"serply":            fieldSet("credential_env"),
	"you":               fieldSet("credential_env"),
	"baidu":             fieldSet("credential_env"),
	"aliyun":            fieldSet("credential_env"),
	"zhihu_global":      fieldSet("credential_env"),
	"zhihu_site":        fieldSet("credential_env"),
	"zhipu":             fieldSet("credential_env", "zhipu_engine"),
	"bocha":             fieldSet("credential_env"),
	"metaso":            fieldSet("credential_env", "metaso_scope"),
	"doubao":            fieldSet("credential_env"),
	"openai":            fieldSet("credential_env", "model", "base_url"),
	"gemini":            fieldSet("credential_env", "model", "base_url"),
	"claude":            fieldSet("credential_env", "model", "base_url"),
	"grok":              fieldSet("credential_env", "model", "base_url"),
}

func fieldSet(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

// searchSettingFieldNames 是 configToMap 会导出的字段名集合，用于拒绝拼错的子键：
// updateConfigFromMap 对未知键静默忽略，坏值会永久生效不了。
func searchSettingFieldNames() map[string]bool {
	return map[string]bool{
		"enabled": true, "provider": true, "provider_order": true, "disabled_providers": true,
		"providers": true, "fallback_on": true, "timeout_ms": true, "total_timeout_ms": true,
		"max_results": true, "max_fetch_chars": true, "fetch_allow_private": true,
		"fetch_timeout_ms": true, "fetch_cookie_enabled": true, "fetch_cookie_groups": true,
		"fetch_user_agent": true, "fetch_referer": true, "fetch_cookie_map_env": true,
		"cache_enabled": true, "explicit_engine_allowlist": true, "cache_ttl_minutes": true,
		"multi_max_engines": true, "platforms": true, "language": true, "allow_fetch": true,
		"enable_search_api": true, "enable_video_search": true, "enable_coding_endpoints": true,
		"enable_worker_endpoints": true, "enable_codex_standalone": true,
		"enable_anthropic_sidecar": true, "billing_tool_name": true, "unmatched_tool_policy": true,
	}
}

// ---------------------------------------------------------------------------
// 单键校验与归一化（model/option.go 的 validateOptionValue / normalize 调用）
// ---------------------------------------------------------------------------

// ValidateValue 校验 search_setting.<field> 的取值（语法与范围，跨字段联动在
// ValidateSearchSettingSnapshot）。
func ValidateValue(field string, value string) error {
	_, err := NormalizeValue(field, value)
	return err
}

// NormalizeValue 校验并返回规范字符串。布尔与整数必须返回可直接 strconv 解析的
// 形式，否则 updateConfigFromMap 会在解析失败时跳过该字段，写库成功但配置不生效。
func NormalizeValue(field string, value string) (string, error) {
	if !searchSettingFieldNames()[field] {
		return "", fmt.Errorf("未知的搜索设置项 %s", field)
	}
	trimmed := strings.TrimSpace(value)
	switch field {
	case "enabled", "fetch_allow_private", "fetch_cookie_enabled", "cache_enabled",
		"allow_fetch", "enable_search_api", "enable_video_search", "enable_coding_endpoints",
		"enable_worker_endpoints", "enable_codex_standalone", "enable_anthropic_sidecar":
		parsed, err := strconv.ParseBool(trimmed)
		if err != nil {
			return "", fmt.Errorf("搜索设置 %s 必须是布尔值", field)
		}
		return strconv.FormatBool(parsed), nil
	case "provider":
		return trimmed, validateProviderField(trimmed)
	case "provider_order", "disabled_providers", "explicit_engine_allowlist", "fallback_on", "platforms", "fetch_cookie_groups":
		list, err := normalizeStringList(trimmed)
		if err != nil {
			return "", err
		}
		if err := validateStringList(field, list); err != nil {
			return "", err
		}
		return listToJSON(list)
	case "providers":
		if err := ValidateProvidersJSON(trimmed); err != nil {
			return "", err
		}
		return trimmed, nil
	case "timeout_ms":
		return normalizeIntRange(trimmed, MinTimeoutMs, MaxTimeoutMs, "单后端超时(ms)")
	case "total_timeout_ms":
		return normalizeIntRange(trimmed, MinTotalTimeoutMs, MaxTotalTimeoutMs, "回退链总预算(ms)")
	case "max_results":
		return normalizeIntRange(trimmed, MinMaxResults, MaxMaxResults, "搜索结果条数上限")
	case "max_fetch_chars":
		return normalizeIntRange(trimmed, MinMaxFetchChars, MaxMaxFetchChars, "抓取输出字符上限")
	case "fetch_timeout_ms":
		return normalizeIntRange(trimmed, MinFetchTimeoutMs, MaxFetchTimeoutMs, "抓取超时(ms)")
	case "cache_ttl_minutes":
		return normalizeIntRange(trimmed, MinCacheTTLMinutes, MaxCacheTTLMinutes, "搜索缓存 TTL(分钟)")
	case "multi_max_engines":
		return normalizeIntRange(trimmed, MinMultiMaxEngines, MaxMultiMaxEngines, "multi 并发引擎数")
	case "fetch_cookie_map_env":
		if trimmed == "" {
			return "", nil
		}
		if !envNamePattern.MatchString(trimmed) {
			return "", errors.New("fetch_cookie_map_env 必须是环境变量名（大写字母开头，仅大写字母/数字/下划线）")
		}
		return trimmed, nil
	case "billing_tool_name":
		if trimmed == "" {
			return "", errors.New("billing_tool_name 不能为空")
		}
		return trimmed, nil
	case "unmatched_tool_policy":
		if !oneOf(trimmed, unmatchedPolicies) {
			return "", fmt.Errorf("unmatched_tool_policy 必须是 %s 之一", strings.Join(unmatchedPolicies, "/"))
		}
		return trimmed, nil
	case "language", "fetch_user_agent", "fetch_referer":
		return trimmed, nil
	default:
		return trimmed, nil
	}
}

func validateProviderField(value string) error {
	if value == ProviderAuto || value == ProviderMulti {
		return nil
	}
	if !IsKnownProvider(value) {
		return fmt.Errorf("provider %s 不是已知搜索后端", value)
	}
	return nil
}

func normalizeStringList(value string) ([]string, error) {
	if value == "" {
		return []string{}, nil
	}
	var list []string
	if err := common.UnmarshalJsonStr(value, &list); err != nil {
		return nil, errors.New("该搜索设置项必须是字符串数组的 JSON")
	}
	out := make([]string, 0, len(list))
	for _, item := range list {
		trimmed := strings.TrimSpace(item)
		if trimmed == "" {
			return nil, errors.New("列表元素不能为空")
		}
		out = append(out, trimmed)
	}
	return out, nil
}

func listToJSON(list []string) (string, error) {
	if list == nil {
		list = []string{}
	}
	// updateConfigFromMap 对切片的 JSON 解码走 common.UnmarshalJsonStr；这里复用
	// common.Marshal 生成同一套转义结果，避免自己拼 JSON。
	bytes, err := common.Marshal(list)
	if err != nil {
		return "", errors.New("搜索设置列表无法序列化")
	}
	return string(bytes), nil
}

func validateStringList(field string, list []string) error {
	seen := make(map[string]bool, len(list))
	for _, item := range list {
		if seen[item] {
			return fmt.Errorf("%s 含重复元素 %s", field, item)
		}
		seen[item] = true
		switch field {
		case "provider_order":
			if item == ProviderAuto || item == ProviderMulti {
				return fmt.Errorf("provider_order 不能包含虚拟模式 %s", item)
			}
			if IsModelBuiltinProvider(item) {
				return fmt.Errorf("provider_order 不能包含显式专用后端 %s", item)
			}
			if !IsKnownProvider(item) {
				return fmt.Errorf("provider_order 含未知后端 %s", item)
			}
		case "disabled_providers", "explicit_engine_allowlist":
			if !IsKnownProvider(item) {
				return fmt.Errorf("%s 含未知后端 %s", field, item)
			}
		case "fallback_on":
			if !oneOf(item, FallbackClasses) {
				return fmt.Errorf("fallback_on 含未知失败类别 %s", item)
			}
		case "platforms":
			if !isKnownPlatform(item) {
				return fmt.Errorf("platforms 含未知平台 %s", item)
			}
		case "fetch_cookie_groups":
			if strings.ContainsAny(item, "*?,") {
				return fmt.Errorf("fetch_cookie_groups 不支持通配符: %s", item)
			}
		}
	}
	return nil
}

func oneOf(value string, options []string) bool {
	for _, o := range options {
		if o == value {
			return true
		}
	}
	return false
}

func normalizeIntRange(value string, min int, max int, name string) (string, error) {
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed < min || parsed > max {
		return "", fmt.Errorf("%s必须在 %d 到 %d 之间", name, min, max)
	}
	return strconv.Itoa(parsed), nil
}

// ---------------------------------------------------------------------------
// providers 逐后端配置校验
// ---------------------------------------------------------------------------

// ValidateProvidersJSON 校验 providers 的 JSON 原文。必须先按原始 key 逐层检查
// 再解码：common.Unmarshal 对未知字段默认忽略，拼错的后端 id 或字段名会静默丢失。
func ValidateProvidersJSON(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "null" {
		return errors.New("providers 必须是对象")
	}
	var entries map[string]map[string]interface{}
	if err := common.UnmarshalJsonStr(trimmed, &entries); err != nil {
		return errors.New("providers 必须是后端 id 到配置对象的映射")
	}
	for id, fields := range entries {
		if !IsKnownProvider(id) {
			return fmt.Errorf("providers 含未知后端 %s", id)
		}
		allowed, ok := providerFieldWhitelist[id]
		if !ok {
			return fmt.Errorf("后端 %s 缺少字段白名单", id)
		}
		for key, value := range fields {
			if !allowed[key] {
				return fmt.Errorf("后端 %s 不支持配置字段 %s", id, key)
			}
			if err := validateProviderFieldValue(id, key, value); err != nil {
				return err
			}
		}
		if _, hasMode := fields["searxng_mode"]; hasMode || id == "searxng" {
			if err := validateSearxngEntryShape(entries["searxng"]); err != nil {
				return err
			}
		}
	}
	// 二次解码到强类型：白名单检查保证不会丢字段，这一步保证类型可解析。
	var typed map[string]SearchProviderSetting
	if err := common.UnmarshalJsonStr(trimmed, &typed); err != nil {
		return errors.New("providers 字段类型不合法")
	}
	return nil
}

func validateProviderFieldValue(id string, key string, value interface{}) error {
	switch key {
	case "endpoints":
		list, ok := value.([]interface{})
		if !ok {
			return fmt.Errorf("后端 %s 的 endpoints 必须是字符串数组", id)
		}
		for _, item := range list {
			str, ok := item.(string)
			if !ok {
				return fmt.Errorf("后端 %s 的 endpoints 元素必须是字符串", id)
			}
			if err := validateEndpointURL("endpoints", str, false); err != nil {
				return err
			}
		}
	case "endpoint", "base_url":
		str, ok := value.(string)
		if !ok {
			return fmt.Errorf("后端 %s 的 %s 必须是字符串", id, key)
		}
		if str == "" {
			return nil
		}
		if key == "base_url" {
			return validateEndpointURL("base_url", str, true)
		}
		return validateEndpointURL("endpoint", str, false)
	case "searxng_mode":
		str, ok := value.(string)
		if !ok {
			return fmt.Errorf("searxng_mode 必须是字符串")
		}
		if str != "" && !oneOf(str, searxngModes) {
			return fmt.Errorf("searxng_mode 必须是 %s 之一", strings.Join(searxngModes, "/"))
		}
	case "safe_search":
		str, ok := value.(string)
		if !ok {
			return fmt.Errorf("后端 %s 的 safe_search 必须是字符串", id)
		}
		if str != "" && !oneOf(str, safeSearchValues) {
			return fmt.Errorf("safe_search 必须是 %s 之一", strings.Join(safeSearchValues, "/"))
		}
	case "bing_market":
		str, ok := value.(string)
		if !ok {
			return fmt.Errorf("bing_market 必须是字符串")
		}
		if str != "" && !bingMarketPat.MatchString(str) {
			return errors.New("bing_market 形如 zh-CN 或 en")
		}
	case "region":
		str, ok := value.(string)
		if !ok {
			return fmt.Errorf("region 必须是字符串")
		}
		if str != "" && str != "wt-wt" && !ddgRegionPat.MatchString(str) {
			return errors.New("region 形如 cn-zh 或 wt-wt")
		}
	case "search_type":
		str, ok := value.(string)
		if !ok {
			return fmt.Errorf("后端 %s 的 search_type 必须是字符串", id)
		}
		if str != "" && !oneOf(str, perplexitySearchTypes) {
			return fmt.Errorf("search_type 必须是 %s 之一", strings.Join(perplexitySearchTypes, "/"))
		}
	case "country":
		str, ok := value.(string)
		if !ok {
			return fmt.Errorf("后端 %s 的 country 必须是字符串", id)
		}
		if str != "" && !isoAlpha2Pat.MatchString(str) {
			return errors.New("country 必须是 2 位 ISO 3166-1 alpha-2 代码，例如 US")
		}
	case "search_language_filter":
		list, ok := value.([]interface{})
		if !ok {
			return fmt.Errorf("后端 %s 的 search_language_filter 必须是字符串数组", id)
		}
		codes := make([]string, 0, len(list))
		for _, item := range list {
			str, ok := item.(string)
			if !ok {
				return fmt.Errorf("后端 %s 的 search_language_filter 元素必须是字符串", id)
			}
			codes = append(codes, str)
		}
		return validateLanguageFilterCodes(codes)
	case "credential_env":
		str, ok := value.(string)
		if !ok {
			return fmt.Errorf("后端 %s 的 credential_env 必须是字符串", id)
		}
		if str != "" && !envNamePattern.MatchString(str) {
			return fmt.Errorf("后端 %s 的 credential_env 必须是环境变量名，不能直接填密钥", id)
		}
	default:
		// searxng_language / model / zhipu_engine / metaso_scope：自由字符串，
		// 由适配器在使用时归一。
		if _, ok := value.(string); !ok {
			return fmt.Errorf("后端 %s 的 %s 必须是字符串", id, key)
		}
	}
	return nil
}

// validateLanguageFilterCodes 校验 ISO 639-1 语言码列表：每项 2 位字母、
// 最多 20 项、大小写归一后不得重复。空列表等于不设语言过滤。
func validateLanguageFilterCodes(codes []string) error {
	if len(codes) > maxPerplexityLanguages {
		return fmt.Errorf("search_language_filter 最多 %d 个语言码", maxPerplexityLanguages)
	}
	seen := make(map[string]bool, len(codes))
	for _, code := range codes {
		trimmed := strings.TrimSpace(code)
		if trimmed == "" {
			return errors.New("search_language_filter 元素不能为空")
		}
		if !isoAlpha2Pat.MatchString(trimmed) {
			return errors.New("search_language_filter 元素必须是 2 位 ISO 639-1 代码，例如 en")
		}
		normalized := strings.ToLower(trimmed)
		if seen[normalized] {
			return fmt.Errorf("search_language_filter 含重复语言码 %s", normalized)
		}
		seen[normalized] = true
	}
	return nil
}

func validateSearxngEntryShape(fields map[string]interface{}) error {
	if fields == nil {
		return nil
	}
	mode, _ := fields["searxng_mode"].(string)
	if mode == "" {
		mode = DefaultSearxngMode
	}
	if !oneOf(mode, searxngModes) {
		return fmt.Errorf("searxng_mode 必须是 %s 之一", strings.Join(searxngModes, "/"))
	}
	if mode == "custom" {
		raw, ok := fields["endpoints"].([]interface{})
		if !ok || len(raw) == 0 {
			return errors.New("searxng 处于 custom 模式时必须配置非空 endpoints")
		}
	}
	return nil
}

// validateEndpointURL 校验管理员配置的后端地址。userinfo 必须显式拒绝：现有
// SSRF URL 校验不检查 userinfo（common/ssrf_protection.go），带凭据的地址会把
// key 发往第三方。base_url 是 API 基址，额外拒绝查询串与 fragment，网关只在其后
// 追加固定接口路径。
func validateEndpointURL(name string, raw string, isAPIBase bool) error {
	if strings.TrimSpace(raw) == "" {
		return fmt.Errorf("%s 不能为空", name)
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("%s 不是合法 URL", name)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return fmt.Errorf("%s 只支持 http/https", name)
	}
	if parsed.Host == "" {
		return fmt.Errorf("%s 缺少主机名", name)
	}
	if parsed.User != nil {
		return fmt.Errorf("%s 不能包含用户名密码", name)
	}
	if isAPIBase && (parsed.RawQuery != "" || parsed.Fragment != "") {
		return fmt.Errorf("%s 是 API 基址，不能带查询串或 fragment", name)
	}
	return nil
}

// ---------------------------------------------------------------------------
// 跨字段联动校验
// ---------------------------------------------------------------------------

// ValidateSearchSettingSnapshot 校验一份完整配置（当前值或候选合并快照）。
// 单键校验看不到同一批 UpdateOptions 里的另一个候选值，跨字段规则必须在这里做。
func ValidateSearchSettingSnapshot(s SearchSetting) error {
	return ValidateSearchSettingSnapshotWith(s, HasToolPrice)
}

// ValidateSearchSettingSnapshotWith 允许调用方注入价格存在性判定，供候选合并
// 快照（本批同时改 tool_price_setting.prices）使用。
func ValidateSearchSettingSnapshotWith(s SearchSetting, toolPriceExists func(string) bool) error {
	if err := validateProviderField(s.Provider); err != nil {
		return err
	}
	if (s.Provider == ProviderAuto || s.Provider == ProviderMulti) && len(s.ProviderOrder) == 0 {
		return fmt.Errorf("provider=%s 必须显式配置非空 provider_order", s.Provider)
	}
	for _, listName := range []struct {
		field string
		list  []string
	}{
		{"provider_order", s.ProviderOrder},
		{"disabled_providers", s.DisabledProviders},
		{"explicit_engine_allowlist", s.ExplicitEngineAllowlist},
		{"fallback_on", s.FallbackOn},
		{"platforms", s.Platforms},
		{"fetch_cookie_groups", s.FetchCookieGroups},
	} {
		if err := validateStringList(listName.field, trimList(listName.list)); err != nil {
			return err
		}
	}
	if err := validateRanges(s); err != nil {
		return err
	}
	if len(s.Providers) > 0 {
		entries := make(map[string]map[string]interface{}, len(s.Providers))
		for id, cfg := range s.Providers {
			entries[id] = providerEntryMap(cfg)
			if !IsKnownProvider(id) {
				return fmt.Errorf("providers 含未知后端 %s", id)
			}
			if err := validateProviderConfig(id, cfg); err != nil {
				return err
			}
		}
		if err := validateSearxngEntryShape(entries["searxng"]); err != nil {
			return err
		}
	}
	if s.Enabled && s.isSearxngInChain() {
		searxng := s.Providers["searxng"]
		mode := searxng.SearxngMode
		if mode == "" {
			mode = DefaultSearxngMode
		}
		switch mode {
		case "local":
			if strings.TrimSpace(searxng.Endpoint) == "" {
				return errors.New("searxng 处于 local 模式时必须配置 endpoint")
			}
			if err := validateEndpointURL("endpoint", searxng.Endpoint, false); err != nil {
				return err
			}
		case "custom":
			if len(searxng.Endpoints) == 0 {
				return errors.New("searxng 处于 custom 模式时必须配置非空 endpoints")
			}
			for _, endpoint := range searxng.Endpoints {
				if err := validateEndpointURL("endpoints", endpoint, false); err != nil {
					return err
				}
			}
		case "public":
			// 公网池内置，不需要端点。
		default:
			return fmt.Errorf("searxng_mode 必须是 %s 之一", strings.Join(searxngModes, "/"))
		}
	}
	if strings.TrimSpace(s.BillingToolName) == "" {
		return errors.New("billing_tool_name 不能为空")
	}
	if !oneOf(s.UnmatchedToolPolicy, unmatchedPolicies) {
		return fmt.Errorf("unmatched_tool_policy 必须是 %s 之一", strings.Join(unmatchedPolicies, "/"))
	}
	if toolPriceExists != nil && !toolPriceExists(s.BillingToolName) {
		return fmt.Errorf("billing_tool_name %s 在工具定价中没有对应价格键", s.BillingToolName)
	}
	return nil
}

func (s SearchSetting) isSearxngInChain() bool {
	if s.Provider == "searxng" {
		return true
	}
	for _, id := range s.ProviderOrder {
		if id == "searxng" {
			return true
		}
	}
	return false
}

func trimList(list []string) []string {
	if len(list) == 0 {
		return list
	}
	out := make([]string, 0, len(list))
	for _, item := range list {
		out = append(out, strings.TrimSpace(item))
	}
	return out
}

func providerEntryMap(cfg SearchProviderSetting) map[string]interface{} {
	entry := map[string]interface{}{}
	if cfg.CredentialEnv != "" {
		entry["credential_env"] = cfg.CredentialEnv
	}
	if cfg.Endpoint != "" {
		entry["endpoint"] = cfg.Endpoint
	}
	if len(cfg.Endpoints) > 0 {
		values := make([]interface{}, 0, len(cfg.Endpoints))
		for _, v := range cfg.Endpoints {
			values = append(values, v)
		}
		entry["endpoints"] = values
	}
	if cfg.SearxngMode != "" {
		entry["searxng_mode"] = cfg.SearxngMode
	}
	if cfg.SearxngLanguage != "" {
		entry["searxng_language"] = cfg.SearxngLanguage
	}
	if cfg.BingMarket != "" {
		entry["bing_market"] = cfg.BingMarket
	}
	if cfg.Region != "" {
		entry["region"] = cfg.Region
	}
	if cfg.SafeSearch != "" {
		entry["safe_search"] = cfg.SafeSearch
	}
	if cfg.Model != "" {
		entry["model"] = cfg.Model
	}
	if cfg.BaseURL != "" {
		entry["base_url"] = cfg.BaseURL
	}
	if cfg.ZhipuEngine != "" {
		entry["zhipu_engine"] = cfg.ZhipuEngine
	}
	if cfg.MetasoScope != "" {
		entry["metaso_scope"] = cfg.MetasoScope
	}
	if cfg.SearchType != "" {
		entry["search_type"] = cfg.SearchType
	}
	if cfg.Country != "" {
		entry["country"] = cfg.Country
	}
	if len(cfg.SearchLanguageFilter) > 0 {
		values := make([]interface{}, 0, len(cfg.SearchLanguageFilter))
		for _, code := range cfg.SearchLanguageFilter {
			values = append(values, code)
		}
		entry["search_language_filter"] = values
	}
	return entry
}

func validateProviderConfig(id string, cfg SearchProviderSetting) error {
	allowed := providerFieldWhitelist[id]
	if len(allowed) == 0 {
		return fmt.Errorf("后端 %s 缺少字段白名单", id)
	}
	if cfg.CredentialEnv != "" && !envNamePattern.MatchString(cfg.CredentialEnv) {
		return fmt.Errorf("后端 %s 的 credential_env 必须是环境变量名，不能直接填密钥", id)
	}
	if cfg.Endpoint != "" {
		if !allowed["endpoint"] {
			return fmt.Errorf("后端 %s 不支持配置字段 endpoint", id)
		}
		if err := validateEndpointURL("endpoint", cfg.Endpoint, false); err != nil {
			return err
		}
	}
	if len(cfg.Endpoints) > 0 {
		if !allowed["endpoints"] {
			return fmt.Errorf("后端 %s 不支持配置字段 endpoints", id)
		}
		for _, endpoint := range cfg.Endpoints {
			if err := validateEndpointURL("endpoints", endpoint, false); err != nil {
				return err
			}
		}
	}
	if cfg.SearxngMode != "" && !oneOf(cfg.SearxngMode, searxngModes) {
		return fmt.Errorf("searxng_mode 必须是 %s 之一", strings.Join(searxngModes, "/"))
	}
	if cfg.SafeSearch != "" {
		if !allowed["safe_search"] {
			return fmt.Errorf("后端 %s 不支持配置字段 safe_search", id)
		}
		if !oneOf(cfg.SafeSearch, safeSearchValues) {
			return fmt.Errorf("safe_search 必须是 %s 之一", strings.Join(safeSearchValues, "/"))
		}
	}
	if cfg.BingMarket != "" {
		if !allowed["bing_market"] {
			return fmt.Errorf("后端 %s 不支持配置字段 bing_market", id)
		}
		if !bingMarketPat.MatchString(cfg.BingMarket) {
			return errors.New("bing_market 形如 zh-CN 或 en")
		}
	}
	if cfg.Region != "" {
		if !allowed["region"] {
			return fmt.Errorf("后端 %s 不支持配置字段 region", id)
		}
		if cfg.Region != "wt-wt" && !ddgRegionPat.MatchString(cfg.Region) {
			return errors.New("region 形如 cn-zh 或 wt-wt")
		}
	}
	if cfg.Model != "" && !allowed["model"] {
		return fmt.Errorf("后端 %s 不支持配置字段 model", id)
	}
	if cfg.ZhipuEngine != "" && !allowed["zhipu_engine"] {
		return fmt.Errorf("后端 %s 不支持配置字段 zhipu_engine", id)
	}
	if cfg.MetasoScope != "" && !allowed["metaso_scope"] {
		return fmt.Errorf("后端 %s 不支持配置字段 metaso_scope", id)
	}
	if cfg.SearchType != "" {
		if !allowed["search_type"] {
			return fmt.Errorf("后端 %s 不支持配置字段 search_type", id)
		}
		if !oneOf(cfg.SearchType, perplexitySearchTypes) {
			return fmt.Errorf("search_type 必须是 %s 之一", strings.Join(perplexitySearchTypes, "/"))
		}
	}
	if cfg.Country != "" {
		if !allowed["country"] {
			return fmt.Errorf("后端 %s 不支持配置字段 country", id)
		}
		if !isoAlpha2Pat.MatchString(cfg.Country) {
			return errors.New("country 必须是 2 位 ISO 3166-1 alpha-2 代码，例如 US")
		}
	}
	if len(cfg.SearchLanguageFilter) > 0 {
		if !allowed["search_language_filter"] {
			return fmt.Errorf("后端 %s 不支持配置字段 search_language_filter", id)
		}
		if err := validateLanguageFilterCodes(cfg.SearchLanguageFilter); err != nil {
			return err
		}
	}
	if cfg.BaseURL != "" {
		if !allowed["base_url"] {
			return fmt.Errorf("后端 %s 不支持配置字段 base_url", id)
		}
		if err := validateEndpointURL("base_url", cfg.BaseURL, true); err != nil {
			return err
		}
	}
	if !allowed["searxng_language"] && cfg.SearxngLanguage != "" {
		return fmt.Errorf("后端 %s 不支持配置字段 searxng_language", id)
	}
	return nil
}

func validateRanges(s SearchSetting) error {
	// 范围校验与 NormalizeValue 同源；快照里可能出现代码内构造的越界值，
	// 因此两条路径都要守住。
	switch {
	case s.TimeoutMs < MinTimeoutMs || s.TimeoutMs > MaxTimeoutMs:
		return fmt.Errorf("单后端超时(ms)必须在 %d 到 %d 之间", MinTimeoutMs, MaxTimeoutMs)
	case s.TotalTimeoutMs < MinTotalTimeoutMs || s.TotalTimeoutMs > MaxTotalTimeoutMs:
		return fmt.Errorf("回退链总预算(ms)必须在 %d 到 %d 之间", MinTotalTimeoutMs, MaxTotalTimeoutMs)
	case s.MaxResults < MinMaxResults || s.MaxResults > MaxMaxResults:
		return fmt.Errorf("搜索结果条数上限必须在 %d 到 %d 之间", MinMaxResults, MaxMaxResults)
	case s.MaxFetchChars < MinMaxFetchChars || s.MaxFetchChars > MaxMaxFetchChars:
		return fmt.Errorf("抓取输出字符上限必须在 %d 到 %d 之间", MinMaxFetchChars, MaxMaxFetchChars)
	case s.FetchTimeoutMs < MinFetchTimeoutMs || s.FetchTimeoutMs > MaxFetchTimeoutMs:
		return fmt.Errorf("抓取超时(ms)必须在 %d 到 %d 之间", MinFetchTimeoutMs, MaxFetchTimeoutMs)
	case s.CacheTTLMinutes < MinCacheTTLMinutes || s.CacheTTLMinutes > MaxCacheTTLMinutes:
		return fmt.Errorf("搜索缓存 TTL(分钟)必须在 %d 到 %d 之间", MinCacheTTLMinutes, MaxCacheTTLMinutes)
	case s.MultiMaxEngines < MinMultiMaxEngines || s.MultiMaxEngines > MaxMultiMaxEngines:
		return fmt.Errorf("multi 并发引擎数必须在 %d 到 %d 之间", MinMultiMaxEngines, MaxMultiMaxEngines)
	}
	return nil
}
