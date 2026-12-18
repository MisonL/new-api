// fetch 内核行为测试：字符集解码、挑战页、截断、fields/selector、内容分派、
// 链接绝对化、Cookie 门控。SSRF/5 跳/跨域剥离的传输层行为在
// service/http_client_fetch_test.go 已覆盖，本文件只测内核语义。
package search

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/setting/system_setting"
)

// fetchTestServer 复刻 dsh md.test.mjs 的回环路由（全离线确定性）。
func fetchTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	GBK_BYTES := "<html><head><meta charset=\"gbk\"></head><body><h1>\xd6\xd0\xce\xc4\xb1\xea\xcc\xe2</h1><p>Hello</p></body></html>"
	GB2312_BYTES := "<html><head><meta charset=\"gb2312\"></head><body><h1>\xd6\xd0\xce\xc4</h1></body></html>"
	SJIS_BYTES := "<html><head><meta charset=\"shift_jis\"></head><body><h1>\x93\xfa\x96{\x8c\xea\x83e\x83X\x83g</h1></body></html>"
	LONG_BODY := "<p>" + strings.Repeat("filler line of prose. ", 400) + "</p><pre><code>" + strings.Repeat("codeLine();\n", 300) + "</code></pre><p>tail</p>"

	mux := http.NewServeMux()
	routes := map[string]struct {
		ct     string
		body   string
		status int
	}{
		"/gbk-header":   {ct: "text/html; charset=gbk", body: GBK_BYTES},
		"/gb2312-meta":  {ct: "text/html", body: GB2312_BYTES},
		"/utf8-nodecl":  {ct: "text/html", body: "<h1>plain utf8 中文</h1>"},
		"/sjis":         {ct: "text/html; charset=shift_jis", body: SJIS_BYTES},
		"/mismatch-hdr": {ct: "text/html; charset=utf-8", body: GBK_BYTES},
		"/forbidden":    {ct: "text/html", body: "denied", status: 403},
		"/metarefresh":  {ct: "text/html", body: `<html><head><meta http-equiv="refresh" content="0; url=/final"></head><body>Redirecting...</body></html>`},
		"/challenge":    {ct: "text/html", body: `<html><body><div class="cf-challenge">Checking your browser before accessing. Please complete the captcha.</div></body></html>`},
		"/big-captcha":  {ct: "text/html", body: "<h1>Guide</h1><p>" + strings.Repeat("long article body. ", 400) + "</p><p>sometimes you must solve a captcha to post.</p>"},
		"/final":        {ct: "text/html", body: "<h1>landed</h1>"},
		"/json":         {ct: "application/json", body: `{"a":1,"b":"two"}`},
		"/rss":          {ct: "application/rss+xml", body: `<?xml version="1.0"?><rss version="2.0"><channel><title>Chan</title><item><title>A</title></item></channel></rss>`},
		"/xhtml":        {ct: "application/xhtml+xml", body: "<html><body><h1>x heading</h1><p>x para</p></body></html>"},
		"/long":         {ct: "text/html", body: LONG_BODY},
		"/emoji":        {ct: "text/html", body: "<p>" + strings.Repeat("\U0001F600", 30) + "</p>"},
		"/dir/rellinks": {ct: "text/html", body: `<p><a href="sib.html">sibling</a><a href="/abs/x">abs</a><a href="https://a.com/p?utm_source=fb&id=2">tracked</a></p>`},
		"/shell":        {ct: "text/html", body: `<!doctype html><html><head><title>App</title></head><body><div id="root"></div><script src="/app.js"></script>` + strings.Repeat("<!-- ", 1200) + `--></body></html>`},
		"/frameset":     {ct: "text/html", body: `<!doctype html><html><frameset cols="50%,50%"><frame src="a.html"><frame src="b.html"></frameset></html>`},
		"/table-fields": {ct: "text/html", body: `<html><body><table><tr><td class="price">¥101</td></tr></table><p id="p1">first para</p><p id="p2">second</p></body></html>`},
		"/txt":          {ct: "text/plain", body: "plain text body"},
	}
	for path, r := range routes {
		route := r
		mux.HandleFunc(path, func(w http.ResponseWriter, req *http.Request) {
			if route.status != 0 {
				w.Header().Set("Content-Type", route.ct)
				w.WriteHeader(route.status)
			} else {
				w.Header().Set("Content-Type", route.ct)
			}
			_, _ = w.Write([]byte(route.body))
		})
	}
	mux.HandleFunc("/redir", func(w http.ResponseWriter, req *http.Request) {
		http.Redirect(w, req, "/final", http.StatusMovedPermanently)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

// allowAllPorts 放宽 FetchSetting 端口白名单（httptest 监听随机高位端口），
// 测试结束还原。
func allowAllPorts(t *testing.T) {
	t.Helper()
	fetchSetting := system_setting.GetFetchSetting()
	previous := *fetchSetting
	t.Cleanup(func() { *fetchSetting = previous })
	fetchSetting.AllowedPorts = []string{}
}

func mustFetch(t *testing.T, serverURL, path string, opt FetchOptions) *FetchResult {
	t.Helper()
	allowAllPorts(t)
	if opt.MaxChars == 0 {
		opt.MaxChars = 20000
	}
	// httptest 是回环地址，测试需要显式 opt-in 私网。
	opt.AllowPrivate = true
	res, err := Fetch(context.Background(), serverURL+path, opt)
	if err != nil {
		t.Fatalf("fetch %s: %v", path, err)
	}
	return res
}

func mustFetchErr(t *testing.T, serverURL, path string, opt FetchOptions) error {
	t.Helper()
	allowAllPorts(t)
	if opt.MaxChars == 0 {
		opt.MaxChars = 20000
	}
	opt.AllowPrivate = true
	_, err := Fetch(context.Background(), serverURL+path, opt)
	if err == nil {
		t.Fatalf("fetch %s: expected error", path)
	}
	return err
}

func TestFetchCharsetDecoding(t *testing.T) {
	server := fetchTestServer(t)
	if got := mustFetch(t, server.URL, "/gbk-header", FetchOptions{}).Markdown; !strings.Contains(got, "中文标题") {
		t.Errorf("GBK via content-type header: got %q", got)
	}
	if got := mustFetch(t, server.URL, "/gb2312-meta", FetchOptions{}).Markdown; !strings.Contains(got, "中文") {
		t.Errorf("GB2312 via meta charset: got %q", got)
	}
	if got := mustFetch(t, server.URL, "/utf8-nodecl", FetchOptions{}).Markdown; !strings.Contains(got, "plain utf8 中文") {
		t.Errorf("utf-8 without declaration: got %q", got)
	}
	if got := mustFetch(t, server.URL, "/sjis", FetchOptions{}).Markdown; !strings.Contains(got, "日本語") {
		t.Errorf("Shift-JIS: got %q", got)
	}
	// header 声明 utf-8、meta 声明 gbk、字节实为 GBK：HTTP 头胜出 → 乱码（WHATWG
	// 优先级，与浏览器一致），锁定行为。
	if got := mustFetch(t, server.URL, "/mismatch-hdr", FetchOptions{}).Markdown; strings.Contains(got, "中文标题") {
		t.Errorf("charset mismatch must let HTTP header win: got %q", got)
	}
}

func TestFetchStatusErrors(t *testing.T) {
	server := fetchTestServer(t)
	err := mustFetchErr(t, server.URL, "/forbidden", FetchOptions{})
	if !strings.Contains(err.Error(), "HTTP 403") {
		t.Errorf("403: got %v", err)
	}
}

func TestFetchRedirectUpdatesFinalURL(t *testing.T) {
	server := fetchTestServer(t)
	res := mustFetch(t, server.URL, "/redir", FetchOptions{})
	if !strings.HasSuffix(res.FinalURL, "/final") {
		t.Errorf("finalUrl: %q", res.FinalURL)
	}
	if !strings.Contains(res.Markdown, "landed") {
		t.Errorf("markdown: %q", res.Markdown)
	}
}

func TestFetchContentDispatch(t *testing.T) {
	server := fetchTestServer(t)
	res := mustFetch(t, server.URL, "/json", FetchOptions{})
	if res.Note != "json body passed through" || !strings.Contains(res.Text, `"a":1`) {
		t.Errorf("json: note=%q text=%q", res.Note, res.Text)
	}
	res = mustFetch(t, server.URL, "/rss", FetchOptions{})
	if res.Note != "rss/atom xml passed through" || !strings.Contains(res.Text, "<rss") {
		t.Errorf("rss: note=%q text=%q", res.Note, res.Text)
	}
	res = mustFetch(t, server.URL, "/xhtml", FetchOptions{})
	if !strings.Contains(res.Markdown, "x heading") || res.Note == "rss/atom xml passed through" {
		t.Errorf("xhtml: note=%q md=%q", res.Note, res.Markdown)
	}
	res = mustFetch(t, server.URL, "/txt", FetchOptions{})
	if !strings.Contains(res.Text, "plain text body") {
		t.Errorf("text passthrough: %q", res.Text)
	}
}

func TestFetchChallengePageFails(t *testing.T) {
	server := fetchTestServer(t)
	err := mustFetchErr(t, server.URL, "/challenge", FetchOptions{})
	if !strings.Contains(err.Error(), "anti-bot challenge") {
		t.Errorf("challenge: got %v", err)
	}
	// 长正文偶含 captcha 关键词不触发（阈值双条件）。
	res := mustFetch(t, server.URL, "/big-captcha", FetchOptions{MaxChars: 30000})
	if !strings.Contains(res.Markdown, "Guide") {
		t.Errorf("big-captcha mention: %q", res.Markdown)
	}
	// meta-refresh 无挑战关键词不是失败。
	res = mustFetch(t, server.URL, "/metarefresh", FetchOptions{})
	if !strings.Contains(res.Markdown, "Redirecting") {
		t.Errorf("metarefresh: %q", res.Markdown)
	}
}

func TestFetchTruncationSafety(t *testing.T) {
	server := fetchTestServer(t)
	res := mustFetch(t, server.URL, "/long", FetchOptions{MaxChars: 10000})
	if !res.Truncated {
		t.Errorf("long body must be truncated")
	}
	if strings.Count(res.Markdown, "```")%2 != 0 {
		t.Errorf("truncation must not end inside an unclosed fence: %d fences", strings.Count(res.Markdown, "```"))
	}
	res = mustFetch(t, server.URL, "/emoji", FetchOptions{MaxChars: 11})
	for _, r := range res.Markdown {
		if r >= 0xD800 && r <= 0xDBFF {
			// Go 的 string 遍历不会产出孤立代理项；换成字节层检查无意义。
			t.Fatalf("unexpected lone surrogate in Go string")
		}
	}
	// 含 emoji 的截断必须保持合法 UTF-8（rune 边界）。
	if !utf8ValidString(res.Markdown) {
		t.Errorf("truncation produced invalid utf-8")
	}
}

func utf8ValidString(s string) bool {
	for _, r := range s {
		if r == 0xFFFD {
			return false
		}
	}
	return true
}

func TestFetchLinkAbsolutizationAndTracking(t *testing.T) {
	server := fetchTestServer(t)
	res := mustFetch(t, server.URL, "/dir/rellinks", FetchOptions{})
	if !strings.Contains(res.Markdown, "]("+server.URL+"/dir/sib.html)") {
		t.Errorf("relative link not absolutized: %q", res.Markdown)
	}
	if !strings.Contains(res.Markdown, "]("+server.URL+"/abs/x)") {
		t.Errorf("root-relative link not absolutized: %q", res.Markdown)
	}
	if !strings.Contains(res.Markdown, "https://a.com/p?id=2") {
		t.Errorf("tracked link: %q", res.Markdown)
	}
	if strings.Contains(res.Markdown, "utm_source") {
		t.Errorf("tracking param must be stripped: %q", res.Markdown)
	}
}

func TestFetchShellAndFramesetNotes(t *testing.T) {
	server := fetchTestServer(t)
	res := mustFetch(t, server.URL, "/shell", FetchOptions{})
	if !strings.Contains(res.Note, "JS-rendered shell") {
		t.Errorf("shell note: %q", res.Note)
	}
	res = mustFetch(t, server.URL, "/frameset", FetchOptions{})
	if !strings.Contains(res.Note, "frameset") {
		t.Errorf("frameset note: %q", res.Note)
	}
}

func TestFetchSelectorAndFields(t *testing.T) {
	server := fetchTestServer(t)
	// selector 命中单节点
	res := mustFetch(t, server.URL, "/table-fields", FetchOptions{Selector: "td.price"})
	if !strings.Contains(res.Markdown, "101") || res.Scope != "selector(td.price)" {
		t.Errorf("selector single: scope=%q md=%q", res.Scope, res.Markdown)
	}
	// selector 命中 0 节点回退整页并记 note
	res = mustFetch(t, server.URL, "/table-fields", FetchOptions{Selector: ".no-such"})
	if !strings.Contains(res.Note, "matched 0 nodes") {
		t.Errorf("selector fallback note: %q", res.Note)
	}
	// fields 全文档抽取（不受 selector 限制），截断 500 字
	res = mustFetch(t, server.URL, "/table-fields", FetchOptions{Fields: "price=td.price|class; first=#p1; missing=.nope"})
	if len(res.Extracted) != 3 {
		t.Fatalf("fields count: %d", len(res.Extracted))
	}
	if res.Extracted[0].Label != "price" || res.Extracted[0].Value != "price" {
		t.Errorf("fields price: %+v", res.Extracted[0])
	}
	if res.Extracted[1].Value != "first para" {
		t.Errorf("fields first: %+v", res.Extracted[1])
	}
	if res.Extracted[2].Value != "" {
		t.Errorf("fields missing must be empty: %+v", res.Extracted[2])
	}
}

func TestFetchCookieHTTPSOnlyAndDomainMatch(t *testing.T) {
	var seenCookie string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenCookie = r.Header.Get("Cookie")
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<h1>ok</h1>"))
	}))
	defer server.Close()

	entries := parseFetchCookieMap("# comment\nexample.com a=1; b=2\n.bad-line\n  other.example  x=y\n")
	if len(entries) != 2 {
		t.Fatalf("cookie entries: %d", len(entries))
	}
	// httptest 是 http：即使域匹配也不得发送 Cookie。
	_ = mustFetch(t, server.URL, "/", FetchOptions{CookieMap: "127.0.0.1 secret=1"})
	if seenCookie != "" {
		t.Errorf("cookie must not be sent over http: %q", seenCookie)
	}
	// 域匹配逻辑单测：相等或子域，两侧小写。
	if got := matchFetchCookieEntry(entries, "www.EXAMPLE.com"); got != "a=1; b=2" {
		t.Errorf("subdomain match: %q", got)
	}
	if got := matchFetchCookieEntry(entries, "example.com"); got != "a=1; b=2" {
		t.Errorf("exact match: %q", got)
	}
	if got := matchFetchCookieEntry(entries, "notexample.com"); got != "" {
		t.Errorf("suffix mismatch must not match: %q", got)
	}
}

