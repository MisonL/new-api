package search

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/require"
)

// ---------------------------------------------------------------------------
// 测试脚手架：可编程的假 Provider + 配置覆盖
// ---------------------------------------------------------------------------

type fakeProvider struct {
	id string
	mu sync.Mutex
	// calls 记录每次调用的 query 与 recency
	calls []fakeCall
	// script 是每次调用依次消费的行为：成功返回 results，失败返回 *ProviderError
	script []fakeStep
	// perCall 决定每次调用的默认返回（当 script 为空时使用）
	perCall func(attempt int, query string, opt Options) (Response, error)
	attempt int
}

type fakeCall struct {
	query   string
	recency string
	opt     Options
}

type fakeStep struct {
	results []Result
	answer  string
	err     error
}

func (f *fakeProvider) Name() string { return f.id }

func (f *fakeProvider) Search(ctx context.Context, query string, opt Options) (Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fakeCall{query: query, recency: opt.Recency, opt: opt})
	f.attempt++
	step := fakeStep{}
	if len(f.script) > 0 {
		step = f.script[0]
		if len(f.script) > 1 {
			f.script = f.script[1:]
		}
	} else if f.perCall != nil {
		response, err := f.perCall(f.attempt, query, opt)
		return response, err
	}
	if step.err != nil {
		return Response{}, step.err
	}
	return Response{Provider: f.id, Results: step.results, Answer: step.answer}, nil
}

func (f *fakeProvider) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func resultFor(id string) Result {
	return Result{Title: "t-" + id, URL: "https://example.com/" + id, Snippet: "s-" + id}
}

// captureSearchSettings 保存并还原 search_setting 模块与全局状态（冷却、缓存、时钟）。
func captureSearchSettings(t *testing.T) {
	t.Helper()
	snapshot, ok := config.SnapshotOf[operation_setting.SearchSetting](operation_setting.ConfigName)
	require.True(t, ok)
	fields, err := config.ConfigToMap(&snapshot)
	require.NoError(t, err)
	searchCooldown.reset()
	searchCache.reset()
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.Update(operation_setting.ConfigName, fields))
		searchCooldown.reset()
		searchCache.reset()
	})
}

// applySearchSetting 用 map 更新 search_setting 模块（与 model 层同一路径）。
func applySearchSetting(t *testing.T, updates map[string]string) {
	t.Helper()
	require.NoError(t, config.GlobalConfig.Update(operation_setting.ConfigName, updates))
}

// registerFake 注册一个假后端并在用例结束时恢复原工厂。
func registerFake(t *testing.T, id string, provider *fakeProvider) {
	t.Helper()
	registryMu.Lock()
	previous, existed := registry[id]
	registry[id] = func(ProviderConfig) (Provider, error) { return provider, nil }
	registryMu.Unlock()
	t.Cleanup(func() {
		registryMu.Lock()
		if existed {
			registry[id] = previous
		} else {
			delete(registry, id)
		}
		registryMu.Unlock()
	})
}

func TestParseTimeRange(t *testing.T) {
	cases := []struct {
		raw   string
		ok    bool
		kind  string
		fixed string
		days  int
	}{
		{"day", true, timeKindFixed, "day", 1},
		{"week", true, timeKindFixed, "week", 7},
		{"month", true, timeKindFixed, "month", 30},
		{"year", true, timeKindFixed, "year", 365},
		{"12h", true, timeKindRelative, "day", 1},
		{"3d", true, timeKindRelative, "week", 3},
		{"2w", true, timeKindRelative, "week", 14},
		{"2mo", true, timeKindRelative, "month", 60},
		{"1y", true, timeKindRelative, "year", 365},
		{"24 hours", true, timeKindRelative, "day", 1},
		{"2026-12-01", true, timeKindAbsolute, "week", 7},
		{"hour", true, timeKindRelative, "day", 1},
		{"bogus", false, "", "", 0},
		{"0d", false, "", "", 0},
		{"", false, "", "", 0},
	}
	for _, tc := range cases {
		filter, ok := parseTimeRange(tc.raw)
		require.Equal(t, tc.ok, ok, tc.raw)
		if !ok {
			continue
		}
		require.Equal(t, tc.kind, filter.Kind, tc.raw)
		require.Equal(t, tc.fixed, filter.Fixed, tc.raw)
		require.Equal(t, tc.days, filter.Days, tc.raw)
	}
}

func TestApproximateFixed(t *testing.T) {
	require.Equal(t, "day", approximateFixed(1))
	require.Equal(t, "day", approximateFixed(2))
	require.Equal(t, "week", approximateFixed(3))
	require.Equal(t, "week", approximateFixed(14))
	require.Equal(t, "month", approximateFixed(15))
	require.Equal(t, "month", approximateFixed(90))
	require.Equal(t, "year", approximateFixed(91))
}

func TestBuildChainDefaultAndExplicitOnly(t *testing.T) {
	chain, skipped := buildChain("searxng", []string{"bing", "openai", "tavily"}, []string{"bing"}, false)
	require.False(t, skipped)
	require.Equal(t, []string{"searxng", "tavily"}, chain, "去重、去禁用、排除显式专用")

	// 显式专用作首选时只加 provider_order 里显式列出的普通后端，不自动追加。
	chain, _ = buildChain("openai", []string{"bing"}, nil, false)
	require.Equal(t, []string{"openai", "bing"}, chain)
}

