// 模型内置 4 后端（openai/gemini/claude/grok）契约测试（方案 §5 验收 33）：
// 显式专用、只解析 citations/sources（不填 Answer）、model/base_url 可配、
// 缺 key 按 auth 失败、超时表内 45s 且可被更小值钳制。
package search

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestOpenaiBuiltinAdapter(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "oa-test")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/responses", r.URL.Path)
		require.Equal(t, "Bearer oa-test", r.Header.Get("Authorization"))
		payload := decodeBody(t, r)
		require.Equal(t, "gpt-6-luna", payload["model"], "默认模型可被 providers.<id>.model 覆盖")
		require.Equal(t, "new-api", payload["input"])
		tools := payload["tools"].([]any)
		require.Equal(t, "web_search", tools[0].(map[string]any)["type"])
		_, _ = w.Write([]byte(`{"output":[{"type":"message","content":[{"type":"output_text","text":"<p>回答正文</p>","annotations":[
			{"type":"url_citation","url":"https://example.com/a?utm_source=openai&id=1","title":"A"},
			{"type":"url_citation","url":"https://example.com/b","title":"B"},
			{"type":"not_url","url":"https://example.com/skip"}
		]}]}]}`))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &openaiDefaultBaseURL, server.URL+"/v1")

	provider, err := newOpenaiProvider(ProviderConfig{Name: "openai"})
	require.NoError(t, err)
	response, err := provider.Search(context.Background(), "new-api", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Len(t, response.Results, 2)
	require.Empty(t, response.Answer, "模型文本回答不填 Answer")
	require.Equal(t, "https://example.com/a?id=1", response.Results[0].URL, "剥离 utm_source=openai")
	require.Equal(t, "回答正文", response.Results[0].Snippet, "摘要剥离 HTML 标签")
	require.Equal(t, "https://example.com/b", response.Results[1].URL)
}

func TestGeminiBuiltinAdapter(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "gm-test")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1beta/interactions", r.URL.Path)
		require.Equal(t, "gm-test", r.Header.Get("x-goog-api-key"))
		payload := decodeBody(t, r)
		require.Equal(t, "gemini-3.8-flash", payload["model"])
		require.Equal(t, "google_search", payload["tools"].([]any)[0].(map[string]any)["type"])
		_, _ = w.Write([]byte(`{"output_text":"整段回答（应被丢弃）","steps":[
			{"type":"model_output","content":[
				{"type":"text","text":"片段回答","annotations":[
					{"type":"url_citation","url":"https://example.com/a","title":"A"}
				]}
			]}
		]}`))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &geminiDefaultBaseURL, server.URL+"/v1beta")

	provider, err := newGeminiProvider(ProviderConfig{Name: "gemini"})
	require.NoError(t, err)
	response, err := provider.Search(context.Background(), "new-api", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Len(t, response.Results, 1)
	require.Equal(t, "https://example.com/a", response.Results[0].URL)
	require.Empty(t, response.Answer, "gemini 模型回答同样丢弃（只取 sources）")
}

func TestClaudeBuiltinAdapter(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "an-test")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/messages", r.URL.Path)
		require.Equal(t, "an-test", r.Header.Get("x-api-key"))
		require.Equal(t, "2023-06-01", r.Header.Get("anthropic-version"))
		payload := decodeBody(t, r)
		require.Equal(t, "claude-sonnet-5-5", payload["model"])
		require.EqualValues(t, 1024, payload["max_tokens"])
		tools := payload["tools"].([]any)
		require.Equal(t, "web_search_20250305", tools[0].(map[string]any)["type"])
		require.EqualValues(t, 5, tools[0].(map[string]any)["max_uses"])
		_, _ = w.Write([]byte(`{"content":[
			{"type":"web_search_tool_result","content":[
				{"type":"web_search_result","url":"https://example.com/a","title":"A","page_age":"2 days ago"}
			]},
			{"type":"text","text":"回答","citations":[
				{"type":"web_search_result_location","url":"https://example.com/b","title":"B"},
				{"type":"other_location","url":"https://example.com/skip"}
			]}
		]}`))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &claudeDefaultBaseURL, server.URL+"/v1")

	provider, err := newClaudeProvider(ProviderConfig{Name: "claude"})
	require.NoError(t, err)
	response, err := provider.Search(context.Background(), "new-api", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Len(t, response.Results, 2)
	require.Equal(t, "https://example.com/a", response.Results[0].URL)
	require.Equal(t, "https://example.com/b", response.Results[1].URL)
	require.Empty(t, response.Answer)
}

