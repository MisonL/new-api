// 抓取内核（advance_fetch 全量移植）：全部 fetch 端点（Kimi、CCR、
// /v1/search/fetch）的唯一入口。
//
// 请求与安全（方案 §3.6/§3.9.9）：
//   - 只接受 http/https；用户可控 URL 走 WithFetchSSRFValidation(allowPrivate)
//     标记 + service.NewFetchEndpointHTTPClient 的 5 跳逐跳校验客户端；
//   - fetch_allow_private=false 时即使全局 EnableSSRFProtection=false 也
//     fail-closed（入口显式拒绝）；
//   - 超时取 fetch_timeout_ms（默认 15000ms，请求不可覆盖），父 context 由
//     调用方传入；
//   - Cookie 表只从 fetch_cookie_map_env 指定的环境变量读，不存 DB；仅 https
//     请求发送，跨域重定向由客户端的 sticky 剥离丢弃。
//
// 移植来源：dsh-union-search v0.10.x advanceFetch/extractBySelector/
// decodeResponseBody/parseCookieMap, MIT, https://github.com/drscrewdriver/dsh-union-search
package search

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/andybalholm/cascadia"
	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
)

// FetchOptions 是一次抓取的请求面（通道 D 请求体字段）。
type FetchOptions struct {
	Selector     string
	Fields       string
	Mode         string // "markdown"（默认）或 "text"
	MaxChars     int
	AllowPrivate bool
	// CookieMap 已由调用方按 fetch_cookie_enabled/fetch_cookie_groups 门控并从
	// 环境变量解析；内核不再读设置。空表示不带 Cookie。
	CookieMap string
	// UserAgent/Referer 来自配置（fetch_user_agent/fetch_referer）；空 UA 用
	// 内置默认浏览器 UA，空 Referer 不发。
	UserAgent string
	Referer   string
}

// FetchField 是 fields 定向抽取的单条结果。
type FetchField struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// FetchResult 是抓取输出。Text/Markdown/Extracted 三选一（按内容分派与
// fields 存在与否）；Note 只在网关原生端点输出。
type FetchResult struct {
	URL         string       `json:"url"`
	FinalURL    string       `json:"final_url"`
	Markdown    string       `json:"markdown,omitempty"`
	Text        string       `json:"text,omitempty"`
	Extracted   []FetchField `json:"extracted,omitempty"`
	Scope       string       `json:"scope,omitempty"`
	Note        string       `json:"note,omitempty"`
	Truncated   bool         `json:"truncated"`
	ContentType string       `json:"content_type,omitempty"`
	StatusCode  int          `json:"-"`
}