func TestBuildChainTimeFilterSkippedPreferredAndOrder(t *testing.T) {
	// 首选 bing 不支持时间过滤：跳过并记 skippedPreferred，其余按支持→不支持排。
	chain, skipped := buildChain("bing", []string{"searxng", "tavily", "anysearch"}, nil, true)
	require.True(t, skipped)
	require.Equal(t, []string{"searxng", "tavily", "anysearch"}, chain)

	// 首选支持时间过滤：排最前，支持者随后，不支持者排尾。
	chain, skipped = buildChain("exa", []string{"anysearch", "searxng", "bing"}, nil, true)
	require.False(t, skipped)
	require.Equal(t, []string{"exa", "searxng", "anysearch", "bing"}, chain)
}

func TestRouteAutoHeadByCJKAndExplicitOnlyExcluded(t *testing.T) {
	settings := operation_setting.SearchSetting{
		ProviderOrder: []string{"bing", "baidu", "tavily", "openai", "searxng"},
	}
	// CJK 头部：bing/baidu/aliyun/anysearch 中启用者
	require.Equal(t, []string{"bing", "baidu", "tavily", "searxng"},
		routeAuto(settings, "人工智能", false, nil))
	// 非 CJK 头部：bing/exa/tavily 中启用者
	require.Equal(t, []string{"bing", "tavily", "baidu", "searxng"},
		routeAuto(settings, "artificial intelligence", false, nil))
	// 显式专用永不进入 auto
	for _, id := range routeAuto(settings, "人工智能", false, nil) {
		require.NotEqual(t, "openai", id)
	}
	// 带时间过滤：头部内支持时间者 → 其余支持时间者 → 头部内不支持者 → 其余启用后端
	require.Equal(t, []string{"baidu", "tavily", "searxng", "bing"},
		routeAuto(settings, "人工智能", true, nil))
	require.Equal(t, []string{"tavily", "baidu", "searxng", "bing"},
		routeAuto(settings, "hello world", true, nil))
}

func TestSearchWithChainDefaultOnlySearxngZeroRequestsToUnlisted(t *testing.T) {
	captureSearchSettings(t)
	searxng := &fakeProvider{id: "searxng", perCall: func(int, string, Options) (Response, error) {
		return Response{Provider: "searxng", Results: []Result{resultFor("searxng")}}, nil
	}}
	bing := &fakeProvider{id: "bing", perCall: func(int, string, Options) (Response, error) {
		return Response{Provider: "bing", Results: []Result{resultFor("bing")}}, nil
	}}
	registerFake(t, "searxng", searxng)
	registerFake(t, "bing", bing)
	applySearchSetting(t, map[string]string{
		"provider": "searxng", "provider_order": "[]", "disabled_providers": "[]",
		"providers": `{"searxng":{"searxng_mode":"public"}}`,
	})

	response, _, err := SearchWithChain(context.Background(), "hello", Options{}, ChainRequest{CacheScope: "u1"})
	require.NoError(t, err)
	require.Equal(t, "searxng", response.Provider)
	require.Equal(t, 1, searxng.callCount())
	require.Zero(t, bing.callCount(), "未列入 provider/provider_order 的后端必须零请求")
}

func TestSearchWithChainFallbackAndFallbackOnEmpty(t *testing.T) {
	captureSearchSettings(t)
	first := &fakeProvider{id: "searxng", perCall: func(int, string, Options) (Response, error) {
		return Response{}, newProviderError("searxng", ClassAuth, 401, "unauthorized")
	}}
	second := &fakeProvider{id: "bing", perCall: func(int, string, Options) (Response, error) {
		return Response{Provider: "bing", Results: []Result{resultFor("bing")}}, nil
	}}
	registerFake(t, "searxng", first)
	registerFake(t, "bing", second)
	applySearchSetting(t, map[string]string{
		"provider": "searxng", "provider_order": `["bing"]`, "disabled_providers": "[]",
		"providers":   `{"searxng":{"searxng_mode":"public"}}`,
		"fallback_on": `["quota","auth","bot-wall","transient","invalid-response","unknown"]`,
	})

	response, _, err := SearchWithChain(context.Background(), "q", Options{}, ChainRequest{CacheScope: "u1"})
	require.NoError(t, err)
	require.Equal(t, "bing", response.Provider)
	require.Equal(t, 1, first.callCount())
	require.Equal(t, 1, second.callCount())
	require.Contains(t, response.Note, "fallback searxng -> bing after searxng:auth")

	// 会话级冷却：再查一次直接跳过 searxng
	searchCache.reset()
	response, _, err = SearchWithChain(context.Background(), "q2", Options{}, ChainRequest{CacheScope: "u1"})
	require.NoError(t, err)
	require.Equal(t, "bing", response.Provider)
	require.Equal(t, 1, first.callCount(), "auth 冷却期内不再请求 searxng")
	require.Contains(t, response.Note, "searxng (cooldown: auth)")

	// fallback_on=[] 时任何失败立即中止，不换后端
	searchCooldown.reset()
	bingCalls := second.callCount()
	applySearchSetting(t, map[string]string{"fallback_on": "[]"})
	_, _, err = SearchWithChain(context.Background(), "q3", Options{}, ChainRequest{CacheScope: "u1"})
	require.Error(t, err)
	var pe *ProviderError
	require.True(t, errors.As(err, &pe))
	require.Equal(t, ClassAuth, pe.Class)
	require.Equal(t, bingCalls, second.callCount(), "fallback_on=[] 不得换后端")
}

