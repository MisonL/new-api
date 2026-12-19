package search

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// bingSERPFixture 是一段最小可用的 Bing SERP 片段（li.b_algo 结构）。
func bingSERPFixture(title, url, snippet string) string {
	body := `<html><body><ol class="b_results">` +
		`<li class="b_algo"><h2><a href="` + url + `">` + title + `</a></h2>` +
		`<p>` + snippet + `</p></li>` +
		`</ol></body></html>`
	// 真实 SERP 远大于 500 字节；适配器把 <=500 字节判为空响应，夹具要补齐到这个阈值以上。
	if len(body) <= bingEmptyBodyBytes {
		body += strings.Repeat("<!--pad-->", (bingEmptyBodyBytes/len("<!--pad-->"))+1)
	}
	return body
}

func newBingProviderForTest(t *testing.T, baseURL string) Provider {
	t.Helper()
	previous := bingSearchBaseURL
	bingSearchBaseURL = baseURL
	t.Cleanup(func() { bingSearchBaseURL = previous })
	previousInterval := bingRetryInterval
	bingRetryInterval = time.Millisecond
	t.Cleanup(func() { bingRetryInterval = previousInterval })

	provider, err := newBingProvider(ProviderConfig{Name: "bing", BingMarket: "zh-CN", SafeSearch: "off"})
	require.NoError(t, err)
	return provider
}

func TestBingParsesSERPFixture(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/search", r.URL.Path)
		require.Equal(t, "new-api", r.URL.Query().Get("q"))
		require.Equal(t, "zh-CN", r.URL.Query().Get("mkt"))
		require.Equal(t, "off", r.URL.Query().Get("adlt"))
		require.NotEmpty(t, r.Header.Get("User-Agent"))
		_, _ = w.Write([]byte(bingSERPFixture("new-api 网关", "https://example.com/doc", "统一 AI 网关文档")))
	}))
	t.Cleanup(server.Close)

	provider := newBingProviderForTest(t, server.URL+"/search")
	response, err := provider.Search(context.Background(), "new-api", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Len(t, response.Results, 1)
	require.Equal(t, "https://example.com/doc", response.Results[0].URL)
	require.Equal(t, "new-api 网关", response.Results[0].Title)
	require.Equal(t, "统一 AI 网关文档", response.Results[0].Snippet)
}

func TestBingIrrelevantResultsAreZeroResults(t *testing.T) {
	// Bing 在查不到时会返回无关的缓存 SERP：必须判 0 结果触发回退。
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(bingSERPFixture("菜谱大全", "https://example.com/recipe", "如何做红烧肉")))
	}))
	t.Cleanup(server.Close)

	provider := newBingProviderForTest(t, server.URL)
	_, err := provider.Search(context.Background(), "kubernetes ingress", Options{MaxResults: 5})
	require.Error(t, err)
	var failure *ProviderError
	require.ErrorAs(t, err, &failure)
	require.Equal(t, ClassInvalidResponse, failure.Class)
}

func TestBingChallengePageIsBotWall(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := bingSERPFixture("x", "https://example.com/x", "y") + "PoWChallengeSolver"
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)

	provider := newBingProviderForTest(t, server.URL)
	_, err := provider.Search(context.Background(), "x", Options{MaxResults: 5})
	require.Error(t, err)
	var failure *ProviderError
	require.ErrorAs(t, err, &failure)
	require.Equal(t, ClassBotWall, failure.Class)
}

func TestBingTinyBodyRetriesThenFails(t *testing.T) {
	var hits int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		_, _ = w.Write([]byte("<html></html>"))
	}))
	t.Cleanup(server.Close)

	provider := newBingProviderForTest(t, server.URL)
	_, err := provider.Search(context.Background(), "x", Options{MaxResults: 5})
	require.Error(t, err)
	require.Equal(t, int32(bingMaxAttempts), atomic.LoadInt32(&hits), "空响应最多 3 次尝试")
	var failure *ProviderError
	require.True(t, errors.As(err, &failure))
	require.Equal(t, ClassInvalidResponse, failure.Class)
}

func TestBingNetworkErrorIsTransientNotRetriedInAdapter(t *testing.T) {
	// 端口 1 不可达：适配器不叠加重试，交给编排层的 transient 一次重试。
	var hits int32
	provider := &bingProvider{market: "zh-CN", safeSearch: "off", timeout: 200 * time.Millisecond}
	previous := bingSearchBaseURL
	bingSearchBaseURL = "http://127.0.0.1:1"
	t.Cleanup(func() { bingSearchBaseURL = previous })

	_, err := provider.Search(context.Background(), "x", Options{MaxResults: 5})
	require.Error(t, err)
	var failure *ProviderError
	require.ErrorAs(t, err, &failure)
	require.Equal(t, ClassTransient, failure.Class)
	require.Zero(t, atomic.LoadInt32(&hits))
}

func TestBingSafeSearchValues(t *testing.T) {
	_, err := newBingProvider(ProviderConfig{Name: "bing", SafeSearch: "minimal"})
	require.Error(t, err)
	provider, err := newBingProvider(ProviderConfig{Name: "bing", BingMarket: "en-US", SafeSearch: "strict"})
	require.NoError(t, err)
	bing := provider.(*bingProvider)
	require.Equal(t, "strict", bing.safeSearch)
	require.Equal(t, "en-US", bing.market)
	require.Contains(t, bing.searchURL("q"), "adlt=strict")
	require.Contains(t, bing.searchURL("q"), "mkt=en-US")
}

func TestQueryTokens(t *testing.T) {
	// 拉丁/数字取长度 >=2 的词
	tokens := queryTokens("Kubernetes Ingress 42")
	require.Contains(t, tokens, "kubernetes")
	require.Contains(t, tokens, "ingress")
	require.Contains(t, tokens, "42")
	require.NotContains(t, tokens, "a", "单字符不作为匹配 token（过宽）")
	// CJK 取单字与相邻二元组
	tokens = queryTokens("人工智能")
	require.Contains(t, tokens, "人")
	require.Contains(t, tokens, "人工")
	require.Contains(t, tokens, "工智")
	require.Empty(t, queryTokens(" a "))
}

func TestBingResultsRelevant(t *testing.T) {
	results := []Result{{Title: "Go 语言", URL: "https://go.dev", Snippet: "一个编程"}}
	require.True(t, bingResultsRelevant("Go", results))
	require.True(t, bingResultsRelevant("编程 语言", results))
	require.False(t, bingResultsRelevant("python", results))
	// 无 token 时不额外判负
	require.True(t, bingResultsRelevant("!", results))
}
