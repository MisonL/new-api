// 手册、引擎测试与 SearXNG 探测的契约测试。
package search

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/require"
)

// ---------------------------------------------------------------------------
// manual.go
// ---------------------------------------------------------------------------

func TestManualListAndStaticTopics(t *testing.T) {
	list := ManualListText()
	require.Contains(t, list, "advance_fetch")
	require.Contains(t, list, "advanced_search")
	require.Contains(t, list, "fetch-types")
	require.Contains(t, list, "time-filters")

	for _, topic := range ManualStaticTopicIDs() {
		text, err := ManualStaticText(topic)
		require.NoError(t, err)
		require.NotEmpty(t, text)
	}
	_, err := ManualStaticText("nonexistent")
	require.Error(t, err)

	// 工具组合主题：advance_fetch 四节、advanced_search 两节。
	advanceFetch, err := ManualToolText("advance_fetch")
	require.NoError(t, err)
	require.Contains(t, advanceFetch, "[fetch-types]")
	require.Contains(t, advanceFetch, "[fields-syntax]")
	require.Contains(t, advanceFetch, "[identity]")
	require.Contains(t, advanceFetch, "[troubleshooting]")
	advanced, err := ManualToolText("advanced_search")
	require.NoError(t, err)
	require.Contains(t, advanced, "[time-filters]")
	require.Contains(t, advanced, "[engines]")
	require.Contains(t, advanced, "admin manual endpoint", "engines 主题在公开端点指向管理端")
}

func TestManualEnginesText(t *testing.T) {
	text := ManualEnginesText(EnabledEnginesView{
		Enabled:             []string{"bing", "ddg"},
		ExplicitOnly:        []string{"openai"},
		Free:                []string{"ddg", "bing"},
		Usable:              []string{"bing", "ddg", "openai"},
		HiddenUnusableCount: 2,
	})
	require.Contains(t, text, "bing, ddg")
	require.Contains(t, text, "openai")
	require.Contains(t, text, "Free keyless: ddg, bing")
	require.Contains(t, text, "2 more engine(s)")

	empty := ManualEnginesText(EnabledEnginesView{})
	require.Contains(t, empty, "Currently enabled: none")
	require.NotContains(t, empty, "Billable", "无显式专用后端时不输出该段")
}

// ---------------------------------------------------------------------------
// engine_tester.go
// ---------------------------------------------------------------------------

func TestEngineTestEnabledEngines(t *testing.T) {
	settings := operation_setting.SearchSetting{
		Provider:                "bing",
		ProviderOrder:           []string{"bing", "ddg", "openai"},
		ExplicitEngineAllowlist: []string{"kimi"},
	}
	ids := EngineTestEnabledEngines(settings)
	require.Equal(t, []string{"bing", "ddg", "kimi"}, ids, "kimi 已在 allowlist 即参与测试；只有模型内置 4 个是显式专用")
}

func TestRunEngineTestsStatuses(t *testing.T) {
	captureSearchSettings(t)
	previousInterval := engineTestRetryInterval
	engineTestRetryInterval = time.Millisecond
	t.Cleanup(func() { engineTestRetryInterval = previousInterval })

	okProvider := &fakeProvider{id: "bing", perCall: func(_ int, _ string, _ Options) (Response, error) {
		return Response{Provider: "bing", Results: []Result{
			{Title: "样例标题", URL: "https://example.com/sample", Snippet: "样例"},
		}}, nil
	}}
	registerFake(t, "bing", okProvider)
	failProvider := &fakeProvider{id: "ddg", perCall: func(_ int, _ string, _ Options) (Response, error) {
		return Response{}, newProviderError("ddg", ClassBotWall, 202, "challenge")
	}}
	registerFake(t, "ddg", failProvider)
	emptyProvider := &fakeProvider{id: "anysearch", perCall: func(_ int, _ string, _ Options) (Response, error) {
		return Response{Provider: "anysearch", Results: []Result{}}, nil
	}}
	registerFake(t, "anysearch", emptyProvider)
	applySearchSetting(t, map[string]string{
		"provider": "bing", "provider_order": `["bing","ddg","anysearch"]`, "disabled_providers": `["ddg"]`,
	})

	results := RunEngineTests(context.Background(), EngineTestRequest{
		Engines: []string{"bing", "ddg", "anysearch", "perplexity"},
	})
	require.Len(t, results, 4)
	byEngine := map[string]EngineTestResult{}
	for _, result := range results {
		byEngine[result.Engine] = result
	}
	require.Equal(t, string(EngineTestOK), byEngine["bing"].Status)
	require.Equal(t, "样例标题", byEngine["bing"].SampleTitle)
	require.Equal(t, "https://example.com/sample", byEngine["bing"].SampleURL)
	require.Equal(t, string(EngineTestDisabled), byEngine["ddg"].Status)
	require.Equal(t, string(EngineTestFail), byEngine["anysearch"].Status)
	require.Equal(t, string(ClassInvalidResponse), byEngine["anysearch"].FailureClass, "0 结果重试后仍为空判 invalid-response")
	require.Equal(t, string(EngineTestFail), byEngine["perplexity"].Status)
	require.Contains(t, byEngine["perplexity"].Error, "PERPLEXITY_API_KEY", "缺 key 报错指出环境变量名")
}