func TestSearchWithChainTransientRetriesOnceAndRateLimitDoesNotRetry(t *testing.T) {
	captureSearchSettings(t)
	flaky := &fakeProvider{id: "searxng"}
	flaky.script = []fakeStep{
		{err: newProviderError("searxng", ClassTransient, 502, "bad gateway")},
		{results: []Result{resultFor("searxng")}},
	}
	registerFake(t, "searxng", flaky)
	applySearchSetting(t, map[string]string{
		"provider": "searxng", "provider_order": "[]", "disabled_providers": "[]",
		"providers":   `{"searxng":{"searxng_mode":"public"}}`,
		"fallback_on": `["quota","auth","bot-wall","transient","invalid-response","unknown"]`,
	})
	response, _, err := SearchWithChain(context.Background(), "q", Options{}, ChainRequest{CacheScope: "u1"})
	require.NoError(t, err)
	require.Equal(t, "searxng", response.Provider)
	require.Equal(t, 2, flaky.callCount(), "transient 同后端重试一次")

	// 429 不重试直接回退，并按 Retry-After 冷却
	searchCooldown.reset()
	limited := &fakeProvider{id: "searxng", perCall: func(int, string, Options) (Response, error) {
		err := newProviderError("searxng", ClassTransient, 429, "rate limited")
		err.RateLimited = true
		err.RetryAfter = 30 * time.Second
		return Response{}, err
	}}
	backup := &fakeProvider{id: "bing", perCall: func(int, string, Options) (Response, error) {
		return Response{Provider: "bing", Results: []Result{resultFor("bing")}}, nil
	}}
	registerFake(t, "searxng", limited)
	registerFake(t, "bing", backup)
	applySearchSetting(t, map[string]string{"provider_order": `["bing"]`})
	response, _, err = SearchWithChain(context.Background(), "q429", Options{}, ChainRequest{CacheScope: "u1"})
	require.NoError(t, err)
	require.Equal(t, "bing", response.Provider)
	require.Equal(t, 1, limited.callCount(), "429 不重试")
	// 429 进入冷却：下一次查询跳过该后端，冷却原因记为 rate-limited
	searchCache.reset()
	response, _, err = SearchWithChain(context.Background(), "q5", Options{}, ChainRequest{CacheScope: "u1"})
	require.NoError(t, err)
	require.Equal(t, "bing", response.Provider)
	require.Equal(t, 1, limited.callCount(), "冷却期内不再请求 429 后端")
	require.Contains(t, response.Note, "searxng (cooldown: rate-limited)")
}

func TestSearchWithChainCooldownExpiresWithFakeClock(t *testing.T) {
	captureSearchSettings(t)
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	restoreClock := setClockForTest(func() time.Time { return now })
	t.Cleanup(restoreClock)

	calls := 0
	wall := &fakeProvider{id: "searxng"}
	wall.perCall = func(int, string, Options) (Response, error) {
		calls++
		if calls == 1 {
			err := newProviderError("searxng", ClassBotWall, 200, "captcha")
			err.RetryAfter = 10 * time.Second
			return Response{}, err
		}
		return Response{Provider: "searxng", Results: []Result{resultFor("searxng")}}, nil
	}
	registerFake(t, "searxng", wall)
	applySearchSetting(t, map[string]string{
		"provider": "searxng", "provider_order": "[]", "disabled_providers": "[]",
		"providers":   `{"searxng":{"searxng_mode":"public"}}`,
		"fallback_on": `["quota","auth","bot-wall","transient","invalid-response","unknown"]`,
	})
	// bot-wall 冷却 10s：冷却期内不请求
	_, _, err := SearchWithChain(context.Background(), "q1", Options{}, ChainRequest{CacheScope: "u1"})
	require.Error(t, err)
	now = now.Add(5 * time.Second)
	_, _, err = SearchWithChain(context.Background(), "q2", Options{}, ChainRequest{CacheScope: "u1"})
	require.Error(t, err)
	require.Equal(t, 1, wall.callCount(), "冷却期内跳过")
	// 过期后恢复
	now = now.Add(6 * time.Second)
	response, _, err := SearchWithChain(context.Background(), "q3", Options{}, ChainRequest{CacheScope: "u1"})
	require.NoError(t, err)
	require.Equal(t, "searxng", response.Provider)
	require.Equal(t, 2, wall.callCount())
}

func TestSearchWithChainNoKeySkippedNotFailure(t *testing.T) {
	captureSearchSettings(t)
	t.Setenv("PERPLEXITY_API_KEY", "")
	paid := &fakeProvider{id: "perplexity", perCall: func(int, string, Options) (Response, error) {
		t.Fatal("缺 key 的后端不应被调用")
		return Response{}, nil
	}}
	fallback := &fakeProvider{id: "bing", perCall: func(int, string, Options) (Response, error) {
		return Response{Provider: "bing", Results: []Result{resultFor("bing")}}, nil
	}}
	registerFake(t, "perplexity", paid)
	registerFake(t, "bing", fallback)
	applySearchSetting(t, map[string]string{
		"provider": "perplexity", "provider_order": `["bing"]`, "disabled_providers": "[]",
	})
	response, _, err := SearchWithChain(context.Background(), "q", Options{}, ChainRequest{CacheScope: "u1"})
	require.NoError(t, err)
	require.Equal(t, "bing", response.Provider)
	require.Contains(t, response.Note, "perplexity (skipped: no key)")
}

