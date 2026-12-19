// Package search 的 Bing 免费 HTML 适配器。移植来源：dsh-union-search v0.11.0,
// MIT, https://github.com/drscrewdriver/dsh-union-search（SERP 解析与查询 token
// 相关性校验取自该插件）。
//
// 风险说明见方案 §3.9.12：免费 HTML 抓取可能违反 Bing 服务条款，且查询无结果时
// Bing 会返回无关缓存 SERP，因此相关性校验不得省略。默认不启用，管理员显式写进
// provider_order 才会被调用。
package search

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/setting/operation_setting"
	"golang.org/x/net/html"
)

const bingProviderID = "bing"

// bingEmptyBodyBytes 是"空响应"阈值：SerpAPI 之外的免费 HTML 在被风控时通常
// 返回一个极小的跳转/壳页面。
const bingEmptyBodyBytes = 500

// bingMaxAttempts / bingRetryInterval 对应 dsh 的 3 次尝试、1.5s 间隔（§3.9.1）。
// 只对空响应与命中挑战页重试；网络错误与 5xx 直接上抛，由编排层按 transient
// 重试一次，避免"适配器 3 次 × 编排层 2 次"的乘法放大。
const (
	bingMaxAttempts    = 3
	bingPerAttemptTime = 12 * time.Second
)

// bingRetryInterval 与 bingSearchBaseURL 是变量而非常量：单测要能在毫秒级跑完
// 三次尝试，并把 SERP 指向 httptest 夹具而不是真实 bing.com。
var (
	bingRetryInterval = 1500 * time.Millisecond
	bingSearchBaseURL = "https://www.bing.com/search"
)

// bingChallengeRe 识别风控页/验证页。
var bingChallengeRe = regexp.MustCompile(`(?i)(captcha|unusual traffic|robot check|are you a human|powchallengesolver|please solve the challenge)`)

type bingProvider struct {
	market     string
	safeSearch string
	language   string
	timeout    time.Duration
}

func newBingProvider(cfg ProviderConfig) (Provider, error) {
	market := strings.TrimSpace(cfg.BingMarket)
	if market == "" {
		market = operation_setting.DefaultBingMarket
	}
	safeSearch := strings.ToLower(strings.TrimSpace(cfg.SafeSearch))
	if safeSearch == "" {
		safeSearch = "off"
	}
	switch safeSearch {
	case "off", "moderate", "strict":
	default:
		return nil, fmt.Errorf("bing safe_search %q 不合法", cfg.SafeSearch)
	}
	timeout := cfg.Timeout
	if timeout <= 0 || timeout > bingPerAttemptTime {
		timeout = bingPerAttemptTime
	}
	return &bingProvider{market: market, safeSearch: safeSearch, language: cfg.Language, timeout: timeout}, nil
}

func init() {
	RegisterProvider(bingProviderID, newBingProvider)
}

func (p *bingProvider) Name() string { return bingProviderID }

func (p *bingProvider) Search(ctx context.Context, query string, opt Options) (Response, error) {
	target := p.searchURL(query)
	var lastFailure *ProviderError
	for attempt := 0; attempt < bingMaxAttempts; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return Response{}, newProviderError(bingProviderID, ClassTransient, 0, "bing retry budget exhausted")
			case <-time.After(bingRetryInterval):
			}
		}
		attemptCtx, cancel := context.WithTimeout(ctx, p.timeout)
		results, err := p.attempt(attemptCtx, target)
		cancel()
		if err == nil {
			return Response{Provider: bingProviderID, Results: results}, nil
		}
		lastFailure = asProviderError(bingProviderID, err)
		if lastFailure.Class != ClassInvalidResponse && lastFailure.Class != ClassBotWall {
			// 网络/HTTP 层失败交给编排层按 transient 处理，不在这里叠加重试。
			return Response{}, lastFailure
		}
	}
	if lastFailure == nil {
		lastFailure = newProviderError(bingProviderID, ClassInvalidResponse, 0, "bing returned no results")
	}
	return Response{}, lastFailure
}

func (p *bingProvider) searchURL(query string) string {
	params := url.Values{}
	params.Set("q", query)
	if p.market != "" {
		params.Set("mkt", p.market)
	}
	// adlt 直接取字面 off/moderate/strict（§3.9.5 与 DDG 的 -1/0/1 映射不同）。
	params.Set("adlt", p.safeSearch)
	return bingSearchBaseURL + "?" + params.Encode()
}

func (p *bingProvider) attempt(ctx context.Context, target string) ([]Result, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, newProviderError(bingProviderID, ClassUnknown, 0, sanitizeMessage(target, err.Error()))
	}
	req.Header.Set("User-Agent", defaultSearchUserAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	req.Header.Set("Accept-Language", p.acceptLanguage())

	resp, err := doBackendRequest(ctx, bingProviderID, req)
	if err != nil {
		return nil, err
	}
	if len(resp.Body) <= bingEmptyBodyBytes {
		return nil, newProviderError(bingProviderID, ClassInvalidResponse, resp.Status, "bing returned an empty page")
	}
	if bingChallengeRe.MatchString(strings.ToLower(string(resp.Body[:min(len(resp.Body), 4000)]))) {
		return nil, newProviderError(bingProviderID, ClassBotWall, resp.Status, "bing served an anti-bot challenge page")
	}
	results := parseBingResults(resp.Body)
	if len(results) == 0 {
		return nil, newProviderError(bingProviderID, ClassInvalidResponse, resp.Status, "bing returned no parsable results")
	}
	if !bingResultsRelevant(queryFromTarget(target), results) {
		// Bing 在无结果时返回无关缓存 SERP：必须判 0 结果触发回退（§3.9.1）。
		return nil, newProviderError(bingProviderID, ClassInvalidResponse, resp.Status, "bing results unrelated to query")
	}
	return results, nil
}

