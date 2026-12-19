package operation_setting

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func defaultTestSetting() SearchSetting {
	return SearchSetting{
		Enabled:                 false,
		Provider:                DefaultProvider,
		ProviderOrder:           []string{},
		DisabledProviders:       []string{},
		Providers:               map[string]SearchProviderSetting{},
		FallbackOn:              append([]string(nil), FallbackClasses...),
		TimeoutMs:               DefaultTimeoutMs,
		TotalTimeoutMs:          DefaultTotalTimeoutMs,
		MaxResults:              DefaultMaxResults,
		MaxFetchChars:           DefaultMaxFetchChars,
		FetchTimeoutMs:          DefaultFetchTimeoutMs,
		FetchCookieGroups:       []string{},
		ExplicitEngineAllowlist: []string{},
		CacheTTLMinutes:         DefaultCacheTTLMinutes,
		MultiMaxEngines:         DefaultMultiMaxEngines,
		Platforms:               []string{},
		Language:                DefaultLanguage,
		BillingToolName:         DefaultBillingToolName,
		UnmatchedToolPolicy:     DefaultUnmatchedToolMode,
	}
}

func TestSearchDefaultsAreValid(t *testing.T) {
	settings := defaultTestSetting()
	// 默认 enabled=false，因此 searxng 未填 endpoint 也必须通过（允许先保存后填）。
	require.NoError(t, ValidateSearchSettingSnapshotWith(settings, func(string) bool { return true }))
	require.Equal(t, DefaultProvider, searchSetting.Provider)
	require.Equal(t, DefaultBillingToolName, searchSetting.BillingToolName)
	require.Equal(t, len(AllProviderIDs()), 29)
	require.Equal(t, len(ChainProviderIDs()), 25)
	require.Equal(t, len(ModelBuiltinProviders), 4)
}

func TestNormalizeValueCanonicalizes(t *testing.T) {
	cases := []struct {
		field string
		in    string
		want  string
	}{
		{"enabled", " true ", "true"},
		{"enable_search_api", "FALSE", "false"},
		{"timeout_ms", " 12000 ", "12000"},
		{"provider_order", `["bing"," baidu "]`, `["bing","baidu"]`},
		{"provider_order", "", "[]"},
		{"platforms", `["github"]`, `["github"]`},
	}
	for _, tc := range cases {
		got, err := NormalizeValue(tc.field, tc.in)
		require.NoError(t, err, tc.field+" "+tc.in)
		require.Equal(t, tc.want, got, tc.field+" "+tc.in)
	}
}

func TestNormalizeValueRejectsUnknownFieldAndBadRanges(t *testing.T) {
	require.Error(t, ValidateValue("endpiont", "http://127.0.0.1:8888"))
	require.Error(t, ValidateValue("enabled", "yes-ish"))
	require.Error(t, ValidateValue("timeout_ms", "499"))
	require.Error(t, ValidateValue("timeout_ms", "60001"))
	require.Error(t, ValidateValue("total_timeout_ms", "999"))
	require.Error(t, ValidateValue("total_timeout_ms", "121000"))
	require.Error(t, ValidateValue("max_results", "0"))
	require.Error(t, ValidateValue("max_results", "21"))
	require.Error(t, ValidateValue("max_fetch_chars", "60001"))
	require.Error(t, ValidateValue("fetch_timeout_ms", "999"))
	require.Error(t, ValidateValue("cache_ttl_minutes", "6"))
	require.Error(t, ValidateValue("multi_max_engines", "0"))
	require.Error(t, ValidateValue("unmatched_tool_policy", "passthrough"))
	require.Error(t, ValidateValue("fetch_cookie_map_env", "sk-abcdef"))
	// 总预算不要求 >= 单后端超时：45s 后端在 30s 总预算下只用剩余预算。
	require.NoError(t, ValidateValue("timeout_ms", "60000"))
	require.NoError(t, ValidateValue("total_timeout_ms", "1000"))
}