func TestSearchWithChainZeroResultsIsInvalidResponse(t *testing.T) {
	captureSearchSettings(t)
	empty := &fakeProvider{id: "searxng", perCall: func(int, string, Options) (Response, error) {
		return Response{Provider: "searxng", Results: nil}, nil
	}}
	registerFake(t, "searxng", empty)
	applySearchSetting(t, map[string]string{
		"provider": "searxng", "provider_order": "[]", "disabled_providers": "[]",
		"providers": `{"searxng":{"searxng_mode":"public"}}`,
	})
	_, _, err := SearchWithChain(context.Background(), "q", Options{}, ChainRequest{CacheScope: "u1"})
	require.Error(t, err, "0 结果不得当成功返回")
	var pe *ProviderError
	require.True(t, errors.As(err, &pe))
	require.Equal(t, ClassInvalidResponse, pe.Class)
}

func TestSearchWithChainAnswersOnlyFallsBack(t *testing.T) {
	captureSearchSettings(t)
	answersOnly := &fakeProvider{id: "searxng", perCall: func(int, string, Options) (Response, error) {
		return Response{Provider: "searxng", Answer: "42"}, nil
	}}
	backup := &fakeProvider{id: "bing", perCall: func(int, string, Options) (Response, error) {
		return Response{Provider: "bing", Results: []Result{resultFor("bing")}}, nil
	}}
	registerFake(t, "searxng", answersOnly)
	registerFake(t, "bing", backup)
	applySearchSetting(t, map[string]string{
		"provider": "searxng", "provider_order": `["bing"]`, "disabled_providers": "[]",
		"providers": `{"searxng":{"searxng_mode":"public"}}`,
	})
	response, _, err := SearchWithChain(context.Background(), "q", Options{}, ChainRequest{CacheScope: "u1"})
	require.NoError(t, err)
	require.Equal(t, "bing", response.Provider)
	require.Contains(t, response.Note, "searxng:invalid-response")
}

func TestSearchWithChainDomainFilterAndResultHygiene(t *testing.T) {
	captureSearchSettings(t)
	provider := &fakeProvider{id: "searxng", perCall: func(int, string, Options) (Response, error) {
		return Response{Provider: "searxng", Results: []Result{
			{Title: "bad cred", URL: "https://user:pass@example.com/a", Snippet: "x"},
			{Title: "bad scheme", URL: "javascript:alert(1)", Snippet: "x"},
			{Title: "bad bidi", URL: "https://example.com/‮abc", Snippet: "x"},
			{Title: "ok\u0007title", URL: "https://allowed.example.com/ok", Snippet: "snip line"},
			{Title: "blocked", URL: "https://blocked.example.com/x", Snippet: "x"},
			{Title: "not allowed", URL: "https://other.org/x", Snippet: "x"},
		}}, nil
	}}
	registerFake(t, "searxng", provider)
	applySearchSetting(t, map[string]string{
		"provider": "searxng", "provider_order": "[]", "disabled_providers": "[]",
		"providers": `{"searxng":{"searxng_mode":"public"}}`,
	})
	response, _, err := SearchWithChain(context.Background(), "q", Options{
		MaxResults:     1,
		AllowedDomains: []string{"allowed.example.com", "blocked.example.com"},
		BlockedDomains: []string{"blocked.example.com"},
	}, ChainRequest{CacheScope: "u1"})
	require.NoError(t, err)
	require.Len(t, response.Results, 1, "坏条目与过滤掉的条目不能挤占 max_results")
	require.Equal(t, "https://allowed.example.com/ok", response.Results[0].URL)
	require.Equal(t, "oktitle", response.Results[0].Title)
	require.Equal(t, "snipline", response.Results[0].Snippet)
	require.Contains(t, response.Note, "dropped 3 invalid result URLs")
}

