package search

import (
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/setting/operation_setting"
)

// registry 是后端工厂表。虚拟模式 auto/multi 不是 Provider，由 fallback.go 的
// 编排层处理；平台搜索、视频搜索、抓取与引擎测试同样是独立入口，不注册到这里。
var (
	registryMu sync.RWMutex
	registry   = map[string]ProviderFactory{}
)

// RegisterProvider 注册后端工厂。id 必须是配置侧已知的 29 个后端之一，
// 否则视为编程错误（拼错的 id 永远不会被调用到），直接 panic 让启动与测试暴露它。
func RegisterProvider(id string, factory ProviderFactory) {
	normalized := normalizeProviderID(id)
	if !operation_setting.IsKnownProvider(normalized) {
		panic(fmt.Sprintf("search: 注册了未知后端 id %q", id))
	}
	if factory == nil {
		panic(fmt.Sprintf("search: 后端 %q 的工厂为 nil", normalized))
	}
	registryMu.Lock()
	defer registryMu.Unlock()
	registry[normalized] = factory
}

// BuildProvider 按配置构造后端实例。未实现的已知后端返回显式错误：
// 静默跳过会让"配了后端却没生效"看起来像配置成功。
func BuildProvider(cfg ProviderConfig) (Provider, error) {
	id := normalizeProviderID(cfg.Name)
	if id == "" {
		return nil, fmt.Errorf("search: 后端配置缺少 id")
	}
	if !operation_setting.IsKnownProvider(id) {
		return nil, fmt.Errorf("search: 未知后端 %q", id)
	}
	if cfg.CredentialEnv != "" && !isValidEnvName(cfg.CredentialEnv) {
		return nil, fmt.Errorf("search: 后端 %q 的 credential_env 不是环境变量名", id)
	}
	registryMu.RLock()
	factory, ok := registry[id]
	registryMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("search: 后端 %q 尚未实现", id)
	}
	cfg.Name = id
	return factory(cfg)
}

// IsProviderImplemented 报告后端是否已注册工厂（管理端引擎测试据此标 disabled/未实现）。
func IsProviderImplemented(id string) bool {
	normalized := normalizeProviderID(id)
	registryMu.RLock()
	defer registryMu.RUnlock()
	_, ok := registry[normalized]
	return ok
}

// RegisteredProviderIDs 返回已实现的后端 id（升序）。
func RegisteredProviderIDs() []string {
	registryMu.RLock()
	defer registryMu.RUnlock()
	ids := make([]string, 0, len(registry))
	for id := range registry {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// KnownProviderIDs 返回配置侧定义的全部 29 个后端 id（升序）。
func KnownProviderIDs() []string {
	ids := append([]string(nil), operation_setting.AllProviderIDs()...)
	sort.Strings(ids)
	return ids
}

// IsExplicitOnlyProvider 报告后端是否为模型内置引擎（显式专用，永不进入
// auto/multi 默认集与 provider_order）。
func IsExplicitOnlyProvider(id string) bool {
	return isExplicitOnly(normalizeProviderID(id))
}

// FreeProviderIDs 是免 key 后端清单（手册与前端展示用）。另有 keyless 档的
// exa/tavily/keenable/firecrawl/parallel/tinyfish 不在其中：它们仍需要管理员
// 显式启用，不算"零配置可用"。
var FreeProviderIDs = []string{"ddg", "ddg_lite", "bing", "searxng", "anysearch"}

func isValidEnvName(name string) bool {
	if name == "" {
		return false
	}
	for i, r := range name {
		if i == 0 {
			if r < 'A' || r > 'Z' {
				return false
			}
			continue
		}
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			continue
		}
		return false
	}
	return true
}

// providerConfigFrom 把配置侧条目转成运行时 ProviderConfig。
func providerConfigFrom(id string, entry operation_setting.SearchProviderSetting, maxResults int, language string) ProviderConfig {
	normalized := normalizeProviderID(id)
	return ProviderConfig{
		Name:            normalized,
		Endpoint:        strings.TrimSpace(entry.Endpoint),
		Endpoints:       trimList(entry.Endpoints),
		SearxngMode:     strings.TrimSpace(entry.SearxngMode),
		SearxngLanguage: strings.TrimSpace(entry.SearxngLanguage),
		CredentialEnv:   strings.TrimSpace(entry.CredentialEnv),
		BingMarket:      strings.TrimSpace(entry.BingMarket),
		Region:          strings.TrimSpace(entry.Region),
		SafeSearch:      strings.TrimSpace(entry.SafeSearch),
		Model:           strings.TrimSpace(entry.Model),
		BaseURL:         strings.TrimSpace(entry.BaseURL),
		ZhipuEngine:     strings.TrimSpace(entry.ZhipuEngine),
		MetasoScope:     strings.TrimSpace(entry.MetasoScope),
		// 配置侧大小写不敏感；对上游按文档示例归一：search_type 小写、country
		// 大写、语言码小写去重。
		SearchType:           strings.ToLower(strings.TrimSpace(entry.SearchType)),
		Country:              strings.ToUpper(strings.TrimSpace(entry.Country)),
		SearchLanguageFilter: normalizeLanguageCodes(entry.SearchLanguageFilter),
		MaxResults:           maxResults,
		Language:             language,
	}
}

func normalizeLanguageCodes(codes []string) []string {
	if len(codes) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(codes))
	out := make([]string, 0, len(codes))
	for _, code := range codes {
		normalized := strings.ToLower(strings.TrimSpace(code))
		if normalized == "" || seen[normalized] {
			continue
		}
		seen[normalized] = true
		out = append(out, normalized)
	}
	return out
}

func trimList(list []string) []string {
	if len(list) == 0 {
		return nil
	}
	out := make([]string, 0, len(list))
	for _, item := range list {
		if trimmed := strings.TrimSpace(item); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}