func (p *bingProvider) acceptLanguage() string {
	if p.market != "" {
		if parts := strings.Split(p.market, "-"); len(parts) >= 1 && parts[0] != "" {
			lower := strings.ToLower(parts[0])
			return lower + "," + p.languageOrDefault() + ";q=0.8,en;q=0.6"
		}
	}
	return p.languageOrDefault() + ",en;q=0.8"
}

func (p *bingProvider) languageOrDefault() string {
	language := strings.TrimSpace(p.language)
	if language == "" {
		return "zh-CN"
	}
	return language
}

func queryFromTarget(target string) string {
	parsed, err := url.Parse(target)
	if err != nil {
		return ""
	}
	return parsed.Query().Get("q")
}

// parseBingResults 解析 li.b_algo：取首个 https 链接、h2 标题与 p 摘要。
func parseBingResults(body []byte) []Result {
	document, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return nil
	}
	var results []Result
	var visit func(*html.Node)
	visit = func(node *html.Node) {
		if node.Type == html.ElementNode && node.Data == "li" && hasClass(node, "b_algo") {
			if result, ok := extractBingAlgo(node); ok {
				results = append(results, result)
			}
			return
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			visit(child)
		}
	}
	visit(document)
	return results
}

func extractBingAlgo(node *html.Node) (Result, bool) {
	var link, title, snippet string
	var walk func(*html.Node)
	walk = func(current *html.Node) {
		if current.Type == html.ElementNode {
			if current.Data == "a" && link == "" {
				if href := attribute(current, "href"); isHTTPURL(href) {
					link = href
					title = strings.TrimSpace(textOf(current))
				}
			}
			if current.Data == "h2" && title == "" {
				if anchor := current.FirstChild; anchor != nil {
					if nested := firstAnchorWithHref(anchor); nested != "" {
						link = nested
					}
				}
				title = strings.TrimSpace(textOf(current))
			}
			if current.Data == "p" && snippet == "" {
				snippet = strings.TrimSpace(textOf(current))
			}
		}
		for child := current.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(node)
	if link == "" {
		return Result{}, false
	}
	return Result{Title: title, URL: link, Snippet: snippet}, true
}

func firstAnchorWithHref(node *html.Node) string {
	if node == nil {
		return ""
	}
	if node.Type == html.ElementNode && node.Data == "a" {
		if href := attribute(node, "href"); isHTTPURL(href) {
			return href
		}
	}
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		if found := firstAnchorWithHref(child); found != "" {
			return found
		}
	}
	return ""
}

func isHTTPURL(value string) bool {
	trimmed := strings.TrimSpace(value)
	return strings.HasPrefix(trimmed, "http://") || strings.HasPrefix(trimmed, "https://")
}

func hasClass(node *html.Node, want string) bool {
	for _, attr := range node.Attr {
		if attr.Key != "class" {
			continue
		}
		for _, token := range strings.Fields(attr.Val) {
			if token == want {
				return true
			}
		}
	}
	return false
}

func attribute(node *html.Node, key string) string {
	for _, attr := range node.Attr {
		if attr.Key == key {
			return attr.Val
		}
	}
	return ""
}

func textOf(node *html.Node) string {
	var builder strings.Builder
	var walk func(*html.Node)
	walk = func(current *html.Node) {
		if current.Type == html.TextNode {
			builder.WriteString(current.Data)
		}
		for child := current.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(node)
	return strings.Join(strings.Fields(builder.String()), " ")
}

// ---------------------------------------------------------------------------
// 查询相关性校验（移植 dsh：无重叠判 0 结果）
// ---------------------------------------------------------------------------

var (
	latinTokenRe = regexp.MustCompile(`[a-z0-9]{2,}`)
	cjkRe        = regexp.MustCompile(`[\p{Han}\p{Hiragana}\p{Katakana}\p{Hangul}]`)
)

// queryTokens 生成匹配用的 token 集合：拉丁/数字取长度 >=2 的词，CJK 取单字与
// 相邻二元组（中文没有空格分词，单字过宽、二元组更准，两者都保留取其一命中）。
func queryTokens(query string) []string {
	lowered := strings.ToLower(strings.TrimSpace(query))
	if lowered == "" {
		return nil
	}
	seen := map[string]bool{}
	tokens := make([]string, 0, 8)
	for _, token := range latinTokenRe.FindAllString(lowered, -1) {
		if !seen[token] {
			seen[token] = true
			tokens = append(tokens, token)
		}
	}
	runes := []rune(lowered)
	for i, r := range runes {
		if !cjkRe.MatchString(string(r)) {
			continue
		}
		single := string(r)
		if !seen[single+"#"] {
			seen[single+"#"] = true
			tokens = append(tokens, single)
		}
		if i+1 < len(runes) && cjkRe.MatchString(string(runes[i+1])) {
			pair := string(runes[i : i+2])
			if !seen["pair:"+pair] {
				seen["pair:"+pair] = true
				tokens = append(tokens, pair)
			}
		}
	}
	return tokens
}

// bingResultsRelevant 判断结果是否与查询相关：任一结果的标题/摘要/URL 命中任一
// 查询 token 即相关。全部不命中说明 Bing 给了缓存的无关 SERP。
func bingResultsRelevant(query string, results []Result) bool {
	tokens := queryTokens(query)
	if len(tokens) == 0 || len(results) == 0 {
		return len(results) > 0
	}
	for _, result := range results {
		haystack := strings.ToLower(result.Title + " " + result.Snippet + " " + result.URL)
		for _, token := range tokens {
			if strings.Contains(haystack, token) {
				return true
			}
		}
	}
	return false
}