func TestSearchWithChainCacheIsolationAndTTL(t *testing.T) {
	captureSearchSettings(t)
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	restoreClock := setClockForTest(func() time.Time { return now })
	t.Cleanup(restoreClock)

	calls := 0
	provider := &fakeProvider{id: "searxng"}
	provider.perCall = func(int, string, Options) (Response, error) {
		calls++
		return Response{Provider: "searxng", Results: []Result{resultFor("searxng")}}, nil
	}
	registerFake(t, "searxng", provider)
	applySearchSetting(t, map[string]string{
		"provider": "searxng", "provider_order": "[]", "disabled_providers": "[]",
		"providers":     `{"searxng":{"searxng_mode":"public"}}`,
		"cache_enabled": "true", "cache_ttl_minutes": "5",
	})

	// 默认 CacheScope 为空：禁用缓存
	_, status, err := SearchWithChain(context.Background(), "q", Options{}, ChainRequest{})
	require.NoError(t, err)
	require.Equal(t, CacheDisabled, status)
	require.Equal(t, 1, calls)

	// 同用户同参数命中；不同用户不共享；不同 time_range 不互相命中
	_, status, err = SearchWithChain(context.Background(), "q", Options{}, ChainRequest{CacheScope: "u1"})
	require.NoError(t, err)
	require.Equal(t, CacheMiss, status)
	_, status, err = SearchWithChain(context.Background(), "q", Options{}, ChainRequest{CacheScope: "u1"})
	require.NoError(t, err)
	require.Equal(t, CacheHit, status)
	_, status, err = SearchWithChain(context.Background(), "q", Options{}, ChainRequest{CacheScope: "u2"})
	require.NoError(t, err)
	require.Equal(t, CacheMiss, status)
	_, status, err = SearchWithChain(context.Background(), "q", Options{TimeRange: "day"}, ChainRequest{CacheScope: "u1"})
	require.NoError(t, err)
	require.Equal(t, CacheMiss, status)
	_, status, err = SearchWithChain(context.Background(), "q", Options{MaxResults: 3}, ChainRequest{CacheScope: "u1"})
	require.NoError(t, err)
	require.Equal(t, CacheMiss, status, "max_results 不同不互相命中")
	before := calls
	// TTL 过期后重新请求
	now = now.Add(6 * time.Minute)
	_, status, err = SearchWithChain(context.Background(), "q", Options{}, ChainRequest{CacheScope: "u1"})
	require.NoError(t, err)
	require.Equal(t, CacheMiss, status)
	require.Equal(t, before+1, calls)
}

func TestSearchWithChainFallbackCacheTTLIsOneFifth(t *testing.T) {
	captureSearchSettings(t)
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	restoreClock := setClockForTest(func() time.Time { return now })
	t.Cleanup(restoreClock)

	primaryCalls, backupCalls := 0, 0
	primary := &fakeProvider{id: "searxng"}
	primary.perCall = func(int, string, Options) (Response, error) {
		primaryCalls++
		return Response{}, newProviderError("searxng", ClassAuth, 401, "unauthorized")
	}
	backup := &fakeProvider{id: "bing"}
	backup.perCall = func(int, string, Options) (Response, error) {
		backupCalls++
		return Response{Provider: "bing", Results: []Result{resultFor("bing")}}, nil
	}
	registerFake(t, "searxng", primary)
	registerFake(t, "bing", backup)
	applySearchSetting(t, map[string]string{
		"provider": "searxng", "provider_order": `["bing"]`, "disabled_providers": "[]",
		"providers":     `{"searxng":{"searxng_mode":"public"}}`,
		"cache_enabled": "true", "cache_ttl_minutes": "5",
	})
	_, status, err := SearchWithChain(context.Background(), "q", Options{}, ChainRequest{CacheScope: "u1"})
	require.NoError(t, err)
	require.Equal(t, CacheMiss, status)
	// 回退条目 TTL = 5min/5 = 1min：59s 后仍命中
	now = now.Add(59 * time.Second)
	_, status, err = SearchWithChain(context.Background(), "q", Options{}, ChainRequest{CacheScope: "u1"})
	require.NoError(t, err)
	require.Equal(t, CacheHit, status)
	require.Equal(t, 1, backupCalls)
	// 61s 后过期
	now = now.Add(2 * time.Second)
	_, status, err = SearchWithChain(context.Background(), "q", Options{}, ChainRequest{CacheScope: "u1"})
	require.NoError(t, err)
	require.Equal(t, CacheMiss, status)
	require.Equal(t, 2, backupCalls)
}

func TestSearchWithChainExplicitEngineMustBeEnabled(t *testing.T) {
	captureSearchSettings(t)
	searxng := &fakeProvider{id: "searxng", perCall: func(int, string, Options) (Response, error) {
		return Response{Provider: "searxng", Results: []Result{resultFor("searxng")}}, nil
	}}
	bing := &fakeProvider{id: "bing", perCall: func(int, string, Options) (Response, error) {
		return Response{Provider: "bing", Results: []Result{resultFor("bing")}}, nil
	}}
	registerFake(t, "searxng", searxng)
	registerFake(t, "bing", bing)
	applySearchSetting(t, map[string]string{
		"provider": "searxng", "provider_order": "[]", "disabled_providers": "[]",
		"explicit_engine_allowlist": "[]",
		"providers":                 `{"searxng":{"searxng_mode":"public"}}`,
	})
	_, _, err := SearchWithChain(context.Background(), "q", Options{}, ChainRequest{Engine: "bing", CacheScope: "u1"})
	require.Error(t, err)
	require.Contains(t, err.Error(), "不在已启用集合与显式白名单内")
	require.Zero(t, bing.callCount(), "未授权的 engine 不得触发上游请求")

	applySearchSetting(t, map[string]string{"explicit_engine_allowlist": `["bing"]`})
	response, _, err := SearchWithChain(context.Background(), "q", Options{}, ChainRequest{Engine: "bing", CacheScope: "u1"})
	require.NoError(t, err)
	require.Equal(t, "bing", response.Provider)
}