func TestValidateValueListContents(t *testing.T) {
	require.Error(t, ValidateValue("provider_order", `["auto"]`))
	require.Error(t, ValidateValue("provider_order", `["openai"]`))
	require.Error(t, ValidateValue("provider_order", `["bing","bing"]`))
	require.Error(t, ValidateValue("provider_order", `["nope"]`))
	require.Error(t, ValidateValue("disabled_providers", `["openai","openai"]`))
	require.Error(t, ValidateValue("explicit_engine_allowlist", `["nope"]`))
	require.NoError(t, ValidateValue("disabled_providers", `["openai"]`))
	require.NoError(t, ValidateValue("explicit_engine_allowlist", `["grok"]`))
	require.Error(t, ValidateValue("fallback_on", `["nope"]`))
	require.NoError(t, ValidateValue("fallback_on", `[]`))
	require.Error(t, ValidateValue("platforms", `["tiktok"]`))
	require.NoError(t, ValidateValue("platforms", `["github","npm"]`))
	require.Error(t, ValidateValue("fetch_cookie_groups", `["vi*"]`))
	require.Error(t, ValidateValue("fetch_cookie_groups", `[""]`))
}

func TestValidateProvidersJSONRejectsUnknownIdAndField(t *testing.T) {
	require.Error(t, ValidateProvidersJSON(`{"nope":{"credential_env":"X"}}`))
	require.Error(t, ValidateProvidersJSON(`{"auto":{"credential_env":"X"}}`))
	require.Error(t, ValidateProvidersJSON(`{"bing":{"endpoint":"http://x"}}`))
	require.Error(t, ValidateProvidersJSON(`{"searxng":{"nope":"x"}}`))
	require.Error(t, ValidateProvidersJSON(`{"openai":{"endpoint":"http://x"}}`))
	require.Error(t, ValidateProvidersJSON(`{"kimi":{"model":"m"}}`))
	require.Error(t, ValidateProvidersJSON(`{"kimi":{"base_url":"https://api.moonshot.ai/v1?x=1"}}`))
	require.Error(t, ValidateProvidersJSON(`{"kimi":{"base_url":"https://api.moonshot.ai/v1#frag"}}`))
	require.Error(t, ValidateProvidersJSON(`{"kimi":{"base_url":"https://u:p@api.moonshot.ai/v1"}}`))
	require.NoError(t, ValidateProvidersJSON(`{"kimi":{"base_url":"https://api.moonshot.ai/v1"}}`))
	require.Error(t, ValidateProvidersJSON(`{"searxng":{"endpoint":"http://u:p@127.0.0.1:8888"}}`))
	require.Error(t, ValidateProvidersJSON(`{"searxng":{"endpoint":"ftp://127.0.0.1"}}`))
	require.Error(t, ValidateProvidersJSON(`{"searxng":{"credential_env":"sk-abcdef"}}`))
	require.NoError(t, ValidateProvidersJSON(`{"searxng":{"credential_env":"SEARXNG_KEY"}}`))
	require.Error(t, ValidateProvidersJSON(`{"searxng":{"searxng_mode":"custom","endpoints":[]}}`))
	require.NoError(t, ValidateProvidersJSON(`{"searxng":{"searxng_mode":"custom","endpoints":["http://a:8080","http://b:8080"]}}`))
	require.Error(t, ValidateProvidersJSON(`{"searxng":{"searxng_mode":"weird"}}`))
	require.Error(t, ValidateProvidersJSON(`{"ddg":{"safe_search":"minimal"}}`))
	require.Error(t, ValidateProvidersJSON(`{"ddg":{"region":"CN-ZH"}}`))
	require.NoError(t, ValidateProvidersJSON(`{"ddg":{"region":"cn-zh"}}`))
	require.Error(t, ValidateProvidersJSON(`{"bing":{"bing_market":"zh_cn"}}`))
	require.Error(t, ValidateProvidersJSON(`{"not-json"}`))
}

