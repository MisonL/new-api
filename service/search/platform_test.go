// 平台搜索契约测试（10 平台 fixture + 入口行为）。全部 httptest 回环，
// SSRF 标记显式 allowPrivate 以命中回环地址；不发真实网络请求。
package search

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

// setupPlatformTest 放宽端口白名单（httptest 随机高位端口）并显式允许私网
// 回环地址。
func setupPlatformTest(t *testing.T) context.Context {
	t.Helper()
	allowAllPorts(t)
	return common.WithFetchSSRFValidation(context.Background(), true)
}

func TestSearchGithub(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/search/repositories", r.URL.Path)
		require.Equal(t, "new-api", r.URL.Query().Get("q"))
		require.Equal(t, "3", r.URL.Query().Get("per_page"))
		require.Equal(t, "application/vnd.github+json", r.Header.Get("Accept"))
		_, _ = w.Write([]byte(`{"items":[{"html_url":"https://github.com/a/b","full_name":"a/b","description":"统一网关","stargazers_count":123}]}`))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &platformGithubAPI, server.URL)

	response, err := SearchPlatform(setupPlatformTest(t), "github", "new-api", Options{MaxResults: 3})
	require.NoError(t, err)
	require.Equal(t, "github", response.Provider)
	require.Len(t, response.Results, 1)
	require.Equal(t, "https://github.com/a/b", response.Results[0].URL)
	require.Equal(t, "a/b", response.Results[0].Title)
	require.Equal(t, "统一网关 stars: 123", response.Results[0].Snippet)
}

func TestSearchV2exFiltersHotFeed(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/api/topics/hot.json", r.URL.Path)
		_, _ = w.Write([]byte(`[
			{"id":11,"title":"网关发布新版本","content":"new-api 2.0 发布了"},
			{"id":22,"title":"无关话题","content":"今天天气不错"},
			{"id":33,"title":"另一条","content":"提到 NEW-API 的帖子"}
		]`))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &platformV2exBase, server.URL)

	response, err := SearchPlatform(setupPlatformTest(t), "v2ex", "new-api", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Len(t, response.Results, 2, "只保留 title/content 命中的热帖")
	require.True(t, strings.HasSuffix(response.Results[0].URL, "/t/11"), "URL 必须是 /t/{id} 帖子页")
	require.Contains(t, response.Note, "hot-topics feed", "v2ex 必须说明只是热帖流过滤")
}

func TestSearchBilibili(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "https://www.bilibili.com", r.Header.Get("Referer"))
		_, _ = w.Write([]byte(`{"code":0,"data":{"result":[
			{"data":[{"arcurl":"https://www.bilibili.com/video/av1","title":"<em class=\"keyword\">网关</em>介绍","bvid":"BV1","desc":"视频简介超长内容应该被截断到两百字符以内这是一段很长的描述文本用于验证截断行为一二三四五六七八九十百千万亿abcdefghijklmnopqrstuvwxyz0123456789abcdefghijklmnopqrstuvwxyz0123456789abcdefghijklmnopqrstuvwxyz0123456789abcdefghijklmnopqrstuvwxyz0123456789"}]}
		]}}`))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &platformBilibiliAPI, server.URL)

	response, err := SearchPlatform(setupPlatformTest(t), "bilibili", "网关", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Len(t, response.Results, 1)
	require.Equal(t, "网关介绍", response.Results[0].Title, "高亮标签必须剥除")
	require.LessOrEqual(t, len([]rune(response.Results[0].Snippet)), 200)

	// code != 0：显式报错。
	errorServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":-412,"message":"请求被风控"}`))
	}))
	t.Cleanup(errorServer.Close)
	swapBaseURL(t, &platformBilibiliAPI, errorServer.URL)
	_, err = SearchPlatform(setupPlatformTest(t), "bilibili", "网关", Options{MaxResults: 5})
	var failure *ProviderError
	require.ErrorAs(t, err, &failure)
	require.Equal(t, ClassInvalidResponse, failure.Class)
}

