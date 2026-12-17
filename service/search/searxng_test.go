package search

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

// searxngFixture 启动一个返回固定 JSON 的 SearXNG 夹具。
func searxngFixture(t *testing.T, body string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/search" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server
}

func searxngProviderFor(t *testing.T, cfg ProviderConfig) Provider {
	t.Helper()
	provider, err := newSearxngProvider(cfg)
	require.NoError(t, err)
	return provider
}

func TestSearxngLocalModeParsesResultsInfoboxesAndAnswers(t *testing.T) {
	server := searxngFixture(t, `{
		"results": [
			{"url": "https://example.com/a", "title": "A", "content": "content a"},
			{"url": "https://example.com/b", "title": "B", "content": "content b"}
		],
		"infoboxes": [
			{"infobox": "Info", "content": "info content", "urls": [{"url": "https://example.com/info"}]}
		],
		"answers": ["answer one", "answer two"]
	}`)
	provider := searxngProviderFor(t, ProviderConfig{Name: "searxng", SearxngMode: "local", Endpoint: server.URL, Language: "zh"})

	response, err := provider.Search(context.Background(), "query", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Len(t, response.Results, 3, "results 与 infoboxes 都进结果")
	require.Equal(t, "https://example.com/a", response.Results[0].URL)
	require.Equal(t, "https://example.com/info", response.Results[2].URL)
	require.Equal(t, "answer one\nanswer two", response.Answer)
}

func TestSearxngAnswersOnlyReturnsEmptyResults(t *testing.T) {
	server := searxngFixture(t, `{"results": [], "answers": ["only answer"]}`)
	provider := searxngProviderFor(t, ProviderConfig{Name: "searxng", SearxngMode: "local", Endpoint: server.URL, Language: "zh"})

	response, err := provider.Search(context.Background(), "query", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Empty(t, response.Results)
	require.Equal(t, "only answer", response.Answer)
}

func TestSearxngModeIsStrict(t *testing.T) {
	// local 缺 endpoint 直接报错，不回退到 public
	_, err := newSearxngProvider(ProviderConfig{Name: "searxng", SearxngMode: "local"})
	require.Error(t, err)
	// custom 缺 endpoints 直接报错，不偷用公网池
	_, err = newSearxngProvider(ProviderConfig{Name: "searxng", SearxngMode: "custom"})
	require.Error(t, err)
	// public 忽略 endpoint
	provider, err := newSearxngProvider(ProviderConfig{Name: "searxng", SearxngMode: "public", Endpoint: "http://127.0.0.1:1"})
	require.NoError(t, err)
	searxng, ok := provider.(*searxngProvider)
	require.True(t, ok)
	require.Equal(t, trimSlashes(publicSearxngInstances), searxng.endpoints)
	// 非法模式
	_, err = newSearxngProvider(ProviderConfig{Name: "searxng", SearxngMode: "weird"})
	require.Error(t, err)
}

func TestSearxngCustomDualSendMergesBothHitsFirst(t *testing.T) {
	first := searxngFixture(t, `{"results": [
		{"url": "https://example.com/shared", "title": "first shared", "content": "x"},
		{"url": "https://example.com/onlyfirst", "title": "only first", "content": "y"}
	]}`)
	second := searxngFixture(t, `{"results": [
		{"url": "https://example.com/shared/", "title": "second shared", "content": "z"},
		{"url": "https://example.com/onlysecond", "title": "only second", "content": "w"}
	]}`)
	provider := searxngProviderFor(t, ProviderConfig{
		Name: "searxng", SearxngMode: "custom", Endpoints: []string{first.URL, second.URL}, Language: "zh",
	})

	response, err := provider.Search(context.Background(), "query", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Len(t, response.Results, 3)
	require.Equal(t, "https://example.com/shared", response.Results[0].URL, "两实例都命中的条目优先置前")
	require.Equal(t, "first shared", response.Results[0].Title, "保留首次出现的标题")
	require.Equal(t, "https://example.com/onlyfirst", response.Results[1].URL)
	require.Equal(t, "https://example.com/onlysecond", response.Results[2].URL)
}

func TestSearxngCustomSingleSuccessUsesThatInstance(t *testing.T) {
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(failing.Close)
	working := searxngFixture(t, `{"results": [{"url": "https://example.com/ok", "title": "ok", "content": "c"}]}`)

	provider := searxngProviderFor(t, ProviderConfig{
		Name: "searxng", SearxngMode: "custom", Endpoints: []string{failing.URL, working.URL}, Language: "zh",
	})
	response, err := provider.Search(context.Background(), "query", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Len(t, response.Results, 1)
	require.Equal(t, "https://example.com/ok", response.Results[0].URL)
}

func TestSearxngLocalFailureDoesNotFallBackToOtherMode(t *testing.T) {
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(failing.Close)
	provider := searxngProviderFor(t, ProviderConfig{Name: "searxng", SearxngMode: "local", Endpoint: failing.URL, Language: "zh"})

	_, err := provider.Search(context.Background(), "query", Options{MaxResults: 5})
	require.Error(t, err)
	var failure *ProviderError
	require.ErrorAs(t, err, &failure)
	require.Equal(t, ClassTransient, failure.Class)
	require.NotContains(t, failure.Message, failing.URL, "错误文案不得包含 endpoint")
}

func TestSearxngLanguageDetection(t *testing.T) {
	provider := searxngProviderFor(t, ProviderConfig{Name: "searxng", SearxngMode: "local", Endpoint: "http://127.0.0.1:8888", Language: "en"})
	searxng := provider.(*searxngProvider)
	require.Equal(t, "ja", searxng.resolveLanguage("こんにちは"))
	require.Equal(t, "ko", searxng.resolveLanguage("안녕하세요"))
	require.Equal(t, "ru", searxng.resolveLanguage("привет"))
	require.Equal(t, "zh-CN", searxng.resolveLanguage("你好"))
	require.Equal(t, "en", searxng.resolveLanguage("hello"), "检测不到时按配置语言映射")

	// 显式锁定优先于检测
	searxng.language = "ja"
	require.Equal(t, "ja", searxng.resolveLanguage("你好"))
	// zh-Hans 归一为 zh-CN
	searxng.language = "zh-Hans"
	require.Equal(t, "zh-CN", searxng.resolveLanguage("hello"))
	// all/none 保留
	searxng.language = "all"
	require.Equal(t, "all", searxng.resolveLanguage("hello"))
}

func TestSearxngTimeRangeOnlyAcceptsFixedBands(t *testing.T) {
	require.Equal(t, "day", searxngTimeRange(Options{Recency: "day"}))
	require.Equal(t, "week", searxngTimeRange(Options{Recency: "week"}))
	require.Equal(t, "month", searxngTimeRange(Options{Recency: "month"}))
	require.Equal(t, "year", searxngTimeRange(Options{Recency: "year"}))
	require.Empty(t, searxngTimeRange(Options{Recency: "hour"}))
	require.Empty(t, searxngTimeRange(Options{}))
}
