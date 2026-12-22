// 付费 15 后端适配器契约测试（方案 §5 验收 34/39）：请求形状、鉴权头、
// 时间映射、解析、错误码与缺 key 行为。全部 httptest 回环，不发真实网络请求。
package search

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

// decodeBody 读取请求体 JSON（测试断言用）。
func decodeBody(t *testing.T, r *http.Request) map[string]any {
	t.Helper()
	raw, err := io.ReadAll(r.Body)
	require.NoError(t, err)
	var payload map[string]any
	require.NoError(t, common.UnmarshalJsonStr(string(raw), &payload))
	return payload
}

// ---------------------------------------------------------------------------
// perplexity（独立 Search API）
// ---------------------------------------------------------------------------

func TestPerplexitySearchAPI(t *testing.T) {
	t.Setenv("PERPLEXITY_API_KEY", "pplx-test")

	var bodies []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPost, r.Method)
		require.Equal(t, "/search", r.URL.Path, "必须调用独立 Search API 而不是 chat/completions")
		require.Equal(t, "Bearer pplx-test", r.Header.Get("Authorization"))
		bodies = append(bodies, decodeBody(t, r))
		_, _ = w.Write([]byte(`{"results":[
			{"url":"https://example.com/a","title":"A","snippet":"摘 A","date":"2026-12-01"},
			{"url":"https://example.com/b","title":"B","snippet":"摘 B","last_updated":"2026-11-30T10:00:00Z"}
		]}`))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &perplexitySearchBaseURL, server.URL+"/search")

	provider, err := newPerplexityProvider(ProviderConfig{Name: "perplexity"})
	require.NoError(t, err)
	response, err := provider.Search(context.Background(), "new-api", Options{MaxResults: 13, TimeRange: "hour"})
	require.NoError(t, err)
	require.Len(t, response.Results, 2)
	require.Empty(t, response.Answer, "Perplexity 不填 Answer")
	require.Equal(t, "https://example.com/a", response.Results[0].URL)
	require.Equal(t, "2026-12-01", response.Results[0].Date)
	require.Equal(t, "2026-11-30T10:00:00Z", response.Results[1].Date, "date 缺失时用 last_updated")

	require.Len(t, bodies, 1)
	require.Equal(t, "new-api", bodies[0]["query"])
	require.EqualValues(t, 13, bodies[0]["max_results"], "max_results 按上游透传")
	require.Equal(t, "web", bodies[0]["search_type"])
	require.Equal(t, "hour", bodies[0]["search_recency_filter"], "time_range=hour 映射为 hour（验收 39）")
	require.NotContains(t, bodies[0], "model", "不得出现 chat/completions 形态的字段")
}

func TestPerplexityOptionalParams(t *testing.T) {
	t.Setenv("PERPLEXITY_API_KEY", "pplx-test")

	var bodies []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bodies = append(bodies, decodeBody(t, r))
		_, _ = w.Write([]byte(`{"results":[]}`))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &perplexitySearchBaseURL, server.URL)

	// 未配置可选参数时只带默认 search_type=web，不带 country / search_language_filter。
	provider, err := newPerplexityProvider(ProviderConfig{Name: "perplexity"})
	require.NoError(t, err)
	_, err = provider.Search(context.Background(), "q", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Len(t, bodies, 1)
	require.Equal(t, "web", bodies[0]["search_type"])
	require.NotContains(t, bodies[0], "country")
	require.NotContains(t, bodies[0], "search_language_filter")

	// 配置后按上游要求透传（归一在 providerConfigFrom，见 provider_test.go）：
	// country 大写、语言码小写去重，适配器原样下发。
	configured, err := newPerplexityProvider(ProviderConfig{
		Name:                 "perplexity",
		SearchType:           "fast",
		Country:              "US",
		SearchLanguageFilter: []string{"en", "zh"},
	})
	require.NoError(t, err)
	_, err = configured.Search(context.Background(), "q", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Len(t, bodies, 2)
	require.Equal(t, "fast", bodies[1]["search_type"])
	require.Equal(t, "US", bodies[1]["country"])
	require.Equal(t, []any{"en", "zh"}, bodies[1]["search_language_filter"])
}

func TestPerplexityRecencyTierAndErrors(t *testing.T) {
	t.Setenv("PERPLEXITY_API_KEY", "pplx-test")

	var body map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body = decodeBody(t, r)
		switch r.URL.Query().Get("mode") {
		case "error-body":
			_, _ = w.Write([]byte(`{"error":{"message":"bad request shape"},"results":null}`))
		case "429":
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":"rate limited"}`))
		default:
			_, _ = w.Write([]byte(`{"results":[]}`))
		}
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &perplexitySearchBaseURL, server.URL)

	provider, err := newPerplexityProvider(ProviderConfig{Name: "perplexity"})
	require.NoError(t, err)

	// 固定档 week 透传。
	response, err := provider.Search(context.Background(), "q", Options{MaxResults: 5, Recency: "week"})
	require.NoError(t, err)
	require.Empty(t, response.Results, "空结果交给链层按 invalid-response 回退")
	require.Equal(t, "week", body["search_recency_filter"])

	// HTTP 200 正文 error 视为业务错误。
	swapBaseURL(t, &perplexitySearchBaseURL, server.URL+"?mode=error-body")
	_, err = provider.Search(context.Background(), "q", Options{MaxResults: 5})
	var failure *ProviderError
	require.ErrorAs(t, err, &failure)
	require.NotContains(t, failure.Message, "bad request shape")

	// 429 + Retry-After。
	swapBaseURL(t, &perplexitySearchBaseURL, server.URL+"?mode=429")
	_, err = provider.Search(context.Background(), "q", Options{MaxResults: 5})
	require.ErrorAs(t, err, &failure)
	require.Equal(t, ClassTransient, failure.Class)
	require.True(t, failure.RateLimited)
	require.Equal(t, 30, int(failure.RetryAfter.Seconds()))
}

