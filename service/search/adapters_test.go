// 首批 10 个后端中 ddg/ddg_lite/anysearch/exa/tavily/keenable/firecrawl/parallel
// 的适配器契约测试（searxng/bing 已有独立测试文件）。全部 httptest 回环，
// 不发真实网络请求。
package search

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

// swapBaseURL 临时替换适配器的 base URL 变量并返回恢复函数（t.Cleanup 注册）。
func swapBaseURL(t *testing.T, target *string, value string) {
	t.Helper()
	previous := *target
	*target = value
	t.Cleanup(func() { *target = previous })
}

// padBody 把夹具补齐到空页阈值以上（真实 SERP 远大于 500 字节）。
func padBody(body string, minBytes int) string {
	if len(body) <= minBytes {
		body += strings.Repeat("<!--pad-->", (minBytes/len("<!--pad-->"))+1)
	}
	return body
}

// ---------------------------------------------------------------------------
// ddg / ddg_lite
// ---------------------------------------------------------------------------

func ddgHTMLFixture(results string) string {
	body := `<html><body><div id="links" class="results">` + results + `</div></body></html>`
	return padBody(body, ddgEmptyBodyBytes)
}

func TestDdgParsesHTMLResults(t *testing.T) {
	block := `<div class="result results_links result__default">
<div class="links_main links_deep result__body">
<a rel="nofollow" class="result__a" href="//duckduckgo.com/l/?uddg=https%3A%2F%2Fexample.com%2Fdoc&amp;rut=abc">第一<b>条</b>结果</a>
<a class="result__snippet" href="https://example.com/doc">摘要一 &amp; 说明</a>
</div>
</div>
</div>`
	duplicate := strings.Replace(block, "第一<b>条</b>结果", "重复 URL", 1)

	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/html/", r.URL.Path)
		_, _ = w.Write([]byte(ddgHTMLFixture(block + duplicate)))
	}))
	t.Cleanup(server.Close)

	previousInterval := ddgRetryInterval
	ddgRetryInterval = time.Millisecond
	t.Cleanup(func() { ddgRetryInterval = previousInterval })
	swapBaseURL(t, &ddgSearchBaseURL, server.URL+"/html/")

	provider, err := newDdgProvider(ProviderConfig{Name: "ddg"})
	require.NoError(t, err)
	response, err := provider.Search(context.Background(), "new-api", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Len(t, response.Results, 1, "uddg 解包后重复 URL 必须去重")
	require.Equal(t, "https://example.com/doc", response.Results[0].URL)
	require.Equal(t, "第一条结果", response.Results[0].Title)
	require.Equal(t, "摘要一 & 说明", response.Results[0].Snippet)
}

func TestDdgLiteParsesResults(t *testing.T) {
	rows := `<table>
<tr><td><a rel="nofollow" class='result-link' href="https://example.com/lite-one">Lite 结果一</a></td></tr>
<tr><td class='result-snippet'>Lite 摘要一</td></tr>
<tr><td><a rel="nofollow" class='result-link' href="//duckduckgo.com/l/?uddg=https%3A%2F%2Fexample.com%2Flite-two">Lite 结果二</a></td></tr>
<tr><td class='result-snippet'>Lite 摘要二</td></tr>
</table>`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/lite/", r.URL.Path)
		_, _ = w.Write([]byte(padBody("<html><body>"+rows+"</body></html>", ddgEmptyBodyBytes)))
	}))
	t.Cleanup(server.Close)

	previousInterval := ddgRetryInterval
	ddgRetryInterval = time.Millisecond
	t.Cleanup(func() { ddgRetryInterval = previousInterval })
	swapBaseURL(t, &ddgLiteBaseURL, server.URL+"/lite/")

	provider, err := newDdgLiteProvider(ProviderConfig{Name: "ddg_lite"})
	require.NoError(t, err)
	response, err := provider.Search(context.Background(), "new-api", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Len(t, response.Results, 2)
	require.Equal(t, "https://example.com/lite-one", response.Results[0].URL)
	require.Equal(t, "Lite 摘要一", response.Results[0].Snippet)
	require.Equal(t, "https://example.com/lite-two", response.Results[1].URL)
	require.Equal(t, "Lite 摘要二", response.Results[1].Snippet)
}