func TestValidateProvidersJSONPerplexityParams(t *testing.T) {
	require.NoError(t, ValidateProvidersJSON(`{"perplexity":{"credential_env":"PERPLEXITY_API_KEY","search_type":"web","country":"US","search_language_filter":["en","zh"]}}`))
	require.NoError(t, ValidateProvidersJSON(`{"perplexity":{"search_type":"fast"}}`))
	require.NoError(t, ValidateProvidersJSON(`{"perplexity":{"search_language_filter":[]}}`))

	// search_type 只开放 web/fast：people 是人物搜索，方案 §3.9.1 未纳入。
	require.Error(t, ValidateProvidersJSON(`{"perplexity":{"search_type":"people"}}`))
	require.Error(t, ValidateProvidersJSON(`{"perplexity":{"search_type":3}}`))
	// country 必须是 2 位 ISO 3166-1 alpha-2。
	require.Error(t, ValidateProvidersJSON(`{"perplexity":{"country":"USA"}}`))
	require.Error(t, ValidateProvidersJSON(`{"perplexity":{"country":"u1"}}`))
	require.Error(t, ValidateProvidersJSON(`{"perplexity":{"country":1}}`))
	// search_language_filter 必须是 2 位 ISO 639-1 语言码数组，最多 20 个且不重复。
	require.Error(t, ValidateProvidersJSON(`{"perplexity":{"search_language_filter":"en"}}`))
	require.Error(t, ValidateProvidersJSON(`{"perplexity":{"search_language_filter":["eng"]}}`))
	require.Error(t, ValidateProvidersJSON(`{"perplexity":{"search_language_filter":["en",""]}}`))
	require.Error(t, ValidateProvidersJSON(`{"perplexity":{"search_language_filter":["en","EN"]}}`))
	makeCodes := func(n int) string {
		codes := make([]string, 0, n)
		for i := 0; i < n; i++ {
			codes = append(codes, `"`+string(rune('a'+i/26))+string(rune('a'+i%26))+`"`)
		}
		return strings.Join(codes, ",")
	}
	require.Error(t, ValidateProvidersJSON(`{"perplexity":{"search_language_filter":[`+makeCodes(21)+`]}}`))
	require.NoError(t, ValidateProvidersJSON(`{"perplexity":{"search_language_filter":[`+makeCodes(20)+`]}}`))

	// 这三个字段只对 perplexity 开放。
	require.Error(t, ValidateProvidersJSON(`{"bing":{"search_type":"fast"}}`))
	require.Error(t, ValidateProvidersJSON(`{"tavily":{"country":"US"}}`))
	require.Error(t, ValidateProvidersJSON(`{"openai":{"search_language_filter":["en"]}}`))
}

func TestValidateSearchSettingSnapshotPerplexityParams(t *testing.T) {
	always := func(string) bool { return true }

	setting := defaultTestSetting()
	setting.Providers = map[string]SearchProviderSetting{"perplexity": {SearchType: "fast", Country: "us", SearchLanguageFilter: []string{"EN", " zh "}}}
	require.NoError(t, ValidateSearchSettingSnapshotWith(setting, always))

	setting.Providers = map[string]SearchProviderSetting{"perplexity": {SearchType: "people"}}
	require.Error(t, ValidateSearchSettingSnapshotWith(setting, always))

	setting.Providers = map[string]SearchProviderSetting{"perplexity": {Country: "china"}}
	require.Error(t, ValidateSearchSettingSnapshotWith(setting, always))

	setting.Providers = map[string]SearchProviderSetting{"perplexity": {SearchLanguageFilter: []string{"en", "en"}}}
	require.Error(t, ValidateSearchSettingSnapshotWith(setting, always))

	// 其它后端带这三个字段同样按不支持字段拒绝。
	setting.Providers = map[string]SearchProviderSetting{"searxng": {SearchType: "fast"}}
	require.Error(t, ValidateSearchSettingSnapshotWith(setting, always))
	setting.Providers = map[string]SearchProviderSetting{"exa": {Country: "US"}}
	require.Error(t, ValidateSearchSettingSnapshotWith(setting, always))
	setting.Providers = map[string]SearchProviderSetting{"you": {SearchLanguageFilter: []string{"en"}}}
	require.Error(t, ValidateSearchSettingSnapshotWith(setting, always))
}