// ---------------------------------------------------------------------------
// deepseek_official
// ---------------------------------------------------------------------------

func TestDeepseekOfficialAdapter(t *testing.T) {
	t.Setenv("DEEPSEEK_API_KEY", "ds-test")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/anthropic/v1/messages", r.URL.Path)
		require.Equal(t, "ds-test", r.Header.Get("x-api-key"))
		require.Equal(t, "Bearer ds-test", r.Header.Get("Authorization"))
		require.Equal(t, "2023-06-01", r.Header.Get("anthropic-version"))
		payload := decodeBody(t, r)
		require.Equal(t, "deepseek-v4-flash", payload["model"])
		require.EqualValues(t, 4096, payload["max_tokens"])
		tools := payload["tools"].([]any)
		require.Equal(t, "web_search_20250305", tools[0].(map[string]any)["type"])
		require.EqualValues(t, 1, tools[0].(map[string]any)["max_uses"])
		messages := payload["messages"].([]any)
		content := messages[0].(map[string]any)["content"].([]any)
		require.Contains(t, content[0].(map[string]any)["text"], "Perform a web search for the query: new-api")
		_, _ = w.Write([]byte(`{"content":[
			{"type":"text","text":"answer","citations":[{"url":"https://example.com/a","cited_text":"引用 A"}]},
			{"type":"web_search_tool_result","content":[
				{"type":"web_search_result","url":"https://example.com/a","title":"A","page_age":"2 days ago"},
				{"type":"web_search_result","url":"https://example.com/b","title":"B"}
			]}
		]}`))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &deepseekMessagesBaseURL, server.URL+"/anthropic/v1/messages")

	provider, err := newDeepseekOfficialProvider(ProviderConfig{Name: "deepseek_official"})
	require.NoError(t, err)
	response, err := provider.Search(context.Background(), "new-api", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Len(t, response.Results, 2)
	require.Equal(t, "引用 A", response.Results[0].Snippet)
	require.Empty(t, response.Results[1].Snippet)
	require.Empty(t, response.Answer)
}

// ---------------------------------------------------------------------------
// serpbase / serply / you
// ---------------------------------------------------------------------------

func TestSerpbaseAdapter(t *testing.T) {
	t.Setenv("SERPBASE_API_KEY", "sb-test")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/google/search", r.URL.Path)
		require.Equal(t, "sb-test", r.Header.Get("X-API-Key"))
		payload := decodeBody(t, r)
		require.Equal(t, "zh-CN", payload["hl"], "language=zh 映射 hl=zh-CN")
		require.Equal(t, "cn", payload["gl"])
		require.EqualValues(t, 1, payload["page"])
		if payload["q"] == "badkey" {
			_, _ = w.Write([]byte(`{"status":1001,"error":"invalid key"}`))
			return
		}
		require.Equal(t, "new-api", payload["q"])
		_, _ = w.Write([]byte(`{"status":0,"organic":[
			{"link":"https://example.com/a","title":"A","snippet":"摘 A","published_at":"2026-12-01"},
			{"link":"https://example.com/b","title":"B","snippet":"摘 B","date":"2026-11-01"}
		]}`))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &serpbaseBaseURL, server.URL+"/google/search")

	provider, err := newSerpbaseProvider(ProviderConfig{Name: "serpbase", Language: "zh"})
	require.NoError(t, err)
	response, err := provider.Search(context.Background(), "new-api", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Len(t, response.Results, 2)
	require.Equal(t, "2026-12-01", response.Results[0].Date)
	require.Equal(t, "2026-11-01", response.Results[1].Date, "published_at 缺失时用 date")

	// status=1001 → auth 失败（HTTP 200 业务错误）。
	_, err = provider.Search(context.Background(), "badkey", Options{MaxResults: 5})
	var failure *ProviderError
	require.ErrorAs(t, err, &failure)
	require.Equal(t, ClassAuth, failure.Class)
}