func TestDdgClassifiesChallengeAndEmptyPage(t *testing.T) {
	previousInterval := ddgRetryInterval
	ddgRetryInterval = time.Millisecond
	t.Cleanup(func() { ddgRetryInterval = previousInterval })

	// 202 反爬页：重试 3 次后以 bot-wall 结束。
	var acceptedCount int32
	server202 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&acceptedCount, 1)
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(strings.Repeat("x", ddgEmptyBodyBytes+1)))
	}))
	t.Cleanup(server202.Close)
	swapBaseURL(t, &ddgSearchBaseURL, server202.URL+"/html/")
	provider, err := newDdgProvider(ProviderConfig{Name: "ddg"})
	require.NoError(t, err)
	_, err = provider.Search(context.Background(), "new-api", Options{MaxResults: 5})
	var failure *ProviderError
	require.ErrorAs(t, err, &failure)
	require.Equal(t, ClassBotWall, failure.Class)
	require.EqualValues(t, ddgMaxAttempts, atomic.LoadInt32(&acceptedCount), "反爬页应按 3 次尝试节奏重试")

	// 200 但含 challenge 文案：bot-wall。
	serverChallenge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(padBody(`<html><body><p>Our systems have detected unusual traffic from your network.</p></body></html>`, ddgEmptyBodyBytes)))
	}))
	t.Cleanup(serverChallenge.Close)
	swapBaseURL(t, &ddgSearchBaseURL, serverChallenge.URL+"/html/")
	_, err = provider.Search(context.Background(), "new-api", Options{MaxResults: 5})
	require.ErrorAs(t, err, &failure)
	require.Equal(t, ClassBotWall, failure.Class)

	// 空页：invalid-response。
	serverEmpty := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html><body></body></html>"))
	}))
	t.Cleanup(serverEmpty.Close)
	swapBaseURL(t, &ddgSearchBaseURL, serverEmpty.URL+"/html/")
	_, err = provider.Search(context.Background(), "new-api", Options{MaxResults: 5})
	require.ErrorAs(t, err, &failure)
	require.Equal(t, ClassInvalidResponse, failure.Class)
}

func TestDdgSearchURLParameters(t *testing.T) {
	provider, err := newDdgProvider(ProviderConfig{Name: "ddg", Region: "cn-zh", SafeSearch: "moderate"})
	require.NoError(t, err)
	ddg := provider.(*ddgProvider)

	url := ddg.searchURL("new-api 网关", Options{Recency: "week"})
	require.Contains(t, url, "q=new-api")
	require.Contains(t, url, "kl=cn-zh")
	require.Contains(t, url, "adlt=0", "moderate 映射为 adlt=0")
	require.Contains(t, url, "df=w")

	strict, err := newDdgProvider(ProviderConfig{Name: "ddg", SafeSearch: "strict"})
	require.NoError(t, err)
	require.Contains(t, strict.(*ddgProvider).searchURL("q", Options{}), "adlt=1")
	defaultSafe, err := newDdgProvider(ProviderConfig{Name: "ddg"})
	require.NoError(t, err)
	require.Contains(t, defaultSafe.(*ddgProvider).searchURL("q", Options{}), "adlt=-1")

	lite, err := newDdgLiteProvider(ProviderConfig{Name: "ddg_lite", Region: "cn-zh"})
	require.NoError(t, err)
	liteURL := lite.(*ddgProvider).searchURL("q", Options{})
	require.NotContains(t, liteURL, "kl=", "lite 不携带 kl 参数")
	require.Contains(t, liteURL, "/lite/")

	_, err = newDdgProvider(ProviderConfig{Name: "ddg", SafeSearch: "wild"})
	require.Error(t, err, "非法 safe_search 必须报错")
}

// ---------------------------------------------------------------------------
// anysearch
// ---------------------------------------------------------------------------

const anysearchOKBody = `{"code":0,"data":{"results":[{"title":"Any 结果","url":"https://example.com/any","snippet":"Any 摘要"}]}}`