func TestSearchWithChainAutoRoutesCJK(t *testing.T) {
	captureSearchSettings(t)
	t.Setenv("BAIDU_API_KEY", "test-key")
	calls := map[string]int{}
	mk := func(id string) *fakeProvider {
		return &fakeProvider{id: id, perCall: func(int, string, Options) (Response, error) {
			calls[id]++
			if id == "bing" {
				return Response{}, newProviderError(id, ClassAuth, 401, "no")
			}
			return Response{Provider: id, Results: []Result{resultFor(id)}}, nil
		}}
	}
	for _, id := range []string{"bing", "baidu", "tavily", "searxng"} {
		registerFake(t, id, mk(id))
	}
	applySearchSetting(t, map[string]string{
		"provider": "auto", "provider_order": `["bing","baidu","tavily","searxng"]`,
		"disabled_providers": "[]",
		"providers":          `{"searxng":{"searxng_mode":"public"}}`,
	})
	response, _, err := SearchWithChain(context.Background(), "人工智能", Options{}, ChainRequest{CacheScope: "u1"})
	require.NoError(t, err)
	require.Equal(t, "baidu", response.Provider, "CJK 头部 bing→baidu：bing 失败后应命中 baidu 而不是 tavily")
	require.Equal(t, 1, calls["bing"])
	require.Equal(t, 1, calls["baidu"])
	require.Zero(t, calls["tavily"])
}

func TestSearchWithChainMultiMergesAndSorts(t *testing.T) {
	captureSearchSettings(t)
	t.Setenv("BAIDU_API_KEY", "test-key")
	one := &fakeProvider{id: "bing", perCall: func(int, string, Options) (Response, error) {
		return Response{Provider: "bing", Results: []Result{
			{Title: "A", URL: "https://a.example.com/x/", Snippet: "a"},
			{Title: "B", URL: "https://b.example.com/", Snippet: "b"},
		}}, nil
	}}
	two := &fakeProvider{id: "baidu", perCall: func(int, string, Options) (Response, error) {
		return Response{Provider: "baidu", Results: []Result{
			{Title: "A2", URL: "https://a.example.com/x", Snippet: "a2"},
			{Title: "C", URL: "https://c.example.com/", Snippet: "c"},
		}}, nil
	}}
	registerFake(t, "bing", one)
	registerFake(t, "baidu", two)
	applySearchSetting(t, map[string]string{
		"provider": "multi", "provider_order": `["bing","baidu"]`, "disabled_providers": "[]",
		"multi_max_engines": "2",
	})
	response, _, err := SearchWithChain(context.Background(), "q", Options{MaxResults: 5}, ChainRequest{CacheScope: "u1"})
	require.NoError(t, err)
	require.Equal(t, "multi", response.Provider)
	require.Len(t, response.Results, 3)
	require.Equal(t, "https://a.example.com/x/", response.Results[0].URL, "合并后保留首个引擎给出的 URL")
	require.Equal(t, []string{"bing", "baidu"}, response.Results[0].SeenIn)
	require.Equal(t, "A", response.Results[0].Title, "保留首个 title")
	require.Equal(t, "B", response.Results[1].Title)
	require.Equal(t, "C", response.Results[2].Title)
	require.Contains(t, response.Note, "enginesUsed: bing,baidu")
}

func TestSearchWithChainMultiAllFailFallsBackToChain(t *testing.T) {
	captureSearchSettings(t)
	t.Setenv("BAIDU_API_KEY", "test-key")
	fail := func(id string) *fakeProvider {
		return &fakeProvider{id: id, perCall: func(int, string, Options) (Response, error) {
			return Response{}, newProviderError(id, ClassInvalidResponse, 200, "empty")
		}}
	}
	registerFake(t, "bing", fail("bing"))
	registerFake(t, "baidu", fail("baidu"))
	searxng := &fakeProvider{id: "searxng", perCall: func(int, string, Options) (Response, error) {
		return Response{Provider: "searxng", Results: []Result{resultFor("searxng")}}, nil
	}}
	registerFake(t, "searxng", searxng)
	// multi 目标只取 auto 路由前 2 个（bing、baidu），两者都失败后回退到单引擎链，
	// 链里还有 searxng 可用。
	applySearchSetting(t, map[string]string{
		"provider": "multi", "provider_order": `["bing","baidu","searxng"]`, "disabled_providers": "[]",
		"multi_max_engines": "2",
		"providers":         `{"searxng":{"searxng_mode":"public"}}`,
	})
	response, _, err := SearchWithChain(context.Background(), "q", Options{}, ChainRequest{CacheScope: "u1"})
	require.NoError(t, err)
	require.Equal(t, "searxng", response.Provider)
	require.Contains(t, response.Note, "multi failed")
}