// Fetch 是抓取内核入口。ctx 的超时由调用方按 fetch_timeout_ms 设置。
func Fetch(ctx context.Context, rawURL string, opt FetchOptions) (*FetchResult, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Host == "" {
		return nil, fmt.Errorf("invalid url: %.120s", rawURL)
	}
	limit := opt.MaxChars
	if limit <= 0 {
		limit = DefaultMaxFetchChars
	}
	if limit > HardMaxFetchChars {
		limit = HardMaxFetchChars
	}
	cookieEntries := parseFetchCookieMap(opt.CookieMap)

	body, contentType, finalURL, status, err := fetchWithRedirects(ctx, parsed, opt, cookieEntries)
	if err != nil {
		return nil, err
	}
	decoded := decodeFetchBody(body, contentType)

	// RSS/Atom：根元素 rss/feed 的 XML 按文本透传。
	xmlHead := decoded
	if len(xmlHead) > 2048 {
		xmlHead = xmlHead[:2048]
	}
	lowerType := strings.ToLower(contentType)
	if (strings.Contains(lowerType, "xml") || fetchXMLDeclRe.MatchString(xmlHead)) && fetchRSSRootRe.MatchString(xmlHead) {
		text := SmartTruncate(decoded, limit)
		return &FetchResult{URL: rawURL, FinalURL: finalURL, Text: text,
			Truncated: utf8.RuneCountInString(text) < utf8.RuneCountInString(decoded),
			Note:      "rss/atom xml passed through", ContentType: contentTypeOrUnknown(lowerType), StatusCode: status}, nil
	}
	if strings.Contains(lowerType, "json") {
		text := SmartTruncate(decoded, limit)
		return &FetchResult{URL: rawURL, FinalURL: finalURL, Text: text,
			Truncated: utf8.RuneCountInString(text) < utf8.RuneCountInString(decoded),
			Note:      "json body passed through", ContentType: contentTypeOrUnknown(lowerType), StatusCode: status}, nil
	}
	looksLikeHTML := strings.Contains(lowerType, "html") || strings.Contains(lowerType, "xml") ||
		(strings.TrimSpace(lowerType) == "" && fetchHTMLHintRe.MatchString(decoded[:minInt(len(decoded), 512)]))
	if looksLikeHTML {
		out := extractBySelector(decoded, opt.Selector, opt.Fields, opt.Mode, finalURL)
		if out.extracted != nil {
			return &FetchResult{URL: rawURL, FinalURL: finalURL, Extracted: out.extracted,
				Scope: out.scope, Note: out.note, ContentType: contentTypeOrUnknown(lowerType), StatusCode: status}, nil
		}
		md := out.markdown
		md = absolutizeRelativeLinks(md, finalURL)
		// 反爬挑战页识别：200 + 挑战文案 + 近空正文 → 明确失败而非垃圾正文。
		if utf8.RuneCountInString(md) < challengeBodyRuneLimit && fetchChallengeRe.MatchString(md) {
			return nil, errors.New("anti-bot challenge page detected (HTTP 200) — content likely requires a JS-rendered source")
		}
		extraNotes := make([]string, 0, 2)
		if out.note != "" {
			extraNotes = append(extraNotes, out.note)
		}
		if fetchFramesetRe.MatchString(decoded) {
			extraNotes = append(extraNotes, "frameset page: frame contents are not fetched")
		} else if len(decoded) > jsShellByteThreshold && utf8.RuneCountInString(stripAllWhitespace(md)) < jsShellTextRuneThreshold {
			extraNotes = append(extraNotes, "server HTML looks like a JS-rendered shell; content likely requires browser rendering")
		}
		truncatedMD := SmartTruncate(md, limit)
		return &FetchResult{URL: rawURL, FinalURL: finalURL, Markdown: truncatedMD,
			Truncated: utf8.RuneCountInString(md) > limit,
			Scope:     out.scope, Note: strings.Join(extraNotes, "; "), ContentType: contentTypeOrUnknown(lowerType), StatusCode: status}, nil
	}
	plain := strings.ReplaceAll(decoded, "\r\n", "\n")
	text := SmartTruncate(plain, limit)
	return &FetchResult{URL: rawURL, FinalURL: finalURL, Text: text,
		Truncated: utf8.RuneCountInString(text) < utf8.RuneCountInString(plain),
		Note:      fmt.Sprintf("content-type %q passed through as text", contentTypeOrUnknown(lowerType)), ContentType: contentTypeOrUnknown(lowerType), StatusCode: status}, nil
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func contentTypeOrUnknown(ct string) string {
	if strings.TrimSpace(ct) == "" {
		return "unknown"
	}
	return ct
}

// fetchWithRedirects 用 fetch 端点客户端发首跳，重定向由客户端
// checkRedirectForFetch 自动逐跳校验（≤5 跳、逐跳 ValidateURLForFetch、
// 跨域剥离 Cookie/Authorization/Referer 且不恢复）。Cookie 只在首跳按目标域
// 附加（仅 https）；跨域后既有 strip 保证不随跳外流。
func fetchWithRedirects(ctx context.Context, current *url.URL, opt FetchOptions, cookies []fetchCookieEntry) ([]byte, string, string, int, error) {
	client, err := service.NewFetchEndpointHTTPClient()
	if err != nil {
		return nil, "", "", 0, err
	}
	req, err := http.NewRequest(http.MethodGet, current.String(), nil)
	if err != nil {
		return nil, "", "", 0, err
	}
	ua := opt.UserAgent
	if ua == "" {
		ua = defaultSearchUserAgent
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/json;q=0.9,*/*;q=0.8")
	if opt.Referer != "" {
		req.Header.Set("Referer", opt.Referer)
	}
	if current.Scheme == "https" && len(cookies) > 0 {
		if cookie := matchFetchCookieEntry(cookies, current.Hostname()); cookie != "" {
			req.Header.Set("Cookie", cookie)
		}
	}
	req = req.WithContext(common.WithFetchSSRFValidation(ctx, opt.AllowPrivate))

	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, "", "", 0, ctx.Err()
		}
		return nil, "", "", 0, err
	}
	defer resp.Body.Close()
	finalURL := current.String()
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}
	body, readErr := common.ReadAllWithLimit(resp.Body, maxResponseBytes)
	if readErr != nil {
		return nil, "", finalURL, resp.StatusCode, fmt.Errorf("fetch response exceeds limit: %v", readErr)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", finalURL, resp.StatusCode, fmt.Errorf("HTTP %d from %s%s", resp.StatusCode, resp.Request.URL.Host, resp.Request.URL.Path)
	}
	return body, resp.Header.Get("Content-Type"), finalURL, resp.StatusCode, nil
}

// fetchSSRFPolicy 把全局 FetchSetting 快照转成 fetch 校验策略（与 transport
// 侧 service.fetchSSRFPolicyFromSetting 同源；本包不能引用 service 的私有
// 函数，故从同一快照重复构造，语义一致）。
func fetchSSRFPolicy() common.FetchSSRFPolicy {
	snapshot := system_setting.GetFetchSettingSnapshot()
	return common.FetchSSRFPolicy{
		DomainFilterMode:       snapshot.DomainFilterMode,
		DomainList:             snapshot.DomainList,
		IpFilterMode:           snapshot.IpFilterMode,
		IpList:                 snapshot.IpList,
		AllowedPorts:           snapshot.AllowedPorts,
		ApplyIPFilterForDomain: snapshot.ApplyIPFilterForDomain,
	}
}

// ---------------------------------------------------------------------------
// 字符集解码：Content-Type charset → BOM → 前 2KB <meta charset> → utf-8
// ---------------------------------------------------------------------------

var (
	fetchCharsetHeaderRe = regexp.MustCompile(`(?i)charset\s*=\s*"?([\w-]+)`)
	fetchMetaCharsetRe   = regexp.MustCompile(`(?i)<meta[^>]+charset\s*=\s*["']?\s*([\w-]+)`)
	fetchXMLDeclRe       = regexp.MustCompile(`(?i)^\s*<\?xml`)
	fetchRSSRootRe       = regexp.MustCompile(`(?i)<\s*(?:rss|feed)[\s>]`)
	fetchHTMLHintRe      = regexp.MustCompile(`(?i)<[a-z!]`)
	fetchChallengeRe     = regexp.MustCompile(`(?i)\bcaptcha\b|just a moment|checking your browser|verify (?:you are|that you are)|attention required|请完成安全验证|安全验证|人机验证|访问验证|验证码`)
	fetchFramesetRe      = regexp.MustCompile(`(?i)<frameset[\s>]`)
)

// gbLabels 统一按 gb18030 解码（超集，向后兼容）。
var gbLabels = map[string]bool{
	"gb2312": true, "gbk": true, "gb18030": true, "csgb2312": true, "gb13000": true,
}

// decodeFetchBody 按优先级解码：Content-Type charset → BOM → 前 2KB
// <meta charset> → utf-8。WHATWG 优先级：HTTP 头声明胜过 meta。
func decodeFetchBody(body []byte, contentType string) string {
	label := ""
	if m := fetchCharsetHeaderRe.FindStringSubmatch(contentType); m != nil {
		label = strings.ToLower(strings.TrimSpace(m[1]))
	}
	if label == "" && len(body) >= 3 {
		switch {
		case body[0] == 0xef && body[1] == 0xbb && body[2] == 0xbf:
			label = "utf-8"
		case body[0] == 0xff && body[1] == 0xfe:
			label = "utf-16le"
		case body[0] == 0xfe && body[1] == 0xff:
			label = "utf-16be"
		}
	}
	if label == "" {
		head := body
		if len(head) > 2048 {
			head = head[:2048]
		}
		// 先按 latin1 兼容扫描 meta；charset.DetermineEncoding 也做 BOM/子串
		// 扫描，这里显式只用 meta 结果以保持与 dsh 相同的优先级。
		if m := fetchMetaCharsetRe.FindSubmatch(head); m != nil {
			label = strings.ToLower(strings.TrimSpace(string(m[1])))
		}
	}
	if label == "" || label == "utf-8" || label == "utf8" {
		return string(body)
	}
	if gbLabels[label] {
		decoded, err := simplifiedchinese.GB18030.NewDecoder().Bytes(body)
		if err == nil {
			return string(decoded)
		}
		return string(body)
	}
	if label == "utf-16le" || label == "utf-16" || label == "utf-16be" {
		endian := unicode.LittleEndian
		if label == "utf-16be" {
			endian = unicode.BigEndian
		}
		enc := unicode.UTF16(endian, unicode.UseBOM)
		if decoded, err := enc.NewDecoder().Bytes(body); err == nil {
			return string(decoded)
		}
		return string(body)
	}
	// 其余 label 交给 x/net/html/charset（WHATWG 全表）；不认识的回退 utf-8。
	if enc, _ := charset.Lookup(label); enc != nil {
		if decoded, err := enc.NewDecoder().Bytes(body); err == nil {
			return string(decoded)
		}
	}
	return string(body)
}

// ---------------------------------------------------------------------------
// 按域 Cookie 表（只从环境变量读，内容不进 DB/日志）
// ---------------------------------------------------------------------------

type fetchCookieEntry struct {
	domain string
	cookie string
}

// parseFetchCookieMap 解析逐行 `域名 cookie串`：# 注释行与空行跳过，行内以
// 首个空白分隔，域名小写化并剥前导点；坏行丢弃。
func parseFetchCookieMap(raw string) []fetchCookieEntry {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []fetchCookieEntry
	for _, line := range strings.Split(raw, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		sep := strings.IndexAny(t, " \t")
		if sep < 0 {
			continue
		}
		domain := strings.TrimPrefix(strings.ToLower(t[:sep]), ".")
		cookie := strings.TrimSpace(t[sep+1:])
		if domain != "" && cookie != "" {
			out = append(out, fetchCookieEntry{domain: domain, cookie: cookie})
		}
	}
	return out
}

// matchFetchCookieEntry：域名相等或子域（host 以 "."+domain 结尾）。
func matchFetchCookieEntry(entries []fetchCookieEntry, hostname string) string {
	host := strings.ToLower(hostname)
	for _, e := range entries {
		if host == e.domain || strings.HasSuffix(host, "."+e.domain) {
			return e.cookie
		}
	}
	return ""
}

// CookieTableMatchesHost 报告 Cookie 表原始文本是否含 hostname 的条目。
// fetch 端点的 Cookie 组门控用：目标 host 命中条目但用户组不在
// fetch_cookie_groups 时，handler 必须返回 403 而不是静默去掉 Cookie。
func CookieTableMatchesHost(raw string, hostname string) bool {
	return matchFetchCookieEntry(parseFetchCookieMap(raw), hostname) != ""
}

// ReadFetchCookieMapEnv 从 fetch_cookie_map_env 指定的环境变量读 Cookie 表。
// 变量名不合法（非 ^[A-Z][A-Z0-9_]*$）或未设置返回空。
func ReadFetchCookieMapEnv(envName string) string {
	envName = strings.TrimSpace(envName)
	if envName == "" || !fetchEnvNameRe.MatchString(envName) {
		return ""
	}
	return os.Getenv(envName)
}

var fetchEnvNameRe = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

// ---------------------------------------------------------------------------
// selector / fields 抽取
// ---------------------------------------------------------------------------

type fetchExtractOutput struct {
	markdown  string
	extracted []FetchField
	scope     string
	note      string
}

// extractBySelector 是 dsh extractBySelector 的移植：先移除 script/style/
// noscript/template；selector 命中多个按 <hr> 连接；命中 0 个回退整页并记
// note；fields 在全文档范围查找（不受 selector 限制）。
func extractBySelector(pageHTML, selector, fields, mode, baseURL string) fetchExtractOutput {
	doc, err := parseDocument(pageHTML)
	if err != nil {
		return fetchExtractOutput{markdown: plainTextFallback(pageHTML), scope: "page"}
	}
	removeInvisibleForExtract(doc)
	note := make([]string, 0, 2)
	scope := "page"
	var scopeNodes []*html.Node
	if strings.TrimSpace(selector) != "" {
		matches := cascadiaQueryAll(doc, strings.TrimSpace(selector))
		if len(matches) > 0 {
			scopeNodes = matches
			scope = fmt.Sprintf("selector(%s)", strings.TrimSpace(selector))
			if len(matches) > 1 {
				note = append(note, fmt.Sprintf("%d matches", len(matches)))
			}
		} else {
			note = append(note, fmt.Sprintf("selector %q matched 0 nodes, fell back to whole page", strings.TrimSpace(selector)))
		}
	}
	if scopeNodes == nil {
		// 整页：以 body（或文档）为范围。
		if body := findFirstElement(doc, "body"); body != nil {
			scopeNodes = []*html.Node{body}
		} else {
			scopeNodes = []*html.Node{doc}
		}
	}

	specs := parseFetchFieldSpecs(fields)
	if len(specs) > 0 {
		extracted := make([]FetchField, 0, len(specs))
		for _, spec := range specs {
			hit := cascadiaQueryFirst(doc, spec.selector)
			if hit == nil {
				extracted = append(extracted, FetchField{Label: spec.label, Value: ""})
				continue
			}
			var value string
			if spec.attr != "" {
				value, _ = mdAttr(hit, spec.attr)
			} else {
				value = mdTextContent(hit)
			}
			clean := strings.TrimSpace(fetchWhitespaceRe.ReplaceAllString(value, " "))
			if utf8.RuneCountInString(clean) > fieldValueLimit {
				clean = string([]rune(clean)[:fieldValueLimit]) + "…"
			}
			extracted = append(extracted, FetchField{Label: spec.label, Value: clean})
		}
		return fetchExtractOutput{extracted: extracted, scope: scope,
			note: strings.Join(note, "; ")}
	}

	var inner []string
	for _, node := range scopeNodes {
		var builder strings.Builder
		for c := node.FirstChild; c != nil; c = c.NextSibling {
			_ = renderInnerHTML(&builder, c)
		}
		inner = append(inner, builder.String())
	}
	joined := strings.Join(inner, "\n<hr>\n")
	if mode == "text" {
		blocky := fetchBrRe.ReplaceAllString(joined, "\n")
		blocky = fetchBlockCloseRe.ReplaceAllString(blocky, "\n\n")
		textDoc, perr := parseDocument(blocky)
		var text string
		if perr == nil {
			text = mdTextContent(textDoc)
		} else {
			text = stripTagsFallback(blocky)
		}
		text = fetchSpaceTabRe.ReplaceAllString(text, " ")
		text = fetchMultiNewlineRe.ReplaceAllString(text, "\n\n")
		text = strings.TrimLeft(text, "\n")
		return fetchExtractOutput{markdown: strings.TrimSpace(text), scope: scope,
			note: strings.Join(note, "; ")}
	}
	md, cerr := convertHTML(joined)
	if cerr != nil {
		md = plainTextFallback(joined)
	}
	md = postprocessMarkdown(md)
	if baseURL != "" {
		md = absolutizeRelativeLinks(md, baseURL)
	}
	return fetchExtractOutput{markdown: md, scope: scope, note: strings.Join(note, "; ")}
}

// parseFetchFieldSpecs 解析 fields 语法：分号分隔 label=sel 或 label=sel|attr；
// 无 = 时视为裸 selector（label 与 selector 相同）。
type fetchFieldSpec struct {
	label    string
	selector string
	attr     string
}

func parseFetchFieldSpecs(fields string) []fetchFieldSpec {
	var out []fetchFieldSpec
	for _, raw := range strings.Split(fields, ";") {
		spec := strings.TrimSpace(raw)
		if spec == "" {
			continue
		}
		eq := strings.Index(spec, "=")
		if eq < 0 {
			out = append(out, fetchFieldSpec{label: spec, selector: spec})
			continue
		}
		label := strings.TrimSpace(spec[:eq])
		rest := strings.TrimSpace(spec[eq+1:])
		bar := strings.LastIndex(rest, "|")
		selector, attr := rest, ""
		if bar >= 0 {
			selector = strings.TrimSpace(rest[:bar])
			attr = strings.TrimSpace(rest[bar+1:])
		}
		if label != "" && selector != "" {
			out = append(out, fetchFieldSpec{label: label, selector: selector, attr: attr})
		}
	}
	return out
}

// plainTextFallback 是 dsh 转换失败回退：去 script/style 等后取纯文本。
func plainTextFallback(pageHTML string) string {
	doc, err := parseDocument(pageHTML)
	if err != nil {
		return stripTagsFallback(pageHTML)
	}
	removeInvisibleForExtract(doc)
	text := mdTextContent(doc)
	text = fetchSpaceTabRe.ReplaceAllString(text, " ")
	text = fetchMultiNewlineRe.ReplaceAllString(text, "\n\n")
	return strings.TrimSpace(text)
}

func stripTagsFallback(s string) string {
	text := fetchTagRe.ReplaceAllString(s, " ")
	text = fetchSpaceTabRe.ReplaceAllString(text, " ")
	text = fetchMultiNewlineRe.ReplaceAllString(text, "\n\n")
	return strings.TrimSpace(text)
}

// removeInvisibleForExtract 移除 script/style/noscript/template（extract 与
// markdown 失败回退共用）。
func removeInvisibleForExtract(doc *html.Node) {
	var remove func(*html.Node)
	remove = func(n *html.Node) {
		for c := n.FirstChild; c != nil; {
			next := c.NextSibling
			if c.Type == html.ElementNode {
				switch strings.ToLower(c.Data) {
				case "script", "style", "noscript", "template":
					n.RemoveChild(c)
					c = next
					continue
				}
			}
			remove(c)
			c = next
		}
	}
	remove(doc)
}

func stripAllWhitespace(s string) string {
	return fetchAnySpaceRe.ReplaceAllString(s, "")
}

var (
	fetchWhitespaceRe   = regexp.MustCompile(`\s+`)
	fetchSpaceTabRe     = regexp.MustCompile(`[ \t]+`)
	fetchMultiNewlineRe = regexp.MustCompile(`\n{3,}`)
	fetchBrRe           = regexp.MustCompile(`(?i)<br\s*/?>`)
	fetchBlockCloseRe   = regexp.MustCompile(`(?i)</(?:p|div|li|tr|td|th|section|article|blockquote|pre|h[1-6]|table|ul|ol|figcaption|dd|dt)>`)
	fetchTagRe          = regexp.MustCompile(`<[^>]*>`)
	fetchAnySpaceRe     = regexp.MustCompile(`\s`)
)

// renderInnerHTML 输出节点的 HTML 形态（含节点自身）。
func renderInnerHTML(builder *strings.Builder, n *html.Node) error {
	return html.Render(builder, n)
}

// parseDocument 解析完整 HTML 文档。
func parseDocument(pageHTML string) (*html.Node, error) {
	return html.Parse(strings.NewReader(pageHTML))
}

func findFirstElement(doc *html.Node, name string) *html.Node {
	var walk func(*html.Node) *html.Node
	walk = func(n *html.Node) *html.Node {
		if n.Type == html.ElementNode && strings.EqualFold(n.Data, name) {
			return n
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if found := walk(c); found != nil {
				return found
			}
		}
		return nil
	}
	return walk(doc)
}

// cascadiaQueryAll / cascadiaQueryFirst 用 cascadia 在文档范围执行 CSS selector。
func cascadiaQueryAll(doc *html.Node, selector string) []*html.Node {
	sel, err := cascadia.Compile(selector)
	if err != nil {
		return nil
	}
	return sel.MatchAll(doc)
}

func cascadiaQueryFirst(doc *html.Node, selector string) *html.Node {
	sel, err := cascadia.Compile(selector)
	if err != nil {
		return nil
	}
	return sel.MatchFirst(doc)
}