func TestAnysearchFallsBackToAnonymousOn401(t *testing.T) {
	t.Setenv("ANYSEARCH_API_KEY", "sk-invalid-test")

	previousIgnored := anysearchIgnoredKeyFingerprints
	anysearchIgnoredKeyFingerprints = map[string]bool{}
	t.Cleanup(func() { anysearchIgnoredKeyFingerprints = previousIgnored })

	var keyedCalls, anonymousCalls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			atomic.AddInt32(&keyedCalls, 1)
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"invalid api key"}`))
			return
		}
		atomic.AddInt32(&anonymousCalls, 1)
		_, _ = w.Write([]byte(anysearchOKBody))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &anysearchBaseURL, server.URL)

	provider, err := newAnysearchProvider(ProviderConfig{Name: "anysearch"})
	require.NoError(t, err)

	response, err := provider.Search(context.Background(), "new-api", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Len(t, response.Results, 1)
	require.Equal(t, anysearchKeyInvalidNote, response.Note, "key 被拒后必须给出结果级提示")
	require.EqualValues(t, 1, atomic.LoadInt32(&keyedCalls))
	require.EqualValues(t, 1, atomic.LoadInt32(&anonymousCalls))
	require.True(t, anysearchIgnoredKeyFingerprints[credentialFingerprint(anysearchProviderID, "sk-invalid-test")],
		"被拒 key 的指纹必须进入进程内忽略表")

	// 第二次调用：sticky 忽略已生效，直接匿名。
	response, err = provider.Search(context.Background(), "new-api", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Len(t, response.Results, 1)
	require.Equal(t, anysearchKeyInvalidNote, response.Note)
	require.EqualValues(t, 1, atomic.LoadInt32(&keyedCalls), "被忽略的 key 不得再次发送")
}

func TestAnysearchAPIErrorCode(t *testing.T) {
	t.Setenv("ANYSEARCH_API_KEY", "")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":42,"message":"bad request shape"}`))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &anysearchBaseURL, server.URL)

	provider, err := newAnysearchProvider(ProviderConfig{Name: "anysearch"})
	require.NoError(t, err)
	_, err = provider.Search(context.Background(), "new-api", Options{MaxResults: 5})
	var failure *ProviderError
	require.ErrorAs(t, err, &failure)
	require.Equal(t, ClassInvalidResponse, failure.Class)
	require.NotContains(t, failure.Message, "bad request shape")
}

// ---------------------------------------------------------------------------
// exa
// ---------------------------------------------------------------------------

func TestExaRESTWithKey(t *testing.T) {
	t.Setenv("EXA_API_KEY", "exa-test-key")
	var payload map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "Bearer exa-test-key", r.Header.Get("Authorization"))
		body, err := common.ReadAllWithLimit(r.Body, 1<<20)
		require.NoError(t, err)
		require.NoError(t, common.Unmarshal(body, &payload))
		_, _ = w.Write([]byte(`{"results":[
			{"title":"Exa 结果","url":"https://example.com/exa","publishedDate":"2026-12-01T00:00:00.000Z","highlights":["Exa 摘要"]},
			{"title":"无摘要","url":"https://example.com/no-highlight","highlights":[]}
		]}`))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &exaRESTBaseURL, server.URL)

	provider, err := newExaProvider(ProviderConfig{Name: "exa"})
	require.NoError(t, err)
	publishedAfter := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	response, err := provider.Search(context.Background(), "new-api", Options{MaxResults: 4, PublishedAfter: publishedAfter})
	require.NoError(t, err)
	require.Len(t, response.Results, 1, "没有 highlights 的结果必须跳过")
	require.Equal(t, "Exa 摘要", response.Results[0].Snippet)
	require.Equal(t, "2026-12-01T00:00:00.000Z", response.Results[0].Date)
	require.Equal(t, "2026-12-01T00:00:00Z", payload["startPublishedDate"])
	require.EqualValues(t, 4, payload["numResults"])
	require.Equal(t, "auto", payload["type"])
}

func TestExaMCPWithoutKey(t *testing.T) {
	t.Setenv("EXA_API_KEY", "")
	var toolName string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "application/json, text/event-stream", r.Header.Get("Accept"))
		body, err := common.ReadAllWithLimit(r.Body, 1<<20)
		require.NoError(t, err)
		var envelope struct {
			Method string `json:"method"`
			Params struct {
				Name string `json:"name"`
			} `json:"params"`
		}
		require.NoError(t, common.Unmarshal(body, &envelope))
		require.Equal(t, "tools/call", envelope.Method)
		toolName = envelope.Params.Name
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: message\ndata: " + `{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"Title: MCP 结果\nURL: https://example.com/mcp\nPublished: 2026-12-02\nHighlights:\nMCP 摘要第一行\nMCP 摘要第二行"}]}}` + "\n\n"))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &exaMCPBaseURL, server.URL)

	provider, err := newExaProvider(ProviderConfig{Name: "exa"})
	require.NoError(t, err)
	response, err := provider.Search(context.Background(), "new-api", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Equal(t, "web_search_exa", toolName)
	require.Len(t, response.Results, 1)
	require.Equal(t, "https://example.com/mcp", response.Results[0].URL)
	require.Equal(t, "MCP 结果", response.Results[0].Title)
	require.Equal(t, "MCP 摘要第一行 MCP 摘要第二行", response.Results[0].Snippet)
	require.Equal(t, "2026-12-02", response.Results[0].Date)
}