func TestSearchRedditAndHackerNews(t *testing.T) {
	reddit := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/search.json", r.URL.Path)
		require.Contains(t, r.Header.Get("User-Agent"), "new-api", "UA 必须带来源说明")
		_, _ = w.Write([]byte(`{"data":{"children":[
			{"data":{"url":"https://example.com/post","title":"Reddit 帖子","selftext":"正文内容"}},
			{"data":{"url":"","title":"无链接帖"}}
		]}}`))
	}))
	t.Cleanup(reddit.Close)
	swapBaseURL(t, &platformRedditBase, reddit.URL)
	response, err := SearchPlatform(setupPlatformTest(t), "reddit", "q", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Len(t, response.Results, 1)
	require.Equal(t, "https://example.com/post", response.Results[0].URL)
	require.Equal(t, "正文内容", response.Results[0].Snippet)

	hn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"hits":[
			{"objectID":"1","url":"https://example.com/a","title":"有外链","points":42,"num_comments":7},
			{"objectID":"2","url":null,"story_title":"纯讨论","points":3,"num_comments":1},
			{"objectID":"3","url":"https://example.com/b","title":null,"story_title":null}
		]}`))
	}))
	t.Cleanup(hn.Close)
	swapBaseURL(t, &platformHnAPI, hn.URL)
	response, err = SearchPlatform(setupPlatformTest(t), "hn", "q", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Len(t, response.Results, 2, "无标题的 hit 必须跳过")
	require.Equal(t, "https://example.com/a", response.Results[0].URL)
	require.Equal(t, "HN discussion · 42 points · 7 comments", response.Results[0].Snippet)
	require.Equal(t, "https://news.ycombinator.com/item?id=2", response.Results[1].URL, "纯讨论帖用 HN 讨论页")
}

func TestSearchStackOverflow(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "stackoverflow", r.URL.Query().Get("site"))
		_, _ = w.Write([]byte(`{"items":[
			{"link":"https://stackoverflow.com/q/1","title":"怎么部署","score":15,"answer_count":3,"is_answered":true},
			{"link":"https://stackoverflow.com/q/2","title":"怎么重启","score":0,"answer_count":0,"is_answered":false}
		]}`))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &platformStackAPI, server.URL)

	response, err := SearchPlatform(setupPlatformTest(t), "stackoverflow", "部署", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Len(t, response.Results, 2)
	require.Equal(t, "answered · score 15 · 3 answers", response.Results[0].Snippet)
	require.Equal(t, "unanswered · score 0 · 0 answers", response.Results[1].Snippet)

	errorServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"error_message":"throttled","items":[]}`))
	}))
	t.Cleanup(errorServer.Close)
	swapBaseURL(t, &platformStackAPI, errorServer.URL)
	_, err = SearchPlatform(setupPlatformTest(t), "stackoverflow", "部署", Options{MaxResults: 5})
	var failure *ProviderError
	require.ErrorAs(t, err, &failure)
	require.Equal(t, ClassInvalidResponse, failure.Class)
}

func TestSearchWikipedia(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/w/api.php", r.URL.Path)
		require.Equal(t, "统一 网关", r.URL.Query().Get("srsearch"))
		_, _ = w.Write([]byte(`{"query":{"search":[
			{"title":"统一 AI 网关","snippet":"<span class=\"searchmatch\">网关</span>介绍页"}
		]}}`))
	}))
	t.Cleanup(server.Close)
	previous := map[string]string{"en": wikipediaBaseByLang["en"], "zh": wikipediaBaseByLang["zh"]}
	wikipediaBaseByLang["en"] = server.URL
	wikipediaBaseByLang["zh"] = server.URL
	t.Cleanup(func() { wikipediaBaseByLang["en"], wikipediaBaseByLang["zh"] = previous["en"], previous["zh"] })

	// opt.Language 为空时按 dsh 语义走中文站条目。
	response, err := SearchPlatform(setupPlatformTest(t), "wikipedia", "统一 网关", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Len(t, response.Results, 1)
	require.Equal(t, "网关介绍页", response.Results[0].Snippet, "高亮标签必须剥除")
	require.Contains(t, response.Results[0].URL, "/wiki/", "URL 必须是 /wiki/ 条目页")
	require.NotContains(t, response.Results[0].URL, " ", "标题空格转下划线")

	enResponse, err := SearchPlatform(setupPlatformTest(t), "wikipedia", "统一 网关", Options{MaxResults: 5, Language: "en"})
	require.NoError(t, err)
	require.Len(t, enResponse.Results, 1)
}

