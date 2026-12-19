// 视频搜索契约测试（Bing Videos / DDG Videos）。全部 httptest 回环，
// SSRF 标记显式 allowPrivate 以命中回环地址。
package search

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSearchBingVideosParsesVRHM(t *testing.T) {
	// vrhm 属性是 HTML 实体编码的 JSON（真实 Bing 页面形态）。
	encoded := `&#123;&quot;murl&quot;:&quot;https://cdn.example.com/video.mp4&quot;,&quot;vt&quot;:&quot;视频&lt;b&gt;标题&lt;/b&gt;&quot;,&quot;du&quot;:&quot;example.com&quot;,&quot;vd&quot;:&quot;04:12&quot;&#125;`
	body := `<html><body><div class="vrhdata" vrhm="` + encoded + `"></div>` +
		`<div class="vrhdata" vrhm="not-json"></div></body></html>`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/videos/search", r.URL.Path)
		require.Equal(t, "new-api", r.URL.Query().Get("q"))
		require.Equal(t, "zh-CN", r.URL.Query().Get("mkt"), "默认语言映射 zh-CN")
		_, _ = w.Write([]byte(strings.Repeat("pad", 200) + body))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &videoBingURL, server.URL+"/videos/search")

	response, err := SearchVideos(setupPlatformTest(t), "new-api", "bing", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Equal(t, "bing", response.Provider)
	require.Len(t, response.Results, 1, "不可解析的 vrhm 必须跳过")
	require.Equal(t, "https://cdn.example.com/video.mp4", response.Results[0].URL)
	require.Equal(t, "视频标题", response.Results[0].Title)
	require.Equal(t, "example.com · 04:12", response.Results[0].Snippet)
}

func TestSearchBingVideosBotWall(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", 3000) + "captcha challenge" + strings.Repeat("y", 5000)))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &videoBingURL, server.URL+"/videos/search")

	_, err := SearchVideos(setupPlatformTest(t), "q", "bing", Options{MaxResults: 5})
	var failure *ProviderError
	require.ErrorAs(t, err, &failure)
	require.Equal(t, ClassBotWall, failure.Class, "前 5000 字节含反爬文案判 bot-wall")
}