func TestRunEngineTestsDefaultQueryAndOrder(t *testing.T) {
	captureSearchSettings(t)
	previousInterval := engineTestRetryInterval
	engineTestRetryInterval = time.Millisecond
	t.Cleanup(func() { engineTestRetryInterval = previousInterval })

	var queries []string
	provider := &fakeProvider{id: "bing", perCall: func(_ int, query string, _ Options) (Response, error) {
		queries = append(queries, query)
		return Response{Provider: "bing", Results: []Result{{Title: "t", URL: "https://example.com"}}}, nil
	}}
	registerFake(t, "bing", provider)
	applySearchSetting(t, map[string]string{"provider": "bing", "provider_order": `["bing"]`})

	results := RunEngineTests(context.Background(), EngineTestRequest{})
	require.Len(t, results, 1)
	require.Equal(t, "bing", results[0].Engine)
	require.Equal(t, engineTestDefaultQuery, queries[0], "缺省查询为 hello world")

	// 显式 maxResults 传递与 clamp。
	RunEngineTests(context.Background(), EngineTestRequest{Engines: []string{"bing"}, Query: "自定义", MaxResults: 50})
	require.Equal(t, "自定义", queries[len(queries)-1])
}

func TestRunEngineTestsAutoUsesRealRouting(t *testing.T) {
	captureSearchSettings(t)
	previousInterval := engineTestRetryInterval
	engineTestRetryInterval = time.Millisecond
	t.Cleanup(func() { engineTestRetryInterval = previousInterval })

	provider := &fakeProvider{id: "bing", perCall: func(_ int, _ string, _ Options) (Response, error) {
		return Response{Provider: "bing", Results: []Result{{Title: "t", URL: "https://example.com"}}}, nil
	}}
	registerFake(t, "bing", provider)
	applySearchSetting(t, map[string]string{
		"provider": "bing", "provider_order": `["bing"]`, "disabled_providers": "[]",
	})

	results := RunEngineTests(context.Background(), EngineTestRequest{Engines: []string{"auto"}})
	require.Len(t, results, 1)
	require.Equal(t, string(EngineTestOK), results[0].Status)
	require.Equal(t, "bing", results[0].EngineUsed, "auto 报告实际命中的引擎")
}

// ---------------------------------------------------------------------------
// probe.go
// ---------------------------------------------------------------------------

func TestProbeInstancesOKAndHints(t *testing.T) {
	allowAllPorts(t)
	okServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/search", r.URL.Path)
		require.Equal(t, "hello world", r.URL.Query().Get("q"))
		require.Equal(t, "json", r.URL.Query().Get("format"))
		_, _ = w.Write([]byte(`{"results":[{"title":"a"},{"title":"b"}]}`))
	}))
	t.Cleanup(okServer.Close)

	// 200 非 JSON：format 未放行提示。
	htmlServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html>blocked</html>"))
	}))
	t.Cleanup(htmlServer.Close)

	// 403：settings.yml 提示。
	forbiddenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(forbiddenServer.Close)

	results, err := ProbeInstances(context.Background(), []string{
		okServer.URL, htmlServer.URL, forbiddenServer.URL,
	})
	require.NoError(t, err)
	require.Len(t, results, 3)
	require.True(t, results[0].OK)
	require.Equal(t, 2, results[0].Results, "0 结果不判失败，数量如实回报")
	require.False(t, results[1].OK)
	require.Contains(t, results[1].Hint, "not a JSON results array")
	require.False(t, results[2].OK)
	require.Equal(t, 403, results[2].Status)
	require.Contains(t, results[2].Hint, "search.formats", "403 给 settings.yml 放行 json 的提示")
}

func TestProbeInstancesRejectsInvalidInput(t *testing.T) {
	_, err := ProbeInstances(context.Background(), []string{"ftp://example.com"})
	require.Error(t, err)
	_, err = ProbeInstances(context.Background(), []string{"http://user:pass@127.0.0.1:8080"})
	require.Error(t, err, "拒绝 userinfo")
	_, err = ProbeInstances(context.Background(), []string{" "})
	require.Error(t, err)
	_, err = ProbeInstances(context.Background(), make([]string, 21))
	require.Error(t, err, "最多 20 个")
}

func TestProbeInstancesUnreachableLocal(t *testing.T) {
	allowAllPorts(t)
	// 占用一个端口然后关闭，得到一个确定不可达的回环地址。
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := server.URL
	server.Close()

	results, err := ProbeInstances(context.Background(), []string{url})
	require.NoError(t, err)
	require.Len(t, results, 1)
	require.False(t, results[0].OK)
	require.Contains(t, results[0].Hint, "不可达", "本地实例不可达给容器提示")
}

func TestProbeInstancesTrimsTrailingSlash(t *testing.T) {
	allowAllPorts(t)
	var seenPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenPath = r.URL.Path
		_, _ = w.Write([]byte(`{"results":[]}`))
	}))
	t.Cleanup(server.Close)

	results, err := ProbeInstances(context.Background(), []string{server.URL + "/"})
	require.NoError(t, err)
	require.True(t, results[0].OK)
	require.True(t, strings.HasSuffix(seenPath, "/search"), "尾部斜杠剥除后拼 /search")
}
