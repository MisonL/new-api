// 通道 A 三组显式端点（Kimi/Codex/CCR）的 handler 测试：开关门控、成功形状、
// 多查询上限与部分成功、未知命令 501、CCR error_type 形状。计费走免费价格
// （setupSearchHandlerTest 统一处理）；多查询计费数字由 service 层覆盖。
package controller

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// allowAllFetchPorts 放宽 FetchSetting 端口白名单（httptest 随机高位端口），
// 测试结束还原。
func allowAllFetchPorts(t *testing.T) {
	t.Helper()
	fetchSetting := system_setting.GetFetchSetting()
	previous := *fetchSetting
	t.Cleanup(func() { *fetchSetting = previous })
	fetchSetting.AllowedPorts = []string{}
}

func searxngSearchSetting(server *httptest.Server) map[string]string {
	return map[string]string{
		"enabled":                 "true",
		"enable_coding_endpoints": "true",
		"enable_worker_endpoints": "true",
		"enable_codex_standalone": "true",
		"provider":                "searxng",
		"provider_order":          "[]",
		"disabled_providers":      "[]",
		"providers":               fmt.Sprintf(`{"searxng":{"endpoint":%q,"searxng_mode":"local"}}`, server.URL),
	}
}

func newSearxngHandlerServer(t *testing.T, resultsJSON string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(resultsJSON))
	}))
	t.Cleanup(server.Close)
	return server
}

const oneSearxngResult = `{"results":[{"title":"命中","url":"https://example.com/hit","content":"摘要"}],"answers":[]}`

func newPostContext(t *testing.T, path, body string) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
	c.Request.Header.Set("Content-Type", "application/json")
	common.SetContextKey(c, constant.ContextKeyUserId, 1)
	common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
	common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
	common.SetContextKey(c, constant.ContextKeyUserQuota, 1000000)
	common.SetContextKey(c, constant.ContextKeyTokenId, 1)
	common.SetContextKey(c, constant.ContextKeyTokenKey, "sk-test")
	common.SetContextKey(c, constant.ContextKeyRequestStartTime, time.Now())
	return c, recorder
}

func TestCodingSearchHandler(t *testing.T) {
	server := newSearxngHandlerServer(t, oneSearxngResult)
	c, recorder := setupSearchHandlerTest(t)
	applySearchHandlerSetting(t, searxngSearchSetting(server))

	// 两种请求体：{text_query} 与 {text_query, search_mode:"links"} 都是 200。
	postSearchJSON(c, `{"text_query":"hello"}`)
	CodingSearchHandler(c)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Contains(t, recorder.Body.String(), `"search_results"`)
	require.Contains(t, recorder.Body.String(), "https://example.com/hit")

	cMode, recorderMode := newPostContext(t, "/coding/v1/search", `{"text_query":"hello","search_mode":"links"}`)
	CodingSearchHandler(cMode)
	require.Equal(t, http.StatusOK, recorderMode.Code, recorderMode.Body.String())

	// 未知 search_mode：忽略而不是 400。
	c2, recorder2 := newPostContext(t, "/coding/v1/search", `{"text_query":"hello","search_mode":"future-mode"}`)
	CodingSearchHandler(c2)
	require.Equal(t, http.StatusOK, recorder2.Code, "未知 search_mode 不得挡在门外")

	// 缺 text_query：400。
	c3, recorder3 := newPostContext(t, "/coding/v1/search", `{"text_query":" "}`)
	CodingSearchHandler(c3)
	require.Equal(t, http.StatusBadRequest, recorder3.Code)
}

func TestCodingSearchHandlerGate(t *testing.T) {
	server := newSearxngHandlerServer(t, oneSearxngResult)
	c, recorder := setupSearchHandlerTest(t)
	applySearchHandlerSetting(t, searxngSearchSetting(server))
	applySearchHandlerSetting(t, map[string]string{"enable_coding_endpoints": "false"})

	postSearchJSON(c, `{"text_query":"hello"}`)
	CodingSearchHandler(c)
	require.Equal(t, http.StatusNotFound, recorder.Code)
}