func TestValidateSearchSettingSnapshotCrossField(t *testing.T) {
	always := func(string) bool { return true }

	auto := defaultTestSetting()
	auto.Provider = ProviderAuto
	require.EqualError(t, ValidateSearchSettingSnapshotWith(auto, always), "provider=auto 必须显式配置非空 provider_order")
	auto.ProviderOrder = []string{"searxng", "bing"}
	require.NoError(t, ValidateSearchSettingSnapshotWith(auto, always))

	multi := defaultTestSetting()
	multi.Provider = ProviderMulti
	require.Error(t, ValidateSearchSettingSnapshotWith(multi, always))

	// searxng 在链中且 enabled=true 时必须已有端点；enabled=false 允许先留空。
	on := defaultTestSetting()
	on.Enabled = true
	require.EqualError(t, ValidateSearchSettingSnapshotWith(on, always), "searxng 处于 local 模式时必须配置 endpoint")
	on.Providers = map[string]SearchProviderSetting{"searxng": {Endpoint: "http://127.0.0.1:8888"}}
	require.NoError(t, ValidateSearchSettingSnapshotWith(on, always))

	off := defaultTestSetting()
	off.ProviderOrder = []string{"searxng"}
	require.NoError(t, ValidateSearchSettingSnapshotWith(off, always))

	custom := defaultTestSetting()
	custom.Enabled = true
	custom.Providers = map[string]SearchProviderSetting{"searxng": {SearxngMode: "custom"}}
	require.EqualError(t, ValidateSearchSettingSnapshotWith(custom, always), "searxng 处于 custom 模式时必须配置非空 endpoints")
	entry := custom.Providers["searxng"]
	entry.Endpoints = []string{"http://a:8080"}
	custom.Providers["searxng"] = entry
	require.NoError(t, ValidateSearchSettingSnapshotWith(custom, always))

	public := defaultTestSetting()
	public.Enabled = true
	public.Providers = map[string]SearchProviderSetting{"searxng": {SearxngMode: "public"}}
	require.NoError(t, ValidateSearchSettingSnapshotWith(public, always))

	// 不在链中时不要求端点。
	notInChain := defaultTestSetting()
	notInChain.Enabled = true
	notInChain.Provider = "bing"
	notInChain.Providers = map[string]SearchProviderSetting{"searxng": {SearxngMode: "public"}}
	require.NoError(t, ValidateSearchSettingSnapshotWith(notInChain, always))

	// providers 里出现未知后端也要在快照层拒绝。
	unknown := defaultTestSetting()
	unknown.Providers = map[string]SearchProviderSetting{"nope": {}}
	require.Error(t, ValidateSearchSettingSnapshotWith(unknown, always))

	// base_url 只允许模型内置与 kimi。
	baseWrong := defaultTestSetting()
	baseWrong.Providers = map[string]SearchProviderSetting{"tavily": {BaseURL: "https://x.example/v1"}}
	require.Error(t, ValidateSearchSettingSnapshotWith(baseWrong, always))

	// billing_tool_name 必须能在工具定价里解析到键。
	missingPrice := defaultTestSetting()
	missingPrice.BillingToolName = "custom_search"
	require.Error(t, ValidateSearchSettingSnapshotWith(missingPrice, func(string) bool { return false }))
	require.NoError(t, ValidateSearchSettingSnapshotWith(missingPrice, func(string) bool { return true }))
	require.EqualError(t, ValidateSearchSettingSnapshotWith(missingPrice, func(string) bool { return false }),
		"billing_tool_name custom_search 在工具定价中没有对应价格键")
}

func TestValidateSearchSettingSnapshotUsesLiveToolPrice(t *testing.T) {
	settings := defaultTestSetting()
	settings.BillingToolName = "web_search"
	require.NoError(t, ValidateSearchSettingSnapshot(settings))

	settings.BillingToolName = "no_such_tool"
	require.Error(t, ValidateSearchSettingSnapshot(settings))
}

func TestEffectiveFallbackOnDistinguishesNilAndEmpty(t *testing.T) {
	require.ElementsMatch(t, FallbackClasses, keysOf(EffectiveFallbackOn(nil)))
	require.Empty(t, EffectiveFallbackOn([]string{}))
	require.Equal(t, map[string]bool{"auth": true}, EffectiveFallbackOn([]string{"auth"}))
}

func keysOf(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	return out
}

func TestAllProviderIDsAreUniqueAndWhitelistsCoverThem(t *testing.T) {
	seen := map[string]bool{}
	for _, id := range AllProviderIDs() {
		require.False(t, seen[id], "duplicate provider id "+id)
		seen[id] = true
		require.True(t, len(providerFieldWhitelist[id]) > 0, "missing whitelist for "+id)
		require.False(t, strings.ContainsAny(id, " -"), "provider id must be snake_case: "+id)
	}
	require.Len(t, seen, 29)
	for _, id := range ModelBuiltinProviders {
		require.False(t, contains(ChainProviderIDs(), id), id+" must not be chainable")
	}
}

func contains(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}