func TestSearchNpm(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/-/v1/search", r.URL.Path)
		_, _ = w.Write([]byte(`{"objects":[
			{"package":{"name":"pkg-a","version":"1.2.3","description":"A package","links":{"npm":"https://www.npmjs.com/package/pkg-a"}}},
			{"package":{"name":"pkg-b","version":"","description":"","links":{}}}
		]}`))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &platformNpmRegistry, server.URL)

	response, err := SearchPlatform(setupPlatformTest(t), "npm", "pkg", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Len(t, response.Results, 2)
	require.Equal(t, "https://www.npmjs.com/package/pkg-a", response.Results[0].URL)
	require.Equal(t, "v1.2.3 — A package", response.Results[0].Snippet)
	require.Equal(t, "https://www.npmjs.com/package/pkg-b", response.Results[1].URL, "无 links.npm 时构造包页")
}

func TestSearchPlatformUnknownAndClamp(t *testing.T) {
	_, err := SearchPlatform(setupPlatformTest(t), "nonexistent", "q", Options{MaxResults: 5})
	require.Error(t, err)
	require.Contains(t, err.Error(), "unknown platform")

	require.False(t, IsKnownPlatform("nonexistent"))
	for _, id := range []string{"github", "v2ex", "bilibili", "reddit", "hn", "stackoverflow", "wikipedia", "npm", "youtube", "vimeo"} {
		require.True(t, IsKnownPlatform(id))
	}
}

