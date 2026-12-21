package search

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// 上游漂移回归：线上 Bing 视频页在缺少 FORM 表单码时只服务端渲染 1 张卡片
// （其余靠 JS 懒加载），导致解析结果恒为 1 条甚至 0 条。Bing 自己的视频搜索
// 表单（action=/videos/search）提交隐藏域 form=QBLH，带上该参数后服务端
// 渲染完整列表（实测 zh-CN 30 条 / en-US 50 条）。
func TestSearchBingVideosSendsFormCode(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "QBLH", r.URL.Query().Get("FORM"), "必须带 Bing 视频搜索表单码")
		require.Equal(t, "zh-CN", r.URL.Query().Get("mkt"))
		_, _ = w.Write([]byte(strings.Repeat("p", 600) +
			`<div vrhm="&#123;&quot;murl&quot;:&quot;https://example.com/b1&quot;,&quot;vt&quot;:&quot;B1&quot;&#125;"></div>`))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &videoBingURL, server.URL+"/videos/search")

	response, err := SearchVideos(setupPlatformTest(t), "q", "bing", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Len(t, response.Results, 1)
}

// 上游漂移回归：线上 DDG v.js 的 results[] 已不再带 url 字段，页面地址放在
// content 字段（embed_url 为播放器地址）。只认 url 的实现在线上恒为 0 条。
func TestSearchDdgVideosFallsBackToContentURL(t *testing.T) {
	landing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<script>var vqd="4-1234567890";</script>`))
	}))
	t.Cleanup(landing.Close)
	swapBaseURL(t, &videoDdgLandingURL, landing.URL)

	jsServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"results":[
			{"title":"只有 content 的线上形态","content":"https://example.com/v1","embed_url":"https://example.com/embed/v1","duration":"5:00","uploader":"频道","published":"2 周前"},
			{"title":"带 url 的旧形态","url":"https://example.com/v2","content":"不消费的正文","duration":"1:00"},
			{"title":"既无 url 也无绝对 content","content":"只是一段说明文字"}
		]}`))
	}))
	t.Cleanup(jsServer.Close)
	swapBaseURL(t, &videoDdgJSURL, jsServer.URL+"/v.js")

	response, err := SearchVideos(setupPlatformTest(t), "q", "ddg", Options{MaxResults: 5})
	require.NoError(t, err)
	require.Len(t, response.Results, 2, "既无 url 也无绝对 content 的条目必须跳过")
	require.Equal(t, "https://example.com/v1", response.Results[0].URL, "url 缺失时回退 content 里的绝对地址")
	require.Equal(t, "https://example.com/v2", response.Results[1].URL, "url 存在时优先用 url")
	require.Equal(t, "频道 · 5:00 · 2 周前", response.Results[0].Snippet)
}

// content 回退只接受干净的绝对地址：上游把「URL + 说明文字」放进同一个字段
// 时整串当 URL 会产出非法链接，宁可丢弃该条目；无 host 的伪地址同样丢弃。
func TestDdgVideoURLRejectsTrailingText(t *testing.T) {
	require.Equal(t, "", ddgVideoURL("", "https://example.com/v3 这是说明"))
	require.Equal(t, "", ddgVideoURL("", "https://"))
	require.Equal(t, "", ddgVideoURL("", "https://example.com/has space"))
	require.Equal(t, "https://example.com/v4", ddgVideoURL("", "https://example.com/v4"))
}