func TestSerplyAdapter(t *testing.T) {
	t.Setenv("SERPLY_API_KEY", "sp-test")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodGet, r.Method)
		require.Equal(t, "/v1/search", r.URL.Path)
		require.Equal(t, "sp-test", r.Header.Get("X-Api-Key"))
		query := r.URL.Query()
		require.Equal(t, "new-api", query.Get("q"))
		require.Equal(t, "10", query.Get("num"), "num 上限 10")
		require.Equal(t, "ja", query.Get("hl"), "language=ja 映射 hl=ja")
		require.Equal(t, "jp", query.Get("gl"))
		_, _ = w.Write([]byte(`{"results":[{"link":"https://example.com/a","title":"A","description":"摘 A"}]}`))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &serplyBaseURL, server.URL+"/v1/search")

	provider, err := newSerplyProvider(ProviderConfig{Name: "serply", Language: "ja"})
	require.NoError(t, err)
	response, err := provider.Search(context.Background(), "new-api", Options{MaxResults: 50})
	require.NoError(t, err)
	require.Len(t, response.Results, 1)
	require.Equal(t, "摘 A", response.Results[0].Snippet)
}

func TestYouAdapter(t *testing.T) {
	t.Setenv("YOUCOM_API_KEY", "you-test")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodGet, r.Method)
		require.Equal(t, "/v1/search", r.URL.Path)
		require.Equal(t, "you-test", r.Header.Get("X-API-Key"))
		query := r.URL.Query()
		require.Equal(t, "new-api", query.Get("query"))
		require.Equal(t, "20", query.Get("count"), "count 上限 20")
		_, _ = w.Write([]byte(`{"results":{"web":[
			{"url":"https://example.com/a","title":"A","snippets":["第一段","第二段"]},
			{"url":"https://example.com/b","title":"B","description":"描述 B"}
		]}}`))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &youSearchBaseURL, server.URL+"/v1/search")

	provider, err := newYouProvider(ProviderConfig{Name: "you"})
	require.NoError(t, err)
	response, err := provider.Search(context.Background(), "new-api", Options{MaxResults: 50})
	require.NoError(t, err)
	require.Len(t, response.Results, 2)
	require.Equal(t, "第一段 第二段", response.Results[0].Snippet)
	require.Equal(t, "描述 B", response.Results[1].Snippet)
}

// ---------------------------------------------------------------------------
// baidu
// ---------------------------------------------------------------------------

func TestBaiduAdapter(t *testing.T) {
	t.Setenv("BAIDU_API_KEY", "bd-test")
	after := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v2/ai_search/web_search", r.URL.Path)
		require.Equal(t, "Bearer bd-test", r.Header.Get("Authorization"))
		require.Equal(t, "openclaw", r.Header.Get("X-Appbuilder-From"))
		payload := decodeBody(t, r)
		require.Equal(t, "baidu_search_v2", payload["search_source"])
		filters := payload["search_filter"].(map[string]any)["range"].(map[string]any)["page_time"].(map[string]any)
		require.Equal(t, "2026-12-01", filters["gte"])
		require.Regexp(t, `^\d{4}-\d{2}-\d{2}$`, filters["lt"])
		_, _ = w.Write([]byte(`{"code":0,"references":[
			{"url":"https://example.com/a","title":"A","content":"摘 A","date":"2026-12-01"}
		]}`))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &baiduSearchBaseURL, server.URL+"/v2/ai_search/web_search")

	provider, err := newBaiduProvider(ProviderConfig{Name: "baidu"})
	require.NoError(t, err)
	response, err := provider.Search(context.Background(), "new-api", Options{MaxResults: 5, PublishedAfter: after})
	require.NoError(t, err)
	require.Len(t, response.Results, 1)
	require.Equal(t, "2026-12-01", response.Results[0].Date)
}

func TestBaiduCodeError(t *testing.T) {
	t.Setenv("BAIDU_API_KEY", "bd-test")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":10001,"message":"invalid request"}`))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &baiduSearchBaseURL, server.URL)

	provider, err := newBaiduProvider(ProviderConfig{Name: "baidu"})
	require.NoError(t, err)
	_, err = provider.Search(context.Background(), "q", Options{MaxResults: 5})
	var failure *ProviderError
	require.ErrorAs(t, err, &failure)
	require.Equal(t, ClassInvalidResponse, failure.Class)
	require.NotContains(t, failure.Message, "invalid request")
}

// ---------------------------------------------------------------------------
// kimi（base_url 覆盖国际站）
// ---------------------------------------------------------------------------