func TestSearchPlatformNoResultsNote(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"items":[]}`))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &platformGithubAPI, server.URL)

	response, err := SearchPlatform(setupPlatformTest(t), "github", "nothing", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Empty(t, response.Results)
	require.Contains(t, response.Note, "no results", "空结果必须显式说明")
}

func TestSliceBalancedObjectAndCollectByKey(t *testing.T) {
	text := `prefix {"a":{"b":"包含 } 与 { 的字符串"},"c":[{"videoRenderer":{"videoId":"v1"}}],"d":{"videoRenderer":{"videoId":"v2"}}} suffix`
	start := strings.Index(text, "{")
	obj := sliceBalancedObject(text, start)
	require.True(t, strings.HasPrefix(obj, "{"))
	require.True(t, strings.HasSuffix(obj, "}"))
	var data map[string]any
	require.NoError(t, common.UnmarshalJsonStr(obj, &data), "配对结果必须是合法 JSON")
	var renderers []map[string]any
	collectByKey(data, "videoRenderer", &renderers)
	require.Len(t, renderers, 2, "递归收集所有层级的 videoRenderer")
}

func TestSearchYoutube(t *testing.T) {
	// ytInitialData 嵌套在 script 里，层级与真实页面一致地深。
	renderer := `{"videoRenderer":{"videoId":"abc123","title":{"runs":[{"text":"视频标题"}]},
		"ownerText":{"runs":[{"text":"频道名"}]},"lengthText":{"simpleText":"10:24"},
		"viewCountText":{"simpleText":"1,234 次观看"},"publishedTimeText":{"simpleText":"3 天前"}}}`
	body := `<html><script>var ytInitialData = {"contents":{"section":[{"item":` + renderer + `}]}};</script></html>`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "en-US,en;q=0.9", r.Header.Get("Accept-Language"))
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &platformYoutubeURL, server.URL+"/results")

	response, err := SearchPlatform(setupPlatformTest(t), "youtube", "网关", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Len(t, response.Results, 1)
	require.Equal(t, "https://www.youtube.com/watch?v=abc123", response.Results[0].URL)
	require.Equal(t, "视频标题", response.Results[0].Title)
	require.Equal(t, "频道名 · 10:24 · 1,234 次观看 · 3 天前", response.Results[0].Snippet)

	// ytInitialData 缺失：显式报错。
	badServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html><body>consent page</body></html>"))
	}))
	t.Cleanup(badServer.Close)
	swapBaseURL(t, &platformYoutubeURL, badServer.URL+"/results")
	_, err = SearchPlatform(setupPlatformTest(t), "youtube", "网关", Options{MaxResults: 5})
	var failure *ProviderError
	require.ErrorAs(t, err, &failure)
	require.Equal(t, ClassInvalidResponse, failure.Class)
}

// TestSearchYoutubeLargePage 覆盖真实桌面结果页体积：线上 ytInitialData 前的
// 引导脚本让整页达到 1.2MB-1.9MB，超过搜索后端与抓取共用的 1MB 上限。平台
// 抓取必须按平台自己的上限读取，否则 youtube 平台恒定返回 invalid-response。
func TestSearchYoutubeLargePage(t *testing.T) {
	renderer := `{"videoRenderer":{"videoId":"bigpage","title":{"runs":[{"text":"大页面视频"}]}}}`
	prefix := `<html><script>var ytcfg = ` + strings.Repeat("1", int(maxResponseBytes)) + `;</script>`
	body := prefix + `<script>var ytInitialData = {"contents":{"section":[{"item":` + renderer + `}]}};</script></html>`
	require.Greater(t, len(body), int(maxResponseBytes), "夹具必须超过 1MB 才能覆盖真实场景")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &platformYoutubeURL, server.URL+"/results")

	response, err := SearchPlatform(setupPlatformTest(t), "youtube", "网关", Options{MaxResults: 5})
	require.NoError(t, err, "超过 1MB 的平台页必须能解析")
	require.Len(t, response.Results, 1)
	require.Equal(t, "https://www.youtube.com/watch?v=bigpage", response.Results[0].URL)
	require.Equal(t, "大页面视频", response.Results[0].Title)
}

// TestSearchPlatformRejectsOversizedPage 断言平台响应体上限是硬上限：超过平台
// 上限时必须报错，不静默截断成半个页面。
func TestSearchPlatformRejectsOversizedPage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("a", int(maxPlatformResponseBytes)+1024)))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &platformYoutubeURL, server.URL+"/results")

	_, err := SearchPlatform(setupPlatformTest(t), "youtube", "网关", Options{MaxResults: 5})
	require.Error(t, err, "超限必须报错而不是截断")
	var failure *ProviderError
	require.ErrorAs(t, err, &failure)
	require.Equal(t, ClassInvalidResponse, failure.Class)
}

func TestSearchVimeo(t *testing.T) {
	body := `<div>{"uri":"/videos/111","name":"Vimeo 视频 \"一\""}</div>` +
		`<div>{"uri":"/videos/222"}</div>` +
		`<div>{"uri":"/videos/111"}</div>`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &platformVimeoURL, server.URL+"/search")

	response, err := SearchPlatform(setupPlatformTest(t), "vimeo", "q", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Len(t, response.Results, 2, "同一视频 id 必须去重")
	require.Equal(t, "https://vimeo.com/111", response.Results[0].URL)
	require.Equal(t, `Vimeo 视频 "一"`, response.Results[0].Title, "name 是 JSON 字符串字面量，必须解码")
}

func TestSearchVimeoFallbackFiltersHosts(t *testing.T) {
	captureSearchSettings(t)
	fallback := &fakeProvider{id: "searxng", perCall: func(_ int, query string, _ Options) (Response, error) {
		require.Contains(t, query, "site:vimeo.com", "回落查询必须带 site 限定")
		return Response{Provider: "searxng", Results: []Result{
			{Title: "vimeo 命中", URL: "https://vimeo.com/999"},
			{Title: "vimeo 子域命中", URL: "https://player.vimeo.com/video/998"},
			{Title: "非 vimeo 命中", URL: "https://example.com/not-vimeo"},
		}}, nil
	}}
	registerFake(t, "searxng", fallback)
	applySearchSetting(t, map[string]string{
		"provider": "searxng", "provider_order": "[]", "disabled_providers": "[]",
		"providers": `{"searxng":{"searxng_mode":"public"}}`,
	})

	// 主路径 vimeo 搜索页为空。
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html><body>no embedded videos</body></html>"))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &platformVimeoURL, server.URL+"/search")

	response, err := SearchPlatform(setupPlatformTest(t), "vimeo", "网关", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Len(t, response.Results, 2, "回落结果只保留 vimeo.com host")
	require.Contains(t, response.Note, "site:vimeo.com", "回落必须记 note")
	require.Contains(t, response.Note, "empty", "主路径返回空页面时 note 必须说清楚是空页面")
	require.NotContains(t, response.Note, "unavailable",
		"主路径正常返回空页面时 note 不能说上游不可用")
}

// TestSearchVimeoFallbackEmptyAfterHostFilterKeepsNote 覆盖「主路径空 + 回落链
// 有结果但被 host 过滤为空」：note 仍要说明走过 site:vimeo.com 回落，否则排障
// 时只能看到通用 no results，看不出回落发生过。
func TestSearchVimeoFallbackEmptyAfterHostFilterKeepsNote(t *testing.T) {
	captureSearchSettings(t)
	fallback := &fakeProvider{id: "searxng", perCall: func(_ int, query string, _ Options) (Response, error) {
		require.Contains(t, query, "site:vimeo.com")
		return Response{Provider: "searxng", Results: []Result{
			{Title: "非 vimeo 命中", URL: "https://example.com/not-vimeo"},
		}}, nil
	}}
	registerFake(t, "searxng", fallback)
	applySearchSetting(t, map[string]string{
		"provider": "searxng", "provider_order": "[]", "disabled_providers": "[]",
		"providers": `{"searxng":{"searxng_mode":"public"}}`,
	})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html><body>no embedded videos</body></html>"))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &platformVimeoURL, server.URL+"/search")

	response, err := SearchPlatform(setupPlatformTest(t), "vimeo", "网关", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Len(t, response.Results, 0, "非 vimeo host 必须被过滤掉")
	require.Contains(t, response.Note, "site:vimeo.com", "回落过滤为空时 note 仍要记回落")
}

// TestSearchRedditFallbackEmptyAfterHostFilterKeepsNote 同 vimeo：回落结果被
// host 过滤为空时仍保留回落 note。
func TestSearchRedditFallbackEmptyAfterHostFilterKeepsNote(t *testing.T) {
	captureSearchSettings(t)
	fallback := &fakeProvider{id: "searxng", perCall: func(_ int, query string, _ Options) (Response, error) {
		require.Contains(t, query, "site:reddit.com")
		return Response{Provider: "searxng", Results: []Result{
			{Title: "非 reddit 命中", URL: "https://example.com/not-reddit"},
		}}, nil
	}}
	registerFake(t, "searxng", fallback)
	applySearchSetting(t, map[string]string{
		"provider": "searxng", "provider_order": "[]", "disabled_providers": "[]",
		"providers": `{"searxng":{"searxng_mode":"public"}}`,
	})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"children":[]}}`))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &platformRedditBase, server.URL)

	response, err := SearchPlatform(setupPlatformTest(t), "reddit", "golang", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Len(t, response.Results, 0, "非 reddit host 必须被过滤掉")
	require.Contains(t, response.Note, "site:reddit.com", "回落过滤为空时 note 仍要记回落")
}