func TestCodingFetchHandler(t *testing.T) {
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<html><body><h1>标题</h1><p>正文段落</p></body></html>"))
	}))
	t.Cleanup(page.Close)

	server := newSearxngHandlerServer(t, oneSearxngResult)
	setupSearchHandlerTest(t)
	applySearchHandlerSetting(t, searxngSearchSetting(server))
	applySearchHandlerSetting(t, map[string]string{
		"fetch_allow_private": "true",
	})
	allowAllFetchPorts(t)

	c, recorder := newPostContext(t, "/coding/v1/fetch", fmt.Sprintf(`{"url":%q}`, page.URL))
	CodingFetchHandler(c)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Contains(t, recorder.Header().Get("Content-Type"), "text/markdown")
	require.Contains(t, recorder.Body.String(), "# 标题")
	require.Contains(t, recorder.Body.String(), "正文段落")

	// 非 HTML 内容（JSON）按文本透传：200 + text/markdown，正文即原 JSON。
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"items":[{"title":"feed"}]}`))
	}))
	t.Cleanup(feed.Close)
	cJSON, recorderJSON := newPostContext(t, "/coding/v1/fetch", fmt.Sprintf(`{"url":%q}`, feed.URL))
	CodingFetchHandler(cJSON)
	require.Equal(t, http.StatusOK, recorderJSON.Code, recorderJSON.Body.String())
	require.Contains(t, recorderJSON.Header().Get("Content-Type"), "text/markdown")
	require.Contains(t, recorderJSON.Body.String(), `"items"`)
}

func TestCodexSearchHandler(t *testing.T) {
	server := newSearxngHandlerServer(t, oneSearxngResult)
	setupSearchHandlerTest(t)
	applySearchHandlerSetting(t, searxngSearchSetting(server))

	// 单条成功：output + results。
	c, recorder := newPostContext(t, "/v1/alpha/search",
		`{"id":"x","commands":{"search_query":[{"q":"hello"}]}}`)
	CodexSearchHandler(c)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Contains(t, recorder.Body.String(), `"output"`)
	require.Contains(t, recorder.Body.String(), "https://example.com/hit")

	// 4 条（上限内）全部成功。
	cFour, recorderFour := newPostContext(t, "/v1/alpha/search",
		`{"commands":{"search_query":[{"q":"a"},{"q":"b"},{"q":"c"},{"q":"d"}]}}`)
	CodexSearchHandler(cFour)
	require.Equal(t, http.StatusOK, recorderFour.Code, recorderFour.Body.String())

	// 超过 4 条：400。
	c2, recorder2 := newPostContext(t, "/v1/alpha/search",
		`{"commands":{"search_query":[{"q":"a"},{"q":"b"},{"q":"c"},{"q":"d"},{"q":"e"}]}}`)
	CodexSearchHandler(c2)
	require.Equal(t, http.StatusBadRequest, recorder2.Code)
	require.Contains(t, recorder2.Body.String(), "at most 4")

	// 未知命令：501。
	c3, recorder3 := newPostContext(t, "/v1/alpha/search",
		`{"commands":{"search_query":[{"q":"a"}],"open":[{"url":"https://example.com"}]}}`)
	CodexSearchHandler(c3)
	require.Equal(t, http.StatusNotImplemented, recorder3.Code)
	require.Contains(t, recorder3.Body.String(), "open")

	// commands 是数组而非对象：400。
	c4, recorder4 := newPostContext(t, "/v1/alpha/search",
		`{"commands":[{"type":"search_query","q":"a"}]}`)
	CodexSearchHandler(c4)
	require.Equal(t, http.StatusBadRequest, recorder4.Code)
}

func TestCodexSearchHandlerPartialFailure(t *testing.T) {
	// 第 2 条起上游返回 500：部分成功停止后续，错误含失败序号。
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls >= 2 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(oneSearxngResult))
	}))
	t.Cleanup(server.Close)
	setupSearchHandlerTest(t)
	applySearchHandlerSetting(t, map[string]string{
		"enabled":                 "true",
		"enable_codex_standalone": "true",
		"provider":                "searxng",
		"provider_order":          "[]",
		"disabled_providers":      "[]",
		"providers":               fmt.Sprintf(`{"searxng":{"endpoint":%q,"searxng_mode":"local"}}`, server.URL),
	})

	c, recorder := newPostContext(t, "/v1/alpha/search",
		`{"commands":{"search_query":[{"q":"a"},{"q":"b"},{"q":"c"}]}}`)
	CodexSearchHandler(c)
	require.Equal(t, http.StatusBadGateway, recorder.Code)
	require.Contains(t, recorder.Body.String(), "search_query #2", "错误必须带失败序号")
}

func TestWorkerSearchHandler(t *testing.T) {
	server := newSearxngHandlerServer(t, oneSearxngResult)
	setupSearchHandlerTest(t)
	applySearchHandlerSetting(t, searxngSearchSetting(server))

	c, recorder := newPostContext(t, "/v1/code/sessions/s1/worker/web-search",
		`{"query":"hello","allowed_domains":["example.com"],"search_profile":"balanced"}`)
	WorkerSearchHandler(c)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Contains(t, recorder.Body.String(), `"results"`)
	require.Contains(t, recorder.Body.String(), `"error":null`)

	// 引擎失败：HTTP 200 + error 对象，error_type 匹配 ^\w{1,64}$。
	applySearchHandlerSetting(t, map[string]string{
		"providers": fmt.Sprintf(`{"searxng":{"endpoint":%q,"searxng_mode":"local"}}`, "http://127.0.0.1:1"),
	})
	c2, recorder2 := newPostContext(t, "/v1/code/sessions/s1/worker/web-search", `{"query":"hello"}`)
	WorkerSearchHandler(c2)
	require.Equal(t, http.StatusOK, recorder2.Code, "业务失败走 error 字段而不是非 200")
	body := recorder2.Body.String()
	require.Contains(t, body, `"error_type"`)
	require.Regexp(t, `"error_type":"\w+"`, body, "error_type 必须是客户端可透传的 \\w{1,64} 形状")
}

func TestWorkerFetchHandler(t *testing.T) {
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<html><body><h1>页面</h1></body></html>"))
	}))
	t.Cleanup(page.Close)

	server := newSearxngHandlerServer(t, oneSearxngResult)
	setupSearchHandlerTest(t)
	applySearchHandlerSetting(t, searxngSearchSetting(server))
	applySearchHandlerSetting(t, map[string]string{"fetch_allow_private": "true"})
	allowAllFetchPorts(t)

	c, recorder := newPostContext(t, "/v1/code/sessions/s1/worker/web-fetch",
		fmt.Sprintf(`{"url":%q}`, page.URL))
	WorkerFetchHandler(c)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Contains(t, recorder.Body.String(), `"url"`)
	require.Contains(t, recorder.Body.String(), `"text"`)
	require.Contains(t, recorder.Body.String(), "# 页面")
	require.Contains(t, recorder.Body.String(), `"content_type"`)
}

func TestWorkerHandlersGate(t *testing.T) {
	server := newSearxngHandlerServer(t, oneSearxngResult)
	setupSearchHandlerTest(t)
	applySearchHandlerSetting(t, searxngSearchSetting(server))
	applySearchHandlerSetting(t, map[string]string{"enable_worker_endpoints": "false"})

	c, recorder := newPostContext(t, "/v1/code/sessions/s1/worker/web-search", `{"query":"hello"}`)
	WorkerSearchHandler(c)
	require.Equal(t, http.StatusNotFound, recorder.Code)
}

// 总开关关闭时三类通道 A 端点一律 404，且不是 SPA HTML。
func TestChannelATotalSwitchOff(t *testing.T) {
	server := newSearxngHandlerServer(t, oneSearxngResult)
	setupSearchHandlerTest(t)
	applySearchHandlerSetting(t, searxngSearchSetting(server))
	applySearchHandlerSetting(t, map[string]string{"enabled": "false"})

	cases := []struct {
		name    string
		path    string
		body    string
		handler gin.HandlerFunc
	}{
		{"kimi-search", "/coding/v1/search", `{"text_query":"hello"}`, CodingSearchHandler},
		{"kimi-fetch", "/coding/v1/fetch", `{"url":"https://example.com"}`, CodingFetchHandler},
		{"codex", "/v1/alpha/search", `{"commands":{"search_query":[{"q":"a"}]}}`, CodexSearchHandler},
		{"ccr-search", "/v1/code/sessions/s1/worker/web-search", `{"query":"hello"}`, WorkerSearchHandler},
		{"ccr-fetch", "/v1/code/sessions/s1/worker/web-fetch", `{"url":"https://example.com"}`, WorkerFetchHandler},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, recorder := newPostContext(t, tc.path, tc.body)
			tc.handler(c)
			require.Equal(t, http.StatusNotFound, recorder.Code)
			require.NotContains(t, recorder.Header().Get("Content-Type"), "text/html",
				"关闭开关必须是 JSON 404，不能落 SPA HTML")
		})
	}
}

// 分开关只关对应端点：enable_codex_standalone=false 时 Codex 404，
// Kimi 搜索仍 200。
func TestCodexStandaloneGate(t *testing.T) {
	server := newSearxngHandlerServer(t, oneSearxngResult)
	setupSearchHandlerTest(t)
	applySearchHandlerSetting(t, searxngSearchSetting(server))
	applySearchHandlerSetting(t, map[string]string{"enable_codex_standalone": "false"})

	c, recorder := newPostContext(t, "/v1/alpha/search",
		`{"commands":{"search_query":[{"q":"hello"}]}}`)
	CodexSearchHandler(c)
	require.Equal(t, http.StatusNotFound, recorder.Code)

	cKimi, recorderKimi := newPostContext(t, "/coding/v1/search", `{"text_query":"hello"}`)
	CodingSearchHandler(cKimi)
	require.Equal(t, http.StatusOK, recorderKimi.Code, "只关 Codex 不影响 Kimi 端点")
}