func TestExaMCPIsErrorResult(t *testing.T) {
	t.Setenv("EXA_API_KEY", "")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"rate limit exceeded"}],"isError":true}}`))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &exaMCPBaseURL, server.URL)

	provider, err := newExaProvider(ProviderConfig{Name: "exa"})
	require.NoError(t, err)
	_, err = provider.Search(context.Background(), "new-api", Options{MaxResults: 5})
	var failure *ProviderError
	require.ErrorAs(t, err, &failure)
	require.Equal(t, ClassInvalidResponse, failure.Class)
	require.NotContains(t, failure.Message, "rate limit exceeded")
}

// ---------------------------------------------------------------------------
// tavily
// ---------------------------------------------------------------------------

func TestTavilyKeylessAndBearer(t *testing.T) {
	t.Setenv("TAVILY_API_KEY", "")
	var payload map[string]any
	var accessMode, authorization string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		accessMode = r.Header.Get("X-Tavily-Access-Mode")
		authorization = r.Header.Get("Authorization")
		body, err := common.ReadAllWithLimit(r.Body, 1<<20)
		require.NoError(t, err)
		require.NoError(t, common.Unmarshal(body, &payload))
		_, _ = w.Write([]byte(`{"results":[{"title":"Tavily 结果","url":"https://example.com/tavily","content":"Tavily 摘要"}]}`))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &tavilyBaseURL, server.URL)

	provider, err := newTavilyProvider(ProviderConfig{Name: "tavily"})
	require.NoError(t, err)
	response, err := provider.Search(context.Background(), "new-api", Options{MaxResults: 25, Recency: "week"})
	require.NoError(t, err)
	require.Len(t, response.Results, 1)
	require.Equal(t, "keyless", accessMode, "无 key 必须声明 keyless 档")
	require.Empty(t, authorization)
	require.EqualValues(t, 20, payload["max_results"], "max_results 上限 20")
	require.Equal(t, "week", payload["time_range"])

	t.Setenv("TAVILY_API_KEY", "tvly-test-key")
	_, err = provider.Search(context.Background(), "new-api", Options{MaxResults: 3})
	require.NoError(t, err)
	require.Equal(t, "Bearer tvly-test-key", authorization)
	require.Empty(t, accessMode, "有 key 时不带 keyless 头")
}

// ---------------------------------------------------------------------------
// keenable
// ---------------------------------------------------------------------------

func TestKeenableRelativeTimeFormat(t *testing.T) {
	cases := map[int]string{0: "12h", 1: "1d", 7: "7d", 29: "29d", 30: "1mo", 90: "3mo", 365: "1y", 730: "2y"}
	for days, want := range cases {
		require.Equal(t, want, formatKeenableRelative(days), "days=%d", days)
	}
}

func TestKeenableRESTPublishedAfter(t *testing.T) {
	t.Setenv("KEENABLE_API_KEY", "kn-test-key")
	var payload map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "kn-test-key", r.Header.Get("X-Api-Key"))
		body, err := common.ReadAllWithLimit(r.Body, 1<<20)
		require.NoError(t, err)
		require.NoError(t, common.Unmarshal(body, &payload))
		_, _ = w.Write([]byte(`{"results":[{"title":"Keenable 结果","url":"https://example.com/kb","description":"描述回退","published_at":"2026-12-03T08:00:00Z"}]}`))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &keenableRESTBaseURL, server.URL)

	provider, err := newKeenableProvider(ProviderConfig{Name: "keenable"})
	require.NoError(t, err)
	response, err := provider.Search(context.Background(), "new-api", Options{MaxResults: 5, Recency: "month"})
	require.NoError(t, err)
	require.Len(t, response.Results, 1)
	require.Equal(t, "描述回退", response.Results[0].Snippet, "snippet 为空时回退 description")
	require.Equal(t, "1mo", payload["published_after"], "30 天换算为 1mo")
	require.Equal(t, "realtime", payload["mode"])
}

func TestKeenableMCPPublishedAfterSnippets(t *testing.T) {
	t.Setenv("KEENABLE_API_KEY", "")
	var args map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := common.ReadAllWithLimit(r.Body, 1<<20)
		require.NoError(t, err)
		var envelope struct {
			Params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			} `json:"params"`
		}
		require.NoError(t, common.Unmarshal(body, &envelope))
		require.Equal(t, "search_web_pages", envelope.Params.Name)
		args = envelope.Params.Arguments
		_, _ = w.Write([]byte(`{"result":{"content":[{"type":"text","text":"Title: KB MCP\nURL: https://example.com/kbmcp\nSnippets:\nKB 摘要"}]}}`))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &keenableMCPBaseURL, server.URL)

	provider, err := newKeenableProvider(ProviderConfig{Name: "keenable"})
	require.NoError(t, err)
	response, err := provider.Search(context.Background(), "new-api", Options{MaxResults: 5, Recency: "day"})
	require.NoError(t, err)
	require.Len(t, response.Results, 1)
	require.Equal(t, "KB 摘要", response.Results[0].Snippet)
	require.Equal(t, "1d", args["published_after"])
}

// ---------------------------------------------------------------------------
// firecrawl
// ---------------------------------------------------------------------------

func TestFirecrawlLimitAndTbs(t *testing.T) {
	t.Setenv("FIRECRAWL_API_KEY", "")
	var payload map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := common.ReadAllWithLimit(r.Body, 1<<20)
		require.NoError(t, err)
		require.NoError(t, common.Unmarshal(body, &payload))
		_, _ = w.Write([]byte(`{"data":{"web":[{"title":"FC 结果","url":"https://example.com/fc","description":"FC 摘要"}]}}`))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &firecrawlBaseURL, server.URL)

	provider, err := newFirecrawlProvider(ProviderConfig{Name: "firecrawl"})
	require.NoError(t, err)
	_, err = provider.Search(context.Background(), "new-api", Options{MaxResults: 25})
	require.NoError(t, err)
	require.EqualValues(t, 10, payload["limit"], "limit 上限 10")

	_, err = provider.Search(context.Background(), "new-api", Options{MaxResults: 5, Recency: "week"})
	require.NoError(t, err)
	require.Equal(t, "qdr:w", payload["tbs"])

	publishedAfter := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	_, err = provider.Search(context.Background(), "new-api", Options{MaxResults: 5, PublishedAfter: publishedAfter})
	require.NoError(t, err)
	require.Equal(t, "cdr:1,cd_min:12/1/2026", payload["tbs"], "绝对日期使用 cdr 语法")
}

// ---------------------------------------------------------------------------
// parallel
// ---------------------------------------------------------------------------

const parallelResultsJSON = `{"results":[{"title":"Parallel 结果","url":"https://example.com/parallel","excerpts":["Parallel 摘要"],"publish_date":"2026-12-04"}]}`

func TestParallelRESTWithKey(t *testing.T) {
	t.Setenv("PARALLEL_API_KEY", "pl-test-key")
	var payload map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "pl-test-key", r.Header.Get("X-Api-Key"))
		body, err := common.ReadAllWithLimit(r.Body, 1<<20)
		require.NoError(t, err)
		require.NoError(t, common.Unmarshal(body, &payload))
		_, _ = w.Write([]byte(parallelResultsJSON))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &parallelRESTBaseURL, server.URL)

	provider, err := newParallelProvider(ProviderConfig{Name: "parallel"})
	require.NoError(t, err)
	publishedAfter := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	response, err := provider.Search(context.Background(), "new-api", Options{MaxResults: 5, PublishedAfter: publishedAfter})
	require.NoError(t, err)
	require.Len(t, response.Results, 1)
	require.Equal(t, "Parallel 摘要", response.Results[0].Snippet)
	require.Equal(t, "2026-12-04", response.Results[0].Date)
	advanced := payload["advanced_settings"].(map[string]any)
	policy := advanced["source_policy"].(map[string]any)
	require.Equal(t, "2026-12-01", policy["after_date"])
	require.Equal(t, "fast", payload["mode"])
}

func TestParallelMCPWithoutKey(t *testing.T) {
	t.Setenv("PARALLEL_API_KEY", "")
	var args map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := common.ReadAllWithLimit(r.Body, 1<<20)
		require.NoError(t, err)
		var envelope struct {
			Params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			} `json:"params"`
		}
		require.NoError(t, common.Unmarshal(body, &envelope))
		require.Equal(t, "web_search", envelope.Params.Name)
		args = envelope.Params.Arguments
		inner, err := common.Marshal(parallelResultsJSON)
		require.NoError(t, err)
		_, _ = w.Write([]byte(`{"result":{"content":[{"type":"text","text":` + string(inner) + `}]}}`))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &parallelMCPBaseURL, server.URL)

	provider, err := newParallelProvider(ProviderConfig{Name: "parallel"})
	require.NoError(t, err)
	response, err := provider.Search(context.Background(), "new-api", Options{MaxResults: 5, Recency: "week"})
	require.NoError(t, err)
	require.Len(t, response.Results, 1)
	require.Equal(t, "https://example.com/parallel", response.Results[0].URL)
	objective := args["objective"].(string)
	require.Contains(t, objective, "prefer results published after", "MCP 无时间参数，退化为 objective 软提示")
	sessionID, _ := args["session_id"].(string)
	require.Len(t, sessionID, 32)
}

// ---------------------------------------------------------------------------
// MCP envelope 解析（SSE / JSON-RPC 错误）
// ---------------------------------------------------------------------------

func TestParseMCPEnvelopeVariants(t *testing.T) {
	// SSE：取第一条可解析 data 帧。
	envelope, err := parseMCPEnvelope([]byte("event: message\ndata: {\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"ok\"}]}}\n\n"))
	require.NoError(t, err)
	require.NotNil(t, envelope.Result)
	require.Equal(t, "ok", envelope.Result.Content[0].Text)

	// 纯 JSON。
	envelope, err = parseMCPEnvelope([]byte(`{"result":{"isError":true}}`))
	require.NoError(t, err)
	require.True(t, envelope.Result.IsError)

	// SSE 无可解析帧。
	_, err = parseMCPEnvelope([]byte("event: message\ndata: not-json\n\n"))
	require.Error(t, err)

	// 非 JSON 非 SSE。
	_, err = parseMCPEnvelope([]byte("<html>oops</html>"))
	require.Error(t, err)
}

func TestCallMCPToolJSONRPCError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"error":{"message":"tool exploded"}}`))
	}))
	t.Cleanup(server.Close)

	_, err := callMCPTool(context.Background(), "exa", server.URL, "web_search_exa", map[string]any{"query": "q"})
	var failure *ProviderError
	require.ErrorAs(t, err, &failure)
	require.Equal(t, ClassInvalidResponse, failure.Class)
	require.NotContains(t, failure.Message, "tool exploded")

	serverNoResult := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1}`))
	}))
	t.Cleanup(serverNoResult.Close)
	_, err = callMCPTool(context.Background(), "exa", serverNoResult.URL, "web_search_exa", map[string]any{"query": "q"})
	require.ErrorAs(t, err, &failure)
	require.Contains(t, failure.Message, "no result")
}

// TestSplitTitleBlocks 覆盖 RE2 无 lookahead 的行扫描替代实现（dsh 的
// /\n(?=Title:)/ 语义：首块可以是不含 URL 的前导文本，由解析侧过滤）。
func TestSplitTitleBlocks(t *testing.T) {
	text := fmt.Sprintf("intro line\nTitle: 第一条\nURL: https://a.example\nHighlights:\n摘要\nTitle: 第二条\nURL: https://b.example")
	blocks := splitTitleBlocks(text)
	require.Len(t, blocks, 3)
	require.Equal(t, "intro line", blocks[0])
	require.Contains(t, blocks[1], "https://a.example")
	require.NotContains(t, blocks[1], "https://b.example")
	require.Contains(t, blocks[2], "https://b.example")

	entries := parseTitleURLBlocks(text, "Highlights:")
	require.Len(t, entries, 2, "无 URL 的前导块必须被过滤")
	require.Equal(t, "https://a.example", entries[0].url)
	require.Equal(t, "摘要", entries[0].snippet)
}