// TestSearchRedditFallsBackWhenUpstreamBlocked 覆盖 Reddit 匿名 JSON 端点下线：
// old.reddit.com/search.json 现在对本部署出口返回 403 Blocked。平台必须回落
// site:reddit.com 网页搜索，而不是把上游错误直接抛给调用方。
func TestSearchRedditFallsBackWhenUpstreamBlocked(t *testing.T) {
	captureSearchSettings(t)
	fallback := &fakeProvider{id: "searxng", perCall: func(_ int, query string, _ Options) (Response, error) {
		require.Contains(t, query, "site:reddit.com", "回落查询必须带 site 限定")
		return Response{Provider: "searxng", Results: []Result{
			{Title: "reddit 命中", URL: "https://www.reddit.com/r/golang/comments/1/x/"},
		}}, nil
	}}
	registerFake(t, "searxng", fallback)
	applySearchSetting(t, map[string]string{
		"provider": "searxng", "provider_order": "[]", "disabled_providers": "[]",
		"providers": `{"searxng":{"searxng_mode":"public"}}`,
	})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte("<html><head><title>Blocked</title></head><body>blocked</body></html>"))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &platformRedditBase, server.URL)

	response, err := SearchPlatform(setupPlatformTest(t), "reddit", "golang", Options{MaxResults: 5})
	require.NoError(t, err, "上游封锁必须回落而不是直接失败")
	require.Len(t, response.Results, 1)
	require.Equal(t, "https://www.reddit.com/r/golang/comments/1/x/", response.Results[0].URL)
	require.Contains(t, response.Note, "site:reddit.com", "回落必须记 note")
	require.Contains(t, response.Note, "unavailable",
		"上游被封锁时 note 必须说清楚是上游不可用")
	require.NotContains(t, response.Note, "no results",
		"上游被封锁时 note 不能说成上游无结果")
}