func TestSearchDdgVideos(t *testing.T) {
	landing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<script>var vqd="4-1234567890";</script>`))
	}))
	t.Cleanup(landing.Close)
	swapBaseURL(t, &videoDdgLandingURL, landing.URL)

	jsServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v.js", r.URL.Path)
		require.Equal(t, "4-1234567890", r.URL.Query().Get("vqd"))
		require.Equal(t, "application/json, text/javascript, */*", r.Header.Get("Accept"))
		_, _ = w.Write([]byte(`{"results":[
			{"title":"DDG 视频","url":"https://example.com/v1","content":"不消费的正文","duration":"5:00","uploader":"频道","published":"2 周前"},
			{"title":"","url":"https://example.com/v2","content":"x"}
		]}`))
	}))
	t.Cleanup(jsServer.Close)
	swapBaseURL(t, &videoDdgJSURL, jsServer.URL+"/v.js")

	response, err := SearchVideos(setupPlatformTest(t), "q", "ddg", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Equal(t, "ddg", response.Provider)
	require.Len(t, response.Results, 2)
	require.Equal(t, "频道 · 5:00 · 2 周前", response.Results[0].Snippet)
	require.Empty(t, response.Results[0].Title == "", false)
	require.Empty(t, response.Results[1].Snippet, "uploader/duration/published 全空时不拼 snippet")
}

func TestSearchDdgVideosMissingVQD(t *testing.T) {
	landing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html>no token</html>"))
	}))
	t.Cleanup(landing.Close)
	swapBaseURL(t, &videoDdgLandingURL, landing.URL)

	_, err := SearchVideos(setupPlatformTest(t), "q", "ddg", Options{MaxResults: 5})
	var failure *ProviderError
	require.ErrorAs(t, err, &failure)
	require.Contains(t, failure.Message, "vqd token")
}

func TestSearchVideosMergesSources(t *testing.T) {
	bing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("p", 600) +
			`<div vrhm="&#123;&quot;murl&quot;:&quot;https://example.com/b1&quot;,&quot;vt&quot;:&quot;B1&quot;&#125;"></div>` +
			`<div vrhm="&#123;&quot;murl&quot;:&quot;https://example.com/shared&quot;,&quot;vt&quot;:&quot;B2&quot;&#125;"></div>`))
	}))
	t.Cleanup(bing.Close)
	swapBaseURL(t, &videoBingURL, bing.URL+"/videos/search")

	ddgLanding := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<script>var vqd="42-1";</script>`))
	}))
	t.Cleanup(ddgLanding.Close)
	swapBaseURL(t, &videoDdgLandingURL, ddgLanding.URL)
	ddgJS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"results":[{"title":"D1","url":"https://example.com/shared"},{"title":"D2","url":"https://example.com/d2"}]}`))
	}))
	t.Cleanup(ddgJS.Close)
	swapBaseURL(t, &videoDdgJSURL, ddgJS.URL+"/v.js")

	response, err := SearchVideos(setupPlatformTest(t), "q", "", Options{MaxResults: 3})
	require.NoError(t, err)
	require.Equal(t, "bing+ddg", response.Provider)
	require.Len(t, response.Results, 3, "合并去重到上限")
	require.Equal(t, "https://example.com/b1", response.Results[0].URL)
	require.Equal(t, "https://example.com/shared", response.Results[1].URL, "bing 优先，跨源重复归 bing")
	require.Equal(t, "https://example.com/d2", response.Results[2].URL)

	// 单源显式指定：只走 bing。
	response, err = SearchVideos(setupPlatformTest(t), "q", "bing", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Equal(t, "bing", response.Provider)

	// 未知 source：显式报错。
	_, err = SearchVideos(setupPlatformTest(t), "q", "youtube", Options{MaxResults: 5})
	require.Error(t, err)
	require.Contains(t, err.Error(), "unknown video source")
}

func TestSearchVideosMissingSourceNoteAndAllEmpty(t *testing.T) {
	// bing 正常，ddg vqd 失败：缺源 note。
	bing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("p", 600) +
			`<div vrhm="&#123;&quot;murl&quot;:&quot;https://example.com/b1&quot;,&quot;vt&quot;:&quot;B1&quot;&#125;"></div>`))
	}))
	t.Cleanup(bing.Close)
	swapBaseURL(t, &videoBingURL, bing.URL+"/videos/search")
	ddgLanding := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html>no token</html>"))
	}))
	t.Cleanup(ddgLanding.Close)
	swapBaseURL(t, &videoDdgLandingURL, ddgLanding.URL)

	response, err := SearchVideos(setupPlatformTest(t), "q", "", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Equal(t, "bing", response.Provider)
	require.Contains(t, response.Note, "ddg returned nothing", "缺源必须记 note")

	// 全空：报错（不返回空成功）。
	emptyBing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("p", 600)))
	}))
	t.Cleanup(emptyBing.Close)
	swapBaseURL(t, &videoBingURL, emptyBing.URL+"/videos/search")
	_, err = SearchVideos(setupPlatformTest(t), "q", "", Options{MaxResults: 5})
	require.Error(t, err)
	require.Contains(t, err.Error(), "video search failed")
}

func TestMarketForLanguage(t *testing.T) {
	require.Equal(t, "zh-CN", marketForLanguage(""))
	require.Equal(t, "zh-CN", marketForLanguage("zh"))
	require.Equal(t, "en-US", marketForLanguage("en"))
	require.Equal(t, "ja-JP", marketForLanguage("ja"))
	require.Equal(t, "ko-KR", marketForLanguage("ko"))
}