func TestKimiAdapterBaseURLAndParsing(t *testing.T) {
	t.Setenv("MOONSHOT_API_KEY", "moon-test")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/tools/search", r.URL.Path)
		require.Equal(t, "Bearer moon-test", r.Header.Get("Authorization"))
		payload := decodeBody(t, r)
		require.Equal(t, "new-api", payload["text_query"])
		require.EqualValues(t, 20, payload["limit"], "limit 上限 20")
		require.EqualValues(t, 30, payload["timeout_seconds"])
		_, _ = w.Write([]byte(`{"search_results":[
			{"url":"https://example.com/a","title":"A","chunks":[{"text":"片段一"},{"text":"片段二"}],"publish_date":"2026-12-01"},
			{"url":"https://example.com/b","title":"B","snippet":"后备摘要"}
		]}`))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &kimiDefaultBaseURL, server.URL+"/v1")

	provider, err := newKimiProvider(ProviderConfig{Name: "kimi"})
	require.NoError(t, err)
	response, err := provider.Search(context.Background(), "new-api", Options{MaxResults: 50})
	require.NoError(t, err)
	require.Len(t, response.Results, 2)
	require.Equal(t, "片段一 片段二", response.Results[0].Snippet)
	require.Equal(t, "2026-12-01", response.Results[0].Date)
	require.Equal(t, "后备摘要", response.Results[1].Snippet)

	// 国际站 base_url：端到端走 Search，覆盖后的基址必须生效。
	intlServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/tools/search", r.URL.Path)
		payload := decodeBody(t, r)
		require.Equal(t, "intl", payload["text_query"])
		_, _ = w.Write([]byte(`{"search_results":[{"url":"https://example.com/i","title":"I"}]}`))
	}))
	t.Cleanup(intlServer.Close)
	international, err := newKimiProvider(ProviderConfig{Name: "kimi", BaseURL: intlServer.URL + "/v1"})
	require.NoError(t, err)
	response, err = international.Search(context.Background(), "intl", Options{MaxResults: 3})
	require.NoError(t, err)
	require.Len(t, response.Results, 1)
	// 已以 /tools/search 结尾时不重复追加。
	require.Equal(t, "https://api.moonshot.ai/v1/tools/search",
		appendAPIPath("https://api.moonshot.ai/v1/tools/search/", kimiDefaultBaseURL, "/tools/search"))
}

// ---------------------------------------------------------------------------
// tinyfish（匿名 MCP / 带 Key REST）
// ---------------------------------------------------------------------------

func TestTinyfishAnonymousMCP(t *testing.T) {
	t.Setenv("TINYFISH_API_KEY", "")

	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		require.Equal(t, http.MethodPost, r.Method)
		require.Equal(t, "keyless", r.Header.Get("X-TinyFish-Access-Mode"))
		payload := decodeBody(t, r)
		require.Equal(t, "tools/call", payload["method"])
		params := payload["params"].(map[string]any)
		require.Equal(t, "search", params["name"])
		require.Equal(t, "tinyfish search",
			params["arguments"].(map[string]any)["query"])
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"content":[
			{"type":"text","text":"progress"},
			{"type":"text","text":"{\"results\":[{\"url\":\"https://example.com/a\",\"title\":\"A\",\"snippet\":\"摘 A\",\"date\":\"Nov 4, 2026\"},{\"url\":\"https://example.com/b\",\"title\":\"B\"}]}"}
		]}}`))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &tinyfishMCPBaseURL, server.URL)

	provider, err := newTinyfishProvider(ProviderConfig{Name: "tinyfish"})
	require.NoError(t, err)
	response, err := provider.Search(context.Background(), "tinyfish search", Options{MaxResults: 1})
	require.NoError(t, err)
	require.EqualValues(t, 1, atomic.LoadInt32(&calls))
	require.Len(t, response.Results, 1, "上游不支持条数，网关注入本地截断")
	require.Equal(t, "https://example.com/a", response.Results[0].URL)
}

func TestTinyfishStructuredContentPrecedence(t *testing.T) {
	t.Setenv("TINYFISH_API_KEY", "")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{
			"structuredContent":{"results":[{"url":"https://example.com/s","title":"S"}]},
			"content":[{"type":"text","text":"not json"}]
		}}`))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &tinyfishMCPBaseURL, server.URL)

	provider, err := newTinyfishProvider(ProviderConfig{Name: "tinyfish"})
	require.NoError(t, err)
	response, err := provider.Search(context.Background(), "q", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Len(t, response.Results, 1)
	require.Equal(t, "https://example.com/s", response.Results[0].URL)
}