func TestGrokBuiltinAdapter(t *testing.T) {
	t.Setenv("XAI_API_KEY", "xi-test")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/responses", r.URL.Path)
		require.Equal(t, "Bearer xi-test", r.Header.Get("Authorization"))
		payload := decodeBody(t, r)
		require.Equal(t, "grok-4.2", payload["model"])
		require.Equal(t, "x_search", payload["tools"].([]any)[0].(map[string]any)["type"])
		_, _ = w.Write([]byte(`{"output":[{"content":[
			{"type":"output_text","text":"回答","annotations":[
				{"url":"https://example.com/a","title":"A"},
				{"href":"https://example.com/b","title":"B"}
			]}
		]}]}`))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &grokDefaultBaseURL, server.URL+"/v1")

	provider, err := newGrokProvider(ProviderConfig{Name: "grok"})
	require.NoError(t, err)
	response, err := provider.Search(context.Background(), "new-api", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Len(t, response.Results, 2)
	require.Equal(t, "https://example.com/a", response.Results[0].URL)
	require.Equal(t, "https://example.com/b", response.Results[1].URL, "href 形态同样解析")
}

func TestModelBuiltinBaseURLAndModelOverride(t *testing.T) {
	// 已以 /responses 结尾时不重复追加。
	require.Equal(t, "https://gateway.example/v1/responses",
		appendAPIPath("https://gateway.example/v1", openaiDefaultBaseURL, "/responses"))
	require.Equal(t, "https://gateway.example/v1/responses",
		appendAPIPath("https://gateway.example/v1/responses/", openaiDefaultBaseURL, "/responses"))

	// providers.<id>.base_url/model 端到端生效：Search 必须打到覆盖基址并发送覆盖模型。
	t.Setenv("OPENAI_API_KEY", "oa-override")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/custom/v1/responses", r.URL.Path)
		payload := decodeBody(t, r)
		require.Equal(t, "gpt-custom-override", payload["model"])
		_, _ = w.Write([]byte(`{"output":[{"type":"message","content":[{"type":"output_text","text":"x","annotations":[{"type":"url_citation","url":"https://example.com/o","title":"O"}]}]}]}`))
	}))
	t.Cleanup(server.Close)

	provider, err := newOpenaiProvider(ProviderConfig{Name: "openai", BaseURL: server.URL + "/custom/v1", Model: "gpt-custom-override"})
	require.NoError(t, err)
	response, err := provider.Search(context.Background(), "q", Options{MaxResults: 3})
	require.NoError(t, err)
	require.Len(t, response.Results, 1)
	require.Equal(t, "https://example.com/o", response.Results[0].URL)
}