// TestSearchRedditFallsBackWhenUpstreamEmpty 覆盖上游正常返回但没有匹配项的情形：
// reddit 返回 200 但 children 为空。此时回落 site:reddit.com 网页搜索，note 必须
// 说明是「上游无结果」，不能与「上游不可用」混为一谈——两者的排障方向不同。
func TestSearchRedditFallsBackWhenUpstreamEmpty(t *testing.T) {
	captureSearchSettings(t)
	fallback := &fakeProvider{id: "searxng", perCall: func(_ int, query string, _ Options) (Response, error) {
		require.Contains(t, query, "site:reddit.com", "回落查询必须带 site 限定")
		return Response{Provider: "searxng", Results: []Result{
			{Title: "reddit 命中", URL: "https://www.reddit.com/r/golang/comments/1/x/"},
		}}, nil
	}}
	registerFake(t, "searxng", fallback)
	applySearchSetting(t, map[string]string{
		"provider": "searxng", "provider_order": "[]", "disabled_providers": "[]",
		"providers": `{"searxng":{"searxng_mode":"public"}}`,
	})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"children":[]}}`))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &platformRedditBase, server.URL)

	response, err := SearchPlatform(setupPlatformTest(t), "reddit", "golang", Options{MaxResults: 5})
	require.NoError(t, err, "上游无结果必须回落而不是直接失败")
	require.Len(t, response.Results, 1)
	require.Contains(t, response.Note, "site:reddit.com", "回落必须记 note")
	require.Contains(t, response.Note, "returned no results",
		"上游正常返回但无匹配时 note 必须说明是上游无结果")
	require.NotContains(t, response.Note, "unavailable",
		"上游正常返回但无匹配时 note 不能说成上游不可用")
}

// TestSearchVimeoFallsBackWhenUpstreamBlocked 覆盖上游把搜索页换成挑战页的漂移：
// vimeo.com/search 现在对匿名请求返回 403 CAPTCHA Challenge。此时平台必须回落
// site:vimeo.com 网页搜索，而不是把上游错误直接抛给调用方。
func TestSearchVimeoFallsBackWhenUpstreamBlocked(t *testing.T) {
	captureSearchSettings(t)
	fallback := &fakeProvider{id: "searxng", perCall: func(_ int, query string, opt Options) (Response, error) {
		require.Contains(t, query, "site:vimeo.com", "回落查询必须带 site 限定")
		require.Equal(t, "en", opt.Language,
			"回落必须用平台自身上游的语言（vimeo 请求带 en-US Accept-Language），"+
				"继承部署语言会让英文站点在中文部署下 0 结果")
		return Response{Provider: "searxng", Results: []Result{
			{Title: "vimeo 命中", URL: "https://vimeo.com/999"},
		}}, nil
	}}
	registerFake(t, "searxng", fallback)
	applySearchSetting(t, map[string]string{
		"provider": "searxng", "provider_order": "[]", "disabled_providers": "[]",
		"providers": `{"searxng":{"searxng_mode":"public"}}`,
	})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte("<html><head><title>Vimeo / CAPTCHA Challenge</title></head><body>challenge</body></html>"))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &platformVimeoURL, server.URL+"/search")

	response, err := SearchPlatform(setupPlatformTest(t), "vimeo", "网关", Options{MaxResults: 5})
	require.NoError(t, err, "上游挑战页必须回落而不是直接失败")
	require.Len(t, response.Results, 1)
	require.Equal(t, "https://vimeo.com/999", response.Results[0].URL)
	require.Contains(t, response.Note, "site:vimeo.com", "回落必须记 note")
	require.Contains(t, response.Note, "unavailable",
		"上游返回挑战页时 note 必须说清楚是上游不可用")
	require.NotContains(t, response.Note, "empty",
		"上游返回挑战页时 note 不能说成搜索页为空")
}