func TestTinyfishKeyedRESTAndNoAnonymousFallback(t *testing.T) {
	t.Setenv("TINYFISH_API_KEY", "tf-test")

	var mcpCalls int32
	mcpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&mcpCalls, 1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(mcpServer.Close)
	swapBaseURL(t, &tinyfishMCPBaseURL, mcpServer.URL)

	failMode := int32(0)
	var restCalls int32
	restServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&restCalls, 1)
		require.Equal(t, http.MethodGet, r.Method)
		require.Equal(t, "tf-test", r.Header.Get("X-API-Key"))
		require.Equal(t, "中文 & C++", r.URL.Query().Get("query"))
		if atomic.LoadInt32(&failMode) == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(`{"results":[{"url":"https://example.com/a","title":"A","text":"正文摘要"}]}`))
	}))
	t.Cleanup(restServer.Close)
	swapBaseURL(t, &tinyfishRESTBaseURL, restServer.URL+"/")

	provider, err := newTinyfishProvider(ProviderConfig{Name: "tinyfish"})
	require.NoError(t, err)
	response, err := provider.Search(context.Background(), "中文 & C++", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Len(t, response.Results, 1)
	require.Equal(t, "正文摘要", response.Results[0].Snippet, "snippet 缺失时用 text")

	// 配置了 key 却失败：按失败分类处理，不静默降级为匿名 MCP。
	atomic.StoreInt32(&failMode, 1)
	_, err = provider.Search(context.Background(), "中文 & C++", Options{MaxResults: 5})
	var failure *ProviderError
	require.ErrorAs(t, err, &failure)
	require.Equal(t, ClassTransient, failure.Class)
	require.EqualValues(t, 0, atomic.LoadInt32(&mcpCalls), "带 key 失败不得改发匿名请求")
	require.EqualValues(t, 2, atomic.LoadInt32(&restCalls))
}

// ---------------------------------------------------------------------------
// aliyun（MCP search_pro）
// ---------------------------------------------------------------------------

func TestAliyunAdapter(t *testing.T) {
	t.Setenv("DASHSCOPE_API_KEY", "ali-test")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/api/v1/mcps/EnhancedSearch/mcp", r.URL.Path)
		require.Equal(t, "Bearer ali-test", r.Header.Get("Authorization"))
		payload := decodeBody(t, r)
		params := payload["params"].(map[string]any)
		require.Equal(t, "search_pro", params["name"])
		query := params["arguments"].(map[string]any)["query"].(string)
		require.Equal(t, "a ", query, "最短 2 字符不足时补空格")
		// SSE 帧响应。
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"{\\\"pages\\\":[{\\\"url\\\":\\\"https://example.com/a\\\",\\\"title\\\":\\\"A\\\",\\\"snippet\\\":\\\"摘 A\\\",\\\"published_at\\\":\\\"2026-12-01\\\"}]}\"}]}}\n\n"))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &aliyunMCPBaseURL, server.URL+"/api/v1/mcps/EnhancedSearch/mcp")

	provider, err := newAliyunProvider(ProviderConfig{Name: "aliyun"})
	require.NoError(t, err)
	response, err := provider.Search(context.Background(), " a ", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Len(t, response.Results, 1)
	require.Equal(t, "摘 A", response.Results[0].Snippet)
	require.Equal(t, "2026-12-01", response.Results[0].Date)

	// 500 字符截断。
	require.Len(t, []rune(aliyunNormalizeQuery(strings.Repeat("长", 600))), 500)
	require.Equal(t, "ab", aliyunNormalizeQuery("ab"))
}

// ---------------------------------------------------------------------------
// zhihu_global / zhihu_site
// ---------------------------------------------------------------------------

func TestZhihuAdapters(t *testing.T) {
	t.Setenv("ZHIHU_API_KEY", "zh-test")
	after := time.Unix(1700000000, 0)

	var lastBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "Bearer zh-test", r.Header.Get("Authorization"))
		lastBody = decodeBody(t, r)
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"{\"code\":0,\"data\":{\"items\":[{\"url\":\"https://zhuanlan.zhihu.com/p/1\",\"title\":\"标题\",\"summary\":\"摘要\",\"edit_time\":1700000000,\"author_name\":\"作者\"}]}}"}]}}`))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &zhihuMCPBaseURL, server.URL)

	global, err := newZhihuProvider(zhihuGlobalProviderID)(ProviderConfig{Name: zhihuGlobalProviderID})
	require.NoError(t, err)
	response, err := global.Search(context.Background(), strings.Repeat("问", 200), Options{MaxResults: 5, PublishedAfter: after})
	require.NoError(t, err)
	require.Len(t, response.Results, 1)
	require.Equal(t, "作者", response.Results[0].SiteName)
	require.Equal(t, "2023-11-14T22:13:20Z", response.Results[0].Date)
	params := lastBody["params"].(map[string]any)
	require.Equal(t, "global_search", params["name"])
	args := params["arguments"].(map[string]any)
	require.Equal(t, "publish_time>=1700000000", args["filter"])
	require.Equal(t, "all", args["search_db"])
	require.Len(t, []rune(args["query"].(string)), 100, "query 截断到 100")

	site, err := newZhihuProvider(zhihuSiteProviderID)(ProviderConfig{Name: zhihuSiteProviderID})
	require.NoError(t, err)
	_, err = site.Search(context.Background(), "q", Options{MaxResults: 5, PublishedAfter: after})
	require.NoError(t, err)
	params = lastBody["params"].(map[string]any)
	require.Equal(t, "zhihu_search", params["name"])
	require.NotContains(t, params["arguments"].(map[string]any), "filter", "zhihu_site 不支持时间过滤")
}

func TestZhihuCodeError(t *testing.T) {
	t.Setenv("ZHIHU_API_KEY", "zh-test")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"{\"code\":401,\"message\":\"bad key\"}"}]}}`))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &zhihuMCPBaseURL, server.URL)

	provider, err := newZhihuProvider(zhihuGlobalProviderID)(ProviderConfig{Name: zhihuGlobalProviderID})
	require.NoError(t, err)
	_, err = provider.Search(context.Background(), "q", Options{MaxResults: 5})
	var failure *ProviderError
	require.ErrorAs(t, err, &failure)
	require.Equal(t, ClassInvalidResponse, failure.Class)
}