// HTTP 200 正文里的业务错误按 §3.9.3 信号词归类，不再一律 unknown：quota/auth
// 会进入会话级冷却，限流文案不重试。文案仍不含上游正文原文（§3.6）。
func TestModelBuiltinBodyErrorClassification(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "oa-test")

	cases := []struct {
		name  string
		body  string
		query string
		want  FailureClass
	}{
		{"quota", `{"error":{"message":"insufficient_quota for this project"}}`, "q", ClassQuota},
		{"quota-machine-code", `{"error":{"message":"NO_MORE_CREDITS"}}`, "q", ClassQuota},
		{"quota-status-code", `{"error":{"status":"RESOURCE_EXHAUSTED"}}`, "q", ClassQuota},
		{"auth", `{"error":{"message":"Invalid API key provided"}}`, "q", ClassAuth},
		{"auth-machine-code", `{"error":{"type":"invalid_api_key"}}`, "q", ClassAuth},
		{"bot-wall", `{"error":{"message":"unusual traffic detected, complete captcha"}}`, "q", ClassBotWall},
		{"rate-limit", `{"error":{"message":"slow down, request queue is full"}}`, "q", ClassTransient},
		{"unknown", `{"error":{"message":"bad request shape"}}`, "q", ClassUnknown},
		// 错误文案回显用户查询时，查询里的信号词不能把响应误判成 quota。
		{"query-echo", `{"error":{"message":"invalid query: balance sheet integrity"}}`, "balance sheet", ClassUnknown},
	}
	for _, tc := range cases {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(tc.body))
		}))
		t.Cleanup(server.Close)
		swapBaseURL(t, &openaiDefaultBaseURL, server.URL+"/v1")

		provider, err := newOpenaiProvider(ProviderConfig{Name: "openai"})
		require.NoError(t, err)
		_, err = provider.Search(context.Background(), tc.query, Options{MaxResults: 5})
		var failure *ProviderError
		require.ErrorAs(t, err, &failure, tc.name)
		require.Equal(t, tc.want, failure.Class, tc.name)
		require.NotContains(t, failure.Message, tc.body, "上游正文不得进入错误文案")
		if tc.name == "rate-limit" {
			require.True(t, failure.RateLimited, "限流文案要置 RateLimited 以避免同后端立即重试")
		}
	}
}

// 回归：剥离曾按 lowerText 的字节偏移切原文，隐含假设大小写映射 1:1。
// U+023A Ⱥ 的小写是 U+2C65 ⱥ（2 字节变 3 字节），偏移错位后切片越界；multi
// 模式（fallback.go 的 goroutine，无 recover）会把进程打崩。
func TestStripQueryEchoHandlesExpandingLowercase(t *testing.T) {
	require.NotPanics(t, func() {
		require.Equal(t, "ȺȺȺ ", stripQueryEcho("ȺȺȺbalance", "balance"))
	})
}

func TestModelBuiltinMissingKeyReturnsAuthFailure(t *testing.T) {
	for _, names := range canonicalCredentialEnvs {
		for _, name := range names {
			t.Setenv(name, "")
		}
	}
	for _, id := range []string{"openai", "gemini", "claude", "grok"} {
		provider, err := BuildProvider(ProviderConfig{Name: id})
		require.NoError(t, err, id)
		_, err = provider.Search(context.Background(), "q", Options{MaxResults: 5})
		var failure *ProviderError
		require.ErrorAs(t, err, &failure, id)
		require.Equal(t, ClassAuth, failure.Class, id)
	}
}

func TestModelBuiltinTimeoutClamp(t *testing.T) {
	openai, err := newOpenaiProvider(ProviderConfig{Name: "openai"})
	require.NoError(t, err)
	require.Equal(t, 45*time.Second, openai.(*openaiProvider).timeout, "表内默认 45s")

	clamped, err := newOpenaiProvider(ProviderConfig{Name: "openai", Timeout: 10 * time.Second})
	require.NoError(t, err)
	require.Equal(t, 10*time.Second, clamped.(*openaiProvider).timeout, "更小的 timeout_ms 生效")

	upper, err := newOpenaiProvider(ProviderConfig{Name: "openai", Timeout: 120 * time.Second})
	require.NoError(t, err)
	require.Equal(t, 45*time.Second, upper.(*openaiProvider).timeout, "超过表内值按表内值钳制")

	grok, err := newGrokProvider(ProviderConfig{Name: "grok"})
	require.NoError(t, err)
	require.Equal(t, 45*time.Second, grok.(*grokProvider).timeout)
}
