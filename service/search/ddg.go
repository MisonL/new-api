// DuckDuckGo HTML 与 Lite 适配器。移植来源：dsh-union-search v0.10.x,
// MIT, https://github.com/drscrewdriver/dsh-union-search（URL 解码、块解析、
// 反爬判定与 3 次尝试节奏取自该插件）。
//
// 免费无 key；DDG 反爬页（202/anomaly/captcha）判 bot-wall；"无结果"与
// "解析失败"都归 invalid-response 触发回退。
package search

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	ddgProviderID     = "ddg"
	ddgLiteProviderID = "ddg_lite"

	ddgMaxAttempts = 3
	// ddgEmptyBodyBytes 与 bing 一致：反爬/跳转壳页通常极小。
	ddgEmptyBodyBytes = 500
)

var (
	ddgRetryInterval = 1500 * time.Millisecond
	ddgPerAttempt    = 12 * time.Second

	// ddgSearchBaseURL / ddgLiteBaseURL 是变量：单测指向 httptest。
	ddgSearchBaseURL = "https://html.duckduckgo.com/html/"
	ddgLiteBaseURL   = "https://lite.duckduckgo.com/lite/"

	ddgChallengeRe = regexp.MustCompile(`(?i)anomaly|captcha|unusual traffic|robot check`)
	// result 块以三层闭合 div 结束（dsh 正则语义）。
	ddgBlockRe        = regexp.MustCompile(`(?s)<div class="result results_links.*?</div>\s*</div>\s*</div>`)
	ddgURLAttrRe      = regexp.MustCompile(`<a[^>]*class="result__a"[^>]*href="([^"]*)"`)
	ddgTitleRe        = regexp.MustCompile(`<a[^>]*class="result__a"[^>]*>(.*?)</a>`)
	ddgSnippetRe      = regexp.MustCompile(`<a[^>]*class="result__snippet"[^>]*>(.*?)</a>`)
	ddgDateRe         = regexp.MustCompile(`<span[^>]*>\s*([\dT:.+-]+)\s*</span>`)
	ddgLiteLinkRe     = regexp.MustCompile(`(?s)<a[^>]*class=['"]result-link['"][^>]*>.*?</a>`)
	ddgLiteSnippetRe  = regexp.MustCompile(`(?s)class=['"]result-snippet['"][^>]*>(.*?)</td>`)
	ddgLiteHrefRe     = regexp.MustCompile(`href="([^"]*)"`)
	ddgLiteTitleRe    = regexp.MustCompile(`(?s)class=['"]result-link['"][^>]*>(.*?)</a>`)
	ddgUDDGRedirectRe = regexp.MustCompile(`uddg=([^&]+)`)
)

func init() {
	RegisterProvider(ddgProviderID, newDdgProvider)
	RegisterProvider(ddgLiteProviderID, newDdgLiteProvider)
}

type ddgProvider struct {
	lite       bool
	id         string
	region     string
	safeSearch string
	timeout    time.Duration
}

func newDdgProvider(cfg ProviderConfig) (Provider, error) {
	return newDdgLike(cfg, false)
}

func newDdgLiteProvider(cfg ProviderConfig) (Provider, error) {
	return newDdgLike(cfg, true)
}

func newDdgLike(cfg ProviderConfig, lite bool) (Provider, error) {
	safeSearch := strings.ToLower(strings.TrimSpace(cfg.SafeSearch))
	if safeSearch == "" {
		safeSearch = "off"
	}
	switch safeSearch {
	case "off", "moderate", "strict":
	default:
		return nil, fmt.Errorf("ddg safe_search %q 不合法", cfg.SafeSearch)
	}
	timeout := cfg.Timeout
	if timeout <= 0 || timeout > ddgPerAttempt {
		timeout = ddgPerAttempt
	}
	id := ddgProviderID
	if lite {
		id = ddgLiteProviderID
	}
	return &ddgProvider{lite: lite, id: id, region: strings.TrimSpace(cfg.Region), safeSearch: safeSearch, timeout: timeout}, nil
}

func (p *ddgProvider) Name() string { return p.id }

func (p *ddgProvider) Search(ctx context.Context, query string, opt Options) (Response, error) {
	target := p.searchURL(query, opt)
	var lastFailure *ProviderError
	for attempt := 0; attempt < ddgMaxAttempts; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return Response{}, newProviderError(p.id, ClassTransient, 0, "ddg retry budget exhausted")
			case <-time.After(ddgRetryInterval):
			}
		}
		attemptCtx, cancel := context.WithTimeout(ctx, p.timeout)
		results, err := p.attempt(attemptCtx, target)
		cancel()
		if err == nil {
			return Response{Provider: p.id, Results: results}, nil
		}
		lastFailure = asProviderError(p.id, err)
		if lastFailure.Class != ClassInvalidResponse && lastFailure.Class != ClassBotWall {
			return Response{}, lastFailure
		}
	}
	if lastFailure == nil {
		lastFailure = newProviderError(p.id, ClassInvalidResponse, 0, "ddg returned no results")
	}
	return Response{}, lastFailure
}