// ---------------------------------------------------------------------------
// zhipu / bocha / metaso
// ---------------------------------------------------------------------------

func TestZhipuAdapter(t *testing.T) {
	t.Setenv("ZHIPU_API_KEY", "zp-test")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/api/paas/v4/web_search", r.URL.Path)
		require.Equal(t, "Bearer zp-test", r.Header.Get("Authorization"))
		payload := decodeBody(t, r)
		require.Equal(t, "search_pro", payload["search_engine"], "默认引擎 search_pro")
		require.Equal(t, "oneWeek", payload["search_recency_filter"])
		require.EqualValues(t, 50, payload["count"], "count 上限 50")
		require.Equal(t, "medium", payload["content_size"])
		_, _ = w.Write([]byte(`{"search_result":[
			{"link":"https://example.com/a","title":"A","content":"摘 A","media":"媒体 A","publish_date":"2026-12-01"},
			{"link":"https://example.com/b","title":"B","content":"摘 B","publish_date":"昨天"}
		]}`))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &zhipuSearchBaseURL, server.URL+"/api/paas/v4/web_search")

	provider, err := newZhipuProvider(ProviderConfig{Name: "zhipu"})
	require.NoError(t, err)
	response, err := provider.Search(context.Background(), "new-api", Options{MaxResults: 100, Recency: "week"})
	require.NoError(t, err)
	require.Len(t, response.Results, 2)
	require.Equal(t, "媒体 A", response.Results[0].SiteName)
	require.Equal(t, "2026-12-01", response.Results[0].Date)
	require.Empty(t, response.Results[1].Date, "非 ISO 日期形态丢弃")
}

func TestBochaAdapter(t *testing.T) {
	t.Setenv("BOCHA_API_KEY", "bc-test")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/web-search", r.URL.Path)
		require.Equal(t, "Bearer bc-test", r.Header.Get("Authorization"))
		payload := decodeBody(t, r)
		require.Equal(t, "oneDay", payload["freshness"])
		require.Equal(t, true, payload["summary"])
		_, _ = w.Write([]byte(`{"code":0,"data":{"webPages":{"value":[
			{"url":"https://example.com/a","name":"A","summary":"摘 A","siteName":"站点 A"},
			{"url":"https://example.com/b","name":"B","snippet":"摘 B"}
		]}}}`))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &bochaSearchBaseURL, server.URL+"/v1/web-search")

	provider, err := newBochaProvider(ProviderConfig{Name: "bocha"})
	require.NoError(t, err)
	response, err := provider.Search(context.Background(), "new-api", Options{MaxResults: 5, Recency: "day"})
	require.NoError(t, err)
	require.Len(t, response.Results, 2)
	require.Equal(t, "站点 A", response.Results[0].SiteName)
	require.Equal(t, "摘 B", response.Results[1].Snippet, "summary 缺失时用 snippet")
}