func TestSearchWithChainTimeoutBudgetExhausted(t *testing.T) {
	captureSearchSettings(t)
	slow := &fakeProvider{id: "searxng", perCall: func(int, string, Options) (Response, error) {
		return Response{}, newProviderError("searxng", ClassTransient, 0, "deadline exceeded")
	}}
	registerFake(t, "searxng", slow)
	applySearchSetting(t, map[string]string{
		"provider": "searxng", "provider_order": "[]", "disabled_providers": "[]",
		"providers":  `{"searxng":{"searxng_mode":"public"}}`,
		"timeout_ms": "500", "total_timeout_ms": "1000",
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err := SearchWithChain(ctx, "q", Options{}, ChainRequest{CacheScope: "u1"})
	require.Error(t, err)
}

func TestSearchWithChainTimeFilterNoteWhenIgnoredByFallback(t *testing.T) {
	captureSearchSettings(t)
	primary := &fakeProvider{id: "searxng", perCall: func(int, string, Options) (Response, error) {
		return Response{}, newProviderError("searxng", ClassAuth, 401, "no")
	}}
	fallback := &fakeProvider{id: "bing", perCall: func(int, string, Options) (Response, error) {
		return Response{Provider: "bing", Results: []Result{resultFor("bing")}}, nil
	}}
	registerFake(t, "searxng", primary)
	registerFake(t, "bing", fallback)
	applySearchSetting(t, map[string]string{
		"provider": "searxng", "provider_order": `["bing"]`, "disabled_providers": "[]",
		"providers": `{"searxng":{"searxng_mode":"public"}}`,
	})
	response, _, err := SearchWithChain(context.Background(), "q", Options{TimeRange: "day"}, ChainRequest{CacheScope: "u1"})
	require.NoError(t, err)
	require.Equal(t, "bing", response.Provider)
	require.Contains(t, response.Note, "time-filter ignored by bing")
}

func TestSearchWithChainPreferredSkippedWhenTimeFiltered(t *testing.T) {
	captureSearchSettings(t)
	bing := &fakeProvider{id: "bing", perCall: func(int, string, Options) (Response, error) {
		t.Fatal("首选不支持时间过滤时应跳过")
		return Response{}, nil
	}}
	searxng := &fakeProvider{id: "searxng", perCall: func(int, string, Options) (Response, error) {
		return Response{Provider: "searxng", Results: []Result{resultFor("searxng")}}, nil
	}}
	registerFake(t, "bing", bing)
	registerFake(t, "searxng", searxng)
	applySearchSetting(t, map[string]string{
		"provider": "bing", "provider_order": `["searxng"]`, "disabled_providers": "[]",
		"providers": `{"searxng":{"searxng_mode":"public"}}`,
	})
	response, _, err := SearchWithChain(context.Background(), "q", Options{TimeRange: "day"}, ChainRequest{CacheScope: "u1"})
	require.NoError(t, err)
	require.Equal(t, "searxng", response.Provider)
	require.Contains(t, response.Note, "preferred skipped (time-filter)")
}

func TestProviderErrorClassification(t *testing.T) {
	cases := []struct {
		status int
		body   string
		want   FailureClass
	}{
		{402, "", ClassQuota},
		{200, "NO_MORE_CREDITS", ClassQuota},
		{401, "", ClassAuth},
		{403, "", ClassAuth},
		{200, "key invalid", ClassAuth},
		{200, "captcha required", ClassBotWall},
		{429, "", ClassTransient},
		{500, "", ClassTransient},
		{200, "unexpected", ClassUnknown},
	}
	for _, tc := range cases {
		failure := failureFromResponse("x", tc.status, http.Header{}, tc.body)
		require.Equal(t, tc.want, failure.Class, fmt.Sprintf("status=%d body=%q", tc.status, tc.body))
		if tc.body != "" {
			require.NotContains(t, failure.Message, tc.body, "上游响应体不得进入错误文案")
		}
		require.NotContains(t, failure.Message, "NO_MORE_CREDITS", "上游文案不得进入错误文案")
	}
}

func TestParseRateLimitHints(t *testing.T) {
	header := http.Header{}
	header.Set("Retry-After", "45")
	duration, limited := parseRateLimitHints(header, "")
	require.Equal(t, 45*time.Second, duration)
	require.True(t, limited)

	header = http.Header{}
	header.Set("Retry-After", "999999")
	duration, _ = parseRateLimitHints(header, "")
	require.Equal(t, maxCooldown, duration, "上限 86400 秒")

	header = http.Header{}
	header.Set("X-RateLimit-Reset", fmt.Sprintf("%d", time.Now().Add(20*time.Second).Unix()))
	duration, _ = parseRateLimitHints(header, "")
	require.InDelta(t, float64(20*time.Second), float64(duration), float64(2*time.Second))

	header = http.Header{}
	header.Set("X-RateLimit-Reset", fmt.Sprintf("%d", time.Now().Add(15*time.Second).UnixMilli()))
	duration, _ = parseRateLimitHints(header, "")
	require.InDelta(t, float64(15*time.Second), float64(duration), float64(2*time.Second))

	header = http.Header{}
	header.Set("Retry-After", "bogus")
	duration, _ = parseRateLimitHints(header, "")
	require.Zero(t, duration, "非法值回退缺省 60s（由编排层处理）")

	header = http.Header{}
	_, limited = parseRateLimitHints(header, "too many requests")
	require.True(t, limited)
}

func TestResultHygieneAndNormalizeURL(t *testing.T) {
	ok, valid := sanitizeResultURL("https://example.com/a?b=1")
	require.True(t, valid)
	require.Equal(t, "https://example.com/a?b=1", ok)
	for _, bad := range []string{
		"", "ftp://example.com", "javascript:alert(1)", "https://user:pw@example.com/",
		"https://example.com/\x01", "https://example.com/‮", "https://example.com/a b",
		"https://example.com/" + strings.Repeat("a", 9000),
	} {
		_, valid := sanitizeResultURL(bad)
		require.False(t, valid, bad)
	}
	require.Equal(t, "https://example.com/a/b?x=1#f",
		normalizeResultURL("HTTPS://Example.COM/a/b/?x=1#f"))
}

func TestCleanSnippet(t *testing.T) {
	require.Equal(t, "hello world", cleanSnippet("bing", "  hello   world  "))
	require.Equal(t, "Title text", cleanSnippet("bing", "# Title\ntext"))
	require.Equal(t, "item body", cleanSnippet("bing", "- [x] item body"))
	require.Equal(t, "quoted", cleanSnippet("bing", "> quoted"))
	require.NotContains(t, cleanSnippet("bing", "Read more about Go programming"), "Read more")
	require.NotContains(t, cleanSnippet("bing", "Subscribe now for updates"), "Subscribe")
	long := strings.Repeat("字", 400)
	require.Equal(t, 300, len([]rune(cleanSnippet("bing", long))))
	require.Equal(t, 400, len([]rune(cleanSnippet("doubao", long))))
}

func TestCacheLRUEvictionAndCapacity(t *testing.T) {
	cache := newResponseCache(3)
	now := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)
	cache.now = func() time.Time { return now }
	for _, key := range []string{"a", "b", "c"} {
		cache.put(key, Response{Provider: key}, time.Minute)
	}
	_, ok := cache.get("a") // 让 a 变为最近使用
	require.True(t, ok)
	cache.put("d", Response{Provider: "d"}, time.Minute)
	require.Equal(t, 3, cache.len())
	_, ok = cache.get("b")
	require.False(t, ok, "最久未用的 b 被淘汰")
	_, ok = cache.get("a")
	require.True(t, ok)
}

func TestCacheReturnsCopy(t *testing.T) {
	cache := newResponseCache(2)
	cache.put("k", Response{Provider: "p", Results: []Result{{Title: "t", SeenIn: []string{"a"}}}}, time.Minute)
	first, ok := cache.get("k")
	require.True(t, ok)
	first.Results[0].Title = "mutated"
	first.Results[0].SeenIn[0] = "mutated"
	second, _ := cache.get("k")
	require.Equal(t, "t", second.Results[0].Title)
	require.Equal(t, []string{"a"}, second.Results[0].SeenIn)
}

func TestBuildCacheKeyDimensions(t *testing.T) {
	req := ChainRequest{CacheScope: "u1", Engines: []string{"bing"}}
	opt := Options{MaxResults: 5, TimeRange: "day", Language: "zh", AllowedDomains: []string{"b.com", "a.com"}}
	base := buildCacheKey(req, "q", opt, "searxng", []string{"searxng", "bing"}, []string{"x"})
	require.NotEmpty(t, base)
	require.Contains(t, base, "allowed=a.com,b.com")
	// 各维度变化都改变键
	require.NotEqual(t, base, buildCacheKey(req, "q2", opt, "searxng", []string{"searxng", "bing"}, []string{"x"}))
	require.NotEqual(t, base, buildCacheKey(req, "q", Options{MaxResults: 6, TimeRange: "day", Language: "zh", AllowedDomains: opt.AllowedDomains}, "searxng", []string{"searxng", "bing"}, []string{"x"}))
	require.NotEqual(t, base, buildCacheKey(req, "q", Options{MaxResults: 5, TimeRange: "week", Language: "zh", AllowedDomains: opt.AllowedDomains}, "searxng", []string{"searxng", "bing"}, []string{"x"}))
	require.NotEqual(t, base, buildCacheKey(req, "q", opt, "bing", []string{"searxng", "bing"}, []string{"x"}))
	require.NotEqual(t, base, buildCacheKey(req, "q", opt, "searxng", []string{"searxng", "bing"}, []string{}))
	require.NotEqual(t, base, buildCacheKey(req, "q", opt, "searxng", []string{"bing", "searxng"}, []string{"x"}))
	// 空 scope 禁用缓存
	require.Empty(t, buildCacheKey(ChainRequest{}, "q", opt, "searxng", nil, nil))
}

func TestSearchWithChainMultiExplicitEnginesWhitelist(t *testing.T) {
	captureSearchSettings(t)
	bing := &fakeProvider{id: "bing", perCall: func(int, string, Options) (Response, error) {
		return Response{Provider: "bing", Results: []Result{
			{Title: "A", URL: "https://a.example.com/", Snippet: "a"},
		}}, nil
	}}
	registerFake(t, "bing", bing)
	applySearchSetting(t, map[string]string{
		"provider": "multi", "provider_order": `["bing"]`, "disabled_providers": "[]",
	})

	// 显式 engines 含未启用 id：参数错误且上游零请求（验收 31/35）。
	_, _, err := SearchWithChain(context.Background(), "q", Options{},
		ChainRequest{Engine: "multi", Engines: []string{"kimi"}})
	require.ErrorIs(t, err, ErrEngineNotAllowed)
	require.Zero(t, bing.callCount())

	// 启用集合内的 id 正常执行。
	response, _, err := SearchWithChain(context.Background(), "q", Options{},
		ChainRequest{Engine: "multi", Engines: []string{"bing"}})
	require.NoError(t, err)
	require.Equal(t, "multi", response.Provider)
	require.Equal(t, 1, bing.callCount())
}