func (p *ddgProvider) searchURL(query string, opt Options) string {
	params := url.Values{}
	params.Set("q", query)
	if !p.lite && p.region != "" {
		params.Set("kl", p.region)
	}
	// adlt 映射：off→-1 / moderate→0 / strict→1（Bing 直接用字面，两者不同）。
	switch p.safeSearch {
	case "strict":
		params.Set("adlt", "1")
	case "moderate":
		params.Set("adlt", "0")
	default:
		params.Set("adlt", "-1")
	}
	// df 固定档：d/w/m/y；绝对/相对时间由编排层近似到 Recency 固定档。
	switch opt.Recency {
	case "day":
		params.Set("df", "d")
	case "week":
		params.Set("df", "w")
	case "month":
		params.Set("df", "m")
	case "year":
		params.Set("df", "y")
	}
	base := ddgSearchBaseURL
	if p.lite {
		base = ddgLiteBaseURL
	}
	return base + "?" + params.Encode()
}

func (p *ddgProvider) attempt(ctx context.Context, target string) ([]Result, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, newProviderError(p.id, ClassUnknown, 0, sanitizeMessage(target, err.Error()))
	}
	req.Header.Set("User-Agent", defaultSearchUserAgent)
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")

	resp, err := doBackendRequest(ctx, p.id, req)
	if err != nil {
		return nil, err
	}
	if resp.Status == http.StatusAccepted {
		return nil, newProviderError(p.id, ClassBotWall, resp.Status, "duckduckgo served an anti-bot challenge page")
	}
	head := resp.Body
	if len(head) > 4000 {
		head = head[:4000]
	}
	if ddgChallengeRe.MatchString(strings.ToLower(string(head))) {
		return nil, newProviderError(p.id, ClassBotWall, resp.Status, "duckduckgo served an anti-bot challenge page")
	}
	if len(resp.Body) <= ddgEmptyBodyBytes {
		return nil, newProviderError(p.id, ClassInvalidResponse, resp.Status, "duckduckgo returned an empty page")
	}
	results := p.parse(resp.Body)
	if len(results) == 0 {
		return nil, newProviderError(p.id, ClassInvalidResponse, resp.Status, "duckduckgo returned no parsable results")
	}
	return results, nil
}

func (p *ddgProvider) parse(body []byte) []Result {
	if p.lite {
		return parseDdgLiteResults(string(body))
	}
	return parseDdgResults(string(body))
}

// parseDdgResults 解析 result 块：result__a 链接/标题、result__snippet 摘要。
func parseDdgResults(body string) []Result {
	var results []Result
	seen := map[string]bool{}
	for _, block := range ddgBlockRe.FindAllString(body, -1) {
		urlMatch := ddgURLAttrRe.FindStringSubmatch(block)
		finalURL := extractDdgURL(urlMatch[1])
		if finalURL == "" || seen[finalURL] {
			continue
		}
		title := ""
		if m := ddgTitleRe.FindStringSubmatch(block); m != nil {
			title = stripHTMLTags(m[1])
		}
		snippet := ""
		if m := ddgSnippetRe.FindStringSubmatch(block); m != nil {
			snippet = stripHTMLTags(m[1])
		}
		seen[finalURL] = true
		results = append(results, Result{Title: title, URL: finalURL, Snippet: snippet})
	}
	return results
}

// parseDdgLiteResults 解析 lite 版 result-link / result-snippet 序列对。
func parseDdgLiteResults(body string) []Result {
	links := ddgLiteLinkRe.FindAllString(body, -1)
	snippets := ddgLiteSnippetRe.FindAllString(body, -1)
	var results []Result
	seen := map[string]bool{}
	for i, tag := range links {
		href := ddgLiteHrefRe.FindStringSubmatch(tag)
		if href == nil {
			continue
		}
		finalURL := extractDdgURL(href[1])
		if finalURL == "" || seen[finalURL] {
			continue
		}
		title := ""
		if m := ddgLiteTitleRe.FindStringSubmatch(tag); m != nil {
			title = stripHTMLTags(m[1])
		}
		snippet := ""
		if i < len(snippets) {
			if m := ddgLiteSnippetRe.FindStringSubmatch(snippets[i]); m != nil {
				snippet = stripHTMLTags(m[1])
			}
		}
		seen[finalURL] = true
		results = append(results, Result{Title: title, URL: finalURL, Snippet: snippet})
	}
	return results
}

// extractDdgURL 解包 DDG 重定向（//duckduckgo.com/l/?uddg=<encoded>）与
// 协议相对地址。
func extractDdgURL(raw string) string {
	if raw == "" {
		return ""
	}
	if m := ddgUDDGRedirectRe.FindStringSubmatch(raw); m != nil {
		if decoded, err := url.QueryUnescape(m[1]); err == nil {
			raw = decoded
		} else {
			raw = m[1]
		}
	}
	if strings.HasPrefix(raw, "//") {
		return "https:" + raw
	}
	if isHTTPURL(raw) {
		return raw
	}
	return ""
}

// stripHTMLTags 去标签并解码常见实体（dsh stripTags 的等价简化，实体交给
// net/html 语义的常见三种）。
func stripHTMLTags(s string) string {
	replacer := strings.NewReplacer("&amp;", "&", "&lt;", "<", "&gt;", ">", "&quot;", `"`, "&#x27;", "'", "&#39;", "'")
	s = replacer.Replace(s)
	var builder strings.Builder
	inTag := false
	for _, r := range s {
		switch {
		case r == '<':
			inTag = true
		case r == '>':
			inTag = false
		case !inTag:
			builder.WriteRune(r)
		}
	}
	return strings.TrimSpace(builder.String())
}