func TestMetasoAdapter(t *testing.T) {
	t.Setenv("METASO_API_KEY", "mk-test")

	var lastBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/api/v1/search", r.URL.Path)
		require.Equal(t, "Bearer mk-test", r.Header.Get("Authorization"))
		lastBody = decodeBody(t, r)
		if r.URL.Query().Get("mode") == "items" {
			_, _ = w.Write([]byte(`{"code":0,"items":[{"link":"https://example.com/b","title":"B","snippet":"摘 B"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":0,"data":{"items":[{"url":"https://example.com/a","title":"A","content":"摘 A"}]}}`))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &metasoSearchBaseURL, server.URL+"/api/v1/search")

	provider, err := newMetasoProvider(ProviderConfig{Name: "metaso"})
	require.NoError(t, err)
	response, err := provider.Search(context.Background(), "new-api", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Len(t, response.Results, 1)
	require.Equal(t, "https://example.com/a", response.Results[0].URL)
	require.Equal(t, "webpage", lastBody["scope"], "默认 scope webpage")
	require.Equal(t, "5", lastBody["size"], "size 为字符串数字")

	// 顶层 items 形态。
	swapBaseURL(t, &metasoSearchBaseURL, server.URL+"/api/v1/search?mode=items")
	response, err = provider.Search(context.Background(), "q", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Len(t, response.Results, 1)
	require.Equal(t, "https://example.com/b", response.Results[0].URL)
}

// ---------------------------------------------------------------------------
// zhipu / bocha / metaso 的 HTTP 200 业务错误同样按 §3.9.3 文案信号归类
// ---------------------------------------------------------------------------

func TestPaidBackendBodyErrorClassification(t *testing.T) {
	var body string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)

	t.Setenv("ZHIPU_API_KEY", "zp-test")
	t.Setenv("BOCHA_API_KEY", "bc-test")
	t.Setenv("METASO_API_KEY", "mk-test")

	swapBaseURL(t, &zhipuSearchBaseURL, server.URL)
	zhipu, err := newZhipuProvider(ProviderConfig{Name: "zhipu"})
	require.NoError(t, err)
	body = `{"error":{"code":"1113","message":"余额不足，请充值"}}`
	_, err = zhipu.Search(context.Background(), "q", Options{MaxResults: 5})
	var failure *ProviderError
	require.ErrorAs(t, err, &failure)
	require.Equal(t, ClassQuota, failure.Class)

	swapBaseURL(t, &bochaSearchBaseURL, server.URL)
	bocha, err := newBochaProvider(ProviderConfig{Name: "bocha"})
	require.NoError(t, err)
	body = `{"code":401,"message":"Invalid API key provided"}`
	_, err = bocha.Search(context.Background(), "q", Options{MaxResults: 5})
	require.ErrorAs(t, err, &failure)
	require.Equal(t, ClassAuth, failure.Class)

	swapBaseURL(t, &metasoSearchBaseURL, server.URL)
	metaso, err := newMetasoProvider(ProviderConfig{Name: "metaso"})
	require.NoError(t, err)
	body = `{"code":429,"msg":"too many requests, slow down"}`
	_, err = metaso.Search(context.Background(), "q", Options{MaxResults: 5})
	require.ErrorAs(t, err, &failure)
	require.Equal(t, ClassTransient, failure.Class)
	require.True(t, failure.RateLimited)

	// 无信号文案保持 unknown。
	body = `{"code":400,"message":"bad request shape"}`
	_, err = bocha.Search(context.Background(), "q", Options{MaxResults: 5})
	require.ErrorAs(t, err, &failure)
	require.Equal(t, ClassUnknown, failure.Class)
}

// ---------------------------------------------------------------------------
// doubao
// ---------------------------------------------------------------------------

func TestDoubaoAdapterTimeRangeAndParsing(t *testing.T) {
	t.Setenv("DOUBAO_SEARCH_API_KEY", "db-test")
	after := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	var lastBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/search_api/web_search", r.URL.Path)
		require.Equal(t, "Bearer db-test", r.Header.Get("Authorization"))
		require.Equal(t, "dsh-union-search", r.Header.Get("X-Traffic-Tag"))
		lastBody = decodeBody(t, r)
		long := strings.Repeat("长", 2500)
		_, _ = w.Write([]byte(`{"Result":{"WebResults":[
			{"Url":"https://example.com/a","Title":"<b>A</b>","Summary":"` + long + `","PublishTime":"2026-12-01"}
		]}}`))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &doubaoSearchBaseURL, server.URL+"/search_api/web_search")

	provider, err := newDoubaoProvider(ProviderConfig{Name: "doubao"})
	require.NoError(t, err)

	// 绝对日期 → "YYYY-MM-DD..YYYY-MM-DD"。
	response, err := provider.Search(context.Background(), strings.Repeat("问", 150),
		Options{MaxResults: 5, TimeRange: "2026-12-01", PublishedAfter: after})
	require.NoError(t, err)
	require.Len(t, response.Results, 1)
	require.Equal(t, "A", response.Results[0].Title, "Title 剥 HTML 标签")
	require.Len(t, []rune(response.Results[0].Snippet), doubaoSnipetLimit, "doubao 摘要上限 2000")
	require.Len(t, []rune(lastBody["Query"].(string)), 100, "Query 截断 100")
	timerange := lastBody["TimeRange"].(string)
	require.True(t, strings.HasPrefix(timerange, "2026-12-01.."), "绝对日期映射为区间")

	// 相对值 → OneWeek。
	_, err = provider.Search(context.Background(), "q", Options{MaxResults: 5, TimeRange: "5d"})
	require.NoError(t, err)
	require.Equal(t, "OneWeek", lastBody["TimeRange"])
}