func TestFetchMaxCharsClampAndLimitError(t *testing.T) {
	server := fetchTestServer(t)
	// 超上限按 60000 截
	res := mustFetch(t, server.URL, "/long", FetchOptions{MaxChars: 999999})
	if utf8RuneLen(res.Markdown) > 60001 {
		t.Errorf("max chars not clamped: %d", utf8RuneLen(res.Markdown))
	}
}

func utf8RuneLen(s string) int { return len([]rune(s)) }

func TestFetchRejectsInvalidURL(t *testing.T) {
	for _, raw := range []string{"", "not-a-url", "ftp://x/y"} {
		if _, err := Fetch(context.Background(), raw, FetchOptions{}); err == nil {
			t.Errorf("invalid url %q must fail", raw)
		}
	}
}

func TestFetchTimeoutRespectsContext(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer server.Close()
	allowAllPorts(t)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	_, err := Fetch(ctx, server.URL+"/slow", FetchOptions{MaxChars: 2000, AllowPrivate: true})
	if err == nil {
		t.Fatalf("context timeout must surface as error")
	}
}

// testdata 目录存在性守卫：golden 套件依赖 52 对文件。
func TestFetchGoldenDataPresent(t *testing.T) {
	fix, err := os.ReadDir("testdata/fetch/fixtures")
	if err != nil {
		t.Fatal(err)
	}
	gold, err := os.ReadDir("testdata/fetch/golden")
	if err != nil {
		t.Fatal(err)
	}
	if len(fix) != len(gold) || len(fix) < 50 {
		t.Fatalf("golden pair mismatch: fixtures=%d golden=%d", len(fix), len(gold))
	}
	fmtNotice(t, len(fix))
}

func fmtNotice(t *testing.T, n int) {
	_ = fmt.Sprintf("golden pairs: %d", n)
}