func TestDoubaoErrorEnvelopeClassification(t *testing.T) {
	t.Setenv("DOUBAO_SEARCH_API_KEY", "db-test")

	mode := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "quota":
			_, _ = w.Write([]byte(`{"ResponseMetadata":{"Error":{"CodeN":10406,"Message":"free quota exhausted"}}}`))
		case "auth":
			_, _ = w.Write([]byte(`{"ResponseMetadata":{"Error":{"Code":"700901","Message":"invalid api key"}}}`))
		case "rate":
			_, _ = w.Write([]byte(`{"ResponseMetadata":{"Error":{"CodeN":700429,"Message":"free-tier rate limit hit"}}}`))
		}
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &doubaoSearchBaseURL, server.URL)

	provider, err := newDoubaoProvider(ProviderConfig{Name: "doubao"})
	require.NoError(t, err)

	mode = "quota"
	_, err = provider.Search(context.Background(), "q", Options{MaxResults: 5})
	var failure *ProviderError
	require.ErrorAs(t, err, &failure)
	require.Equal(t, ClassQuota, failure.Class)

	mode = "auth"
	_, err = provider.Search(context.Background(), "q", Options{MaxResults: 5})
	require.ErrorAs(t, err, &failure)
	require.Equal(t, ClassAuth, failure.Class)

	mode = "rate"
	_, err = provider.Search(context.Background(), "q", Options{MaxResults: 5})
	require.ErrorAs(t, err, &failure)
	require.Equal(t, ClassTransient, failure.Class)
	require.True(t, failure.RateLimited)
}

// ---------------------------------------------------------------------------
// 缺 key 行为（14 个付费后端，tinyfish 有匿名档不在此列）
// ---------------------------------------------------------------------------

func TestPaidAdaptersRequireCredential(t *testing.T) {
	for _, names := range canonicalCredentialEnvs {
		for _, name := range names {
			t.Setenv(name, "")
		}
	}
	ids := []string{
		"perplexity", "deepseek_official", "serpbase", "serply", "you", "baidu",
		"kimi", "aliyun", "zhihu_global", "zhihu_site", "zhipu", "bocha", "metaso", "doubao",
	}
	for _, id := range ids {
		provider, err := BuildProvider(ProviderConfig{Name: id})
		require.NoError(t, err, id)
		_, err = provider.Search(context.Background(), "q", Options{MaxResults: 5})
		var failure *ProviderError
		require.ErrorAs(t, err, &failure, id)
		require.Equal(t, ClassAuth, failure.Class, id)
	}
}

// ---------------------------------------------------------------------------
// 自定义 credential_env 生效（既有适配器与新适配器同一口径）
// ---------------------------------------------------------------------------

func TestCustomCredentialEnvIsHonored(t *testing.T) {
	cases := []struct {
		id     string
		base   *string
		header string
		value  string
		body   string
	}{
		{"anysearch", &anysearchBaseURL, "Authorization", "Bearer custom-key", `{"code":0,"data":{"results":[{"url":"https://example.com/a"}]}}`},
		{"exa", &exaRESTBaseURL, "Authorization", "Bearer custom-key", `{"results":[{"url":"https://example.com/a","title":"A","highlights":["摘"]}]}`},
		{"tavily", &tavilyBaseURL, "Authorization", "Bearer custom-key", `{"results":[{"url":"https://example.com/a"}]}`},
		{"keenable", &keenableRESTBaseURL, "X-API-Key", "custom-key", `{"results":[{"url":"https://example.com/a"}]}`},
		{"firecrawl", &firecrawlBaseURL, "Authorization", "Bearer custom-key", `{"success":true,"data":{"web":[{"url":"https://example.com/a"}]}}`},
		{"parallel", &parallelRESTBaseURL, "X-API-Key", "custom-key", `{"results":[{"url":"https://example.com/a"}]}`},
		{"kimi", &kimiDefaultBaseURL, "Authorization", "Bearer custom-key", `{"search_results":[{"url":"https://example.com/a"}]}`},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			for _, name := range canonicalCredentialEnvs[tc.id] {
				t.Setenv(name, "")
			}
			t.Setenv("CUSTOM_SEARCH_ENV", "custom-key")
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				require.Equal(t, tc.value, r.Header.Get(tc.header))
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(server.Close)
			swapBaseURL(t, tc.base, server.URL)
			provider, err := BuildProvider(ProviderConfig{Name: tc.id, CredentialEnv: "CUSTOM_SEARCH_ENV"})
			require.NoError(t, err)
			response, err := provider.Search(context.Background(), "q", Options{MaxResults: 5})
			require.NoError(t, err)
			require.Len(t, response.Results, 1)
		})
	}
}
