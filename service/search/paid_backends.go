// 付费后端（perplexity / deepseek_official / serpbase / serply / you / baidu /
// kimi / tinyfish / aliyun / zhihu_global / zhihu_site / zhipu / bocha / metaso /
// doubao）适配器。
// 移植来源：dsh-union-search v0.11.0, MIT（lib/index.js paid engines 区域）；
// perplexity 独立 Search API 与 tinyfish 匿名/带 Key 两档改按
// guotree/magpie-websearch v0.7.3（方案 M17 / §3.9.1）。
//
// 共性约束同 api_backends.go：一律走 doBackendRequest（拒绝重定向、1MB 上限、
// 失败分类），密钥只从环境变量读（credential_env 优先，规范名回退），
// 无 keyless 档的后端 key 为空按 auth 失败返回（编排层先行跳过，不会走到这里）。
package search

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
)

// 付费后端 base URL 变量（单测可替换为 httptest 地址）。
var (
	perplexitySearchBaseURL = "https://api.perplexity.ai/search"
	deepseekMessagesBaseURL = "https://api.deepseek.com/anthropic/v1/messages"
	serpbaseBaseURL         = "https://api.serpbase.dev/google/search"
	serplyBaseURL           = "https://api.serply.io/v1/search"
	youSearchBaseURL        = "https://ydc-index.io/v1/search"
	baiduSearchBaseURL      = "https://qianfan.baidubce.com/v2/ai_search/web_search"
	kimiDefaultBaseURL      = "https://api.moonshot.cn/v1"
	tinyfishRESTBaseURL     = "https://api.search.tinyfish.ai/"
	tinyfishMCPBaseURL      = "https://agent.tinyfish.ai/mcp"
	aliyunMCPBaseURL        = "https://dashscope.aliyuncs.com/api/v1/mcps/EnhancedSearch/mcp"
	zhihuMCPBaseURL         = "https://developer.zhihu.com/api/mcp/v1"
	zhipuSearchBaseURL      = "https://open.bigmodel.cn/api/paas/v4/web_search"
	bochaSearchBaseURL      = "https://api.bochaai.com/v1/web-search"
	metasoSearchBaseURL     = "https://metaso.cn/api/v1/search"
	doubaoSearchBaseURL     = "https://open.feedcoopapi.com/search_api/web_search"
)

// noCredentialFailure 是适配器被直接调用但缺 key 时的失败（编排层与引擎
// 测试在此之前已按"跳过"处理）。
func noCredentialFailure(id string, cfg ProviderConfig) *ProviderError {
	return newProviderError(id, ClassAuth, 0, CredentialEnvName(id, cfg)+" not configured")
}

// appendAPIPath 在 API 基址后追加固定接口路径；基址已以该路径结尾时不重复追加。
// 空基址回退默认值（方案 M17：base_url 只作 API 基址使用）。
func appendAPIPath(base, defaultBase, suffix string) string {
	resolved := strings.TrimSpace(base)
	if resolved == "" {
		resolved = defaultBase
	}
	resolved = strings.TrimRight(resolved, "/")
	if strings.HasSuffix(resolved, suffix) {
		return resolved
	}
	return resolved + suffix
}

// effectivePublishedAfter 返回时间过滤的起点时间：链层归一的 PublishedAfter
// 优先；直接调用（引擎测试/单测）时从 TimeRange 现算。
func effectivePublishedAfter(opt Options) time.Time {
	if !opt.PublishedAfter.IsZero() {
		return opt.PublishedAfter
	}
	filter, ok := parseTimeRange(opt.TimeRange)
	if !ok {
		return time.Time{}
	}
	if filter.Kind == timeKindAbsolute {
		return filter.Instant
	}
	if filter.Duration > 0 {
		return chainNow().Add(-filter.Duration)
	}
	if filter.Days > 0 {
		return chainNow().Add(-time.Duration(filter.Days) * 24 * time.Hour)
	}
	return time.Time{}
}

// fixedRecencyTier 返回固定档（day/week/month/year）：链层归一的 Recency 优先，
// 其次从原始 TimeRange 解析近似档。
func fixedRecencyTier(opt Options) string {
	if opt.Recency != "" {
		return opt.Recency
	}
	if filter, ok := parseTimeRange(opt.TimeRange); ok {
		return filter.Fixed
	}
	return ""
}

// ---------------------------------------------------------------------------
// perplexity（独立 Search API，M17）
// ---------------------------------------------------------------------------

const perplexityProviderID = "perplexity"

func init() {
	RegisterProvider(perplexityProviderID, newPerplexityProvider)
}

type perplexityProvider struct {
	cfg     ProviderConfig
	timeout time.Duration
}

func newPerplexityProvider(cfg ProviderConfig) (Provider, error) {
	timeout := cfg.Timeout
	if timeout <= 0 || timeout > 25*time.Second {
		timeout = 25 * time.Second
	}
	return &perplexityProvider{cfg: cfg, timeout: timeout}, nil
}

func (p *perplexityProvider) Name() string { return perplexityProviderID }

type perplexityResponse struct {
	Results []struct {
		Title       string `json:"title"`
		URL         string `json:"url"`
		Snippet     string `json:"snippet"`
		Date        string `json:"date"`
		LastUpdated string `json:"last_updated"`
	} `json:"results"`
}

func (p *perplexityProvider) Search(ctx context.Context, query string, opt Options) (Response, error) {
	apiKey := lookupCredential(perplexityProviderID, p.cfg)
	if apiKey == "" {
		return Response{}, noCredentialFailure(perplexityProviderID, p.cfg)
	}
	maxResults := opt.MaxResults
	if maxResults <= 0 {
		maxResults = 10
	}
	payload := map[string]any{
		"query":       query,
		"max_results": maxResults,
		"search_type": "web",
	}
	// search_recency_filter：固定档 + 原始值 hour（验收 39）；其余忽略。
	recency := strings.ToLower(strings.TrimSpace(opt.TimeRange))
	if recency == "hour" {
		payload["search_recency_filter"] = "hour"
	} else if tier := fixedRecencyTier(opt); tier != "" {
		payload["search_recency_filter"] = tier
	}
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	headers := map[string]string{
		"Authorization": "Bearer " + apiKey,
		"Content-Type":  "application/json",
		"Accept":        "application/json",
	}
	return doJSONBackend(ctx, perplexityProviderID, perplexitySearchBaseURL, payload, headers, func(resp backendResponse) (Response, error) {
		// HTTP 200 但正文含 truthy error 视为业务错误（Magpie 语义）。
		var probe map[string]any
		if err := common.Unmarshal(resp.Body, &probe); err != nil {
			return Response{}, newProviderError(perplexityProviderID, ClassInvalidResponse, resp.Status,
				sanitizeMessage(perplexitySearchBaseURL, err.Error()))
		}
		if errVal, ok := probe["error"]; ok && truthyJSON(probe, "error") {
			message := fmt.Sprintf("perplexity api error: %v", errVal)
			return Response{}, newProviderError(perplexityProviderID, ClassUnknown, resp.Status,
				truncateRunes(sanitizeMessage(perplexitySearchBaseURL, message), 200))
		}
		var parsed perplexityResponse
		if err := common.Unmarshal(resp.Body, &parsed); err != nil {
			return Response{}, newProviderError(perplexityProviderID, ClassInvalidResponse, resp.Status,
				sanitizeMessage(perplexitySearchBaseURL, err.Error()))
		}
		results := make([]Result, 0, len(parsed.Results))
		for _, r := range parsed.Results {
			if r.URL == "" {
				continue
			}
			date := strings.TrimSpace(r.Date)
			if date == "" {
				date = strings.TrimSpace(r.LastUpdated)
			}
			item := Result{Title: r.Title, URL: r.URL, Snippet: truncateRunes(r.Snippet, 300), Date: date}
			results = append(results, sanitizeResultTexts(item))
		}
		return Response{Provider: perplexityProviderID, Results: dedupeResults(results, maxResults)}, nil
	})
}

// truthyJSON 报告 JSON 对象里 key 是否为 truthy（非空字符串/非零值/非 null/false）。
func truthyJSON(obj map[string]any, key string) bool {
	value, ok := obj[key]
	if !ok || value == nil {
		return false
	}
	switch v := value.(type) {
	case bool:
		return v
	case string:
		return strings.TrimSpace(v) != ""
	default:
		return true
	}
}

// ---------------------------------------------------------------------------
// deepseek_official（Anthropic 兼容 messages + web_search 工具）
// ---------------------------------------------------------------------------

const deepseekOfficialProviderID = "deepseek_official"

func init() {
	RegisterProvider(deepseekOfficialProviderID, newDeepseekOfficialProvider)
}

type deepseekOfficialProvider struct {
	cfg     ProviderConfig
	timeout time.Duration
}

func newDeepseekOfficialProvider(cfg ProviderConfig) (Provider, error) {
	timeout := cfg.Timeout
	if timeout <= 0 || timeout > 20*time.Second {
		timeout = 20 * time.Second
	}
	return &deepseekOfficialProvider{cfg: cfg, timeout: timeout}, nil
}

func (p *deepseekOfficialProvider) Name() string { return deepseekOfficialProviderID }

type deepseekMessagesResponse struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
		// text 块的引用（web_search_result_location）
		Citations []struct {
			URL       string `json:"url"`
			CitedText string `json:"cited_text"`
			Title     string `json:"title"`
		} `json:"citations"`
		// web_search_tool_result 块
		Content []struct {
			Type    string `json:"type"`
			URL     string `json:"url"`
			Title   string `json:"title"`
			PageAge string `json:"page_age"`
		} `json:"content"`
	} `json:"content"`
}

func (p *deepseekOfficialProvider) Search(ctx context.Context, query string, opt Options) (Response, error) {
	apiKey := lookupCredential(deepseekOfficialProviderID, p.cfg)
	if apiKey == "" {
		return Response{}, noCredentialFailure(deepseekOfficialProviderID, p.cfg)
	}
	payload := map[string]any{
		"model":      "deepseek-v4-flash",
		"max_tokens": 4096,
		"messages": []map[string]any{{
			"role": "user",
			"content": []map[string]any{{
				"type": "text",
				"text": "Perform a web search for the query: " + query,
			}},
		}},
		"tools": []map[string]any{{
			"type":     "web_search_20250305",
			"name":     "web_search",
			"max_uses": 1,
		}},
	}
	headers := map[string]string{
		"x-api-key":         apiKey,
		"Authorization":     "Bearer " + apiKey,
		"anthropic-version": "2023-06-01",
		"Content-Type":      "application/json",
		"Accept":            "application/json",
	}
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	return doJSONBackend(ctx, deepseekOfficialProviderID, deepseekMessagesBaseURL, payload, headers, func(resp backendResponse) (Response, error) {
		var parsed deepseekMessagesResponse
		if err := common.Unmarshal(resp.Body, &parsed); err != nil {
			return Response{}, newProviderError(deepseekOfficialProviderID, ClassInvalidResponse, resp.Status,
				sanitizeMessage(deepseekMessagesBaseURL, err.Error()))
		}
		snippets := map[string]string{}
		for _, block := range parsed.Content {
			if block.Type != "text" {
				continue
			}
			for _, cite := range block.Citations {
				if cite.URL != "" && cite.CitedText != "" {
					if _, exists := snippets[cite.URL]; !exists {
						snippets[cite.URL] = cite.CitedText
					}
				}
			}
		}
		var results []Result
		for _, block := range parsed.Content {
			if block.Type != "web_search_tool_result" {
				continue
			}
			for _, item := range block.Content {
				if item.Type != "web_search_result" || item.URL == "" {
					continue
				}
				result := Result{
					Title:   item.Title,
					URL:     item.URL,
					Snippet: truncateRunes(snippets[item.URL], 300),
					Date:    item.PageAge,
				}
				results = append(results, sanitizeResultTexts(result))
			}
		}
		return Response{Provider: deepseekOfficialProviderID, Results: dedupeResults(results, opt.MaxResults)}, nil
	})
}

// ---------------------------------------------------------------------------
// serpbase（Google SERP API：HTTP 200 + 业务 status 字段）
// ---------------------------------------------------------------------------

const serpbaseProviderID = "serpbase"

func init() {
	RegisterProvider(serpbaseProviderID, newSerpbaseProvider)
}

type serpbaseProvider struct {
	cfg     ProviderConfig
	timeout time.Duration
}

func newSerpbaseProvider(cfg ProviderConfig) (Provider, error) {
	timeout := cfg.Timeout
	if timeout <= 0 || timeout > 15*time.Second {
		timeout = 15 * time.Second
	}
	return &serpbaseProvider{cfg: cfg, timeout: timeout}, nil
}

func (p *serpbaseProvider) Name() string { return serpbaseProviderID }

// googleLocale 是 Google hl/gl 本地化映射（serpbase 与 serply 共用）。
var googleLocale = map[string]struct{ hl, gl string }{
	"zh": {hl: "zh-CN", gl: "cn"},
	"en": {hl: "en", gl: "us"},
	"ru": {hl: "ru", gl: "ru"},
	"ja": {hl: "ja", gl: "jp"},
	"de": {hl: "de", gl: "de"},
	"fr": {hl: "fr", gl: "fr"},
	"es": {hl: "es", gl: "es"},
	"ko": {hl: "ko", gl: "kr"},
}

func googleLocaleFor(language string) struct{ hl, gl string } {
	normalized := strings.ToLower(strings.TrimSpace(language))
	if locale, ok := googleLocale[normalized]; ok {
		return locale
	}
	return googleLocale["en"]
}

type serpbaseResponse struct {
	Status  int    `json:"status"`
	Error   string `json:"error"`
	Organic []struct {
		Link        string `json:"link"`
		Title       string `json:"title"`
		Snippet     string `json:"snippet"`
		PublishedAt string `json:"published_at"`
		Date        string `json:"date"`
	} `json:"organic"`
}

func (p *serpbaseProvider) Search(ctx context.Context, query string, opt Options) (Response, error) {
	apiKey := lookupCredential(serpbaseProviderID, p.cfg)
	if apiKey == "" {
		return Response{}, noCredentialFailure(serpbaseProviderID, p.cfg)
	}
	locale := googleLocaleFor(p.cfg.Language)
	payload := map[string]any{"q": query, "hl": locale.hl, "gl": locale.gl, "page": 1}
	headers := map[string]string{
		"X-API-Key":    apiKey,
		"Content-Type": "application/json",
		"Accept":       "application/json",
	}
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	return doJSONBackend(ctx, serpbaseProviderID, serpbaseBaseURL, payload, headers, func(resp backendResponse) (Response, error) {
		var parsed serpbaseResponse
		if err := common.Unmarshal(resp.Body, &parsed); err != nil {
			return Response{}, newProviderError(serpbaseProviderID, ClassInvalidResponse, resp.Status,
				sanitizeMessage(serpbaseBaseURL, err.Error()))
		}
		if parsed.Status != 0 {
			class := ClassInvalidResponse
			if parsed.Status == 1001 {
				class = ClassAuth
			}
			message := fmt.Sprintf("serpbase status %d: %.200s", parsed.Status, parsed.Error)
			failure := newProviderError(serpbaseProviderID, class, resp.Status,
				sanitizeMessage(serpbaseBaseURL, message))
			return Response{}, failure
		}
		results := make([]Result, 0, len(parsed.Organic))
		for _, r := range parsed.Organic {
			if r.Link == "" {
				continue
			}
			date := r.PublishedAt
			if date == "" {
				date = r.Date
			}
			item := Result{Title: r.Title, URL: r.Link, Snippet: truncateRunes(r.Snippet, 300), Date: date}
			results = append(results, sanitizeResultTexts(item))
		}
		return Response{Provider: serpbaseProviderID, Results: dedupeResults(results, opt.MaxResults)}, nil
	})
}

// ---------------------------------------------------------------------------
// serply（Google SERP API：GET + X-Api-Key，num 上限 10）
// ---------------------------------------------------------------------------

const serplyProviderID = "serply"

func init() {
	RegisterProvider(serplyProviderID, newSerplyProvider)
}

type serplyProvider struct {
	cfg     ProviderConfig
	timeout time.Duration
}

func newSerplyProvider(cfg ProviderConfig) (Provider, error) {
	timeout := cfg.Timeout
	if timeout <= 0 || timeout > 15*time.Second {
		timeout = 15 * time.Second
	}
	return &serplyProvider{cfg: cfg, timeout: timeout}, nil
}

func (p *serplyProvider) Name() string { return serplyProviderID }

type serplyResponse struct {
	Results []struct {
		Link        string `json:"link"`
		Title       string `json:"title"`
		Description string `json:"description"`
	} `json:"results"`
}

func (p *serplyProvider) Search(ctx context.Context, query string, opt Options) (Response, error) {
	apiKey := lookupCredential(serplyProviderID, p.cfg)
	if apiKey == "" {
		return Response{}, noCredentialFailure(serplyProviderID, p.cfg)
	}
	maxResults := opt.MaxResults
	if maxResults < 1 {
		maxResults = 10
	}
	if maxResults > 10 {
		maxResults = 10
	}
	locale := googleLocaleFor(p.cfg.Language)
	values := url.Values{}
	values.Set("q", query)
	values.Set("num", itoaMd(maxResults))
	values.Set("hl", locale.hl)
	values.Set("gl", locale.gl)
	separator := "?"
	if strings.Contains(serplyBaseURL, "?") {
		separator = "&"
	}
	endpoint := serplyBaseURL + separator + values.Encode()
	headers := map[string]string{
		"X-Api-Key": apiKey,
		"Accept":    "application/json",
	}
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	resp, err := doBackendGET(ctx, serplyProviderID, endpoint, headers)
	if err != nil {
		return Response{}, err
	}
	var parsed serplyResponse
	if err := common.Unmarshal(resp.Body, &parsed); err != nil {
		return Response{}, newProviderError(serplyProviderID, ClassInvalidResponse, resp.Status,
			sanitizeMessage(serplyBaseURL, err.Error()))
	}
	results := make([]Result, 0, len(parsed.Results))
	for _, r := range parsed.Results {
		if r.Link == "" {
			continue
		}
		item := Result{Title: r.Title, URL: r.Link, Snippet: truncateRunes(r.Description, 300)}
		results = append(results, sanitizeResultTexts(item))
	}
	return Response{Provider: serplyProviderID, Results: dedupeResults(results, maxResults)}, nil
}

// ---------------------------------------------------------------------------
// you（You.com Search API：GET + X-API-Key，count 上限 20）
// ---------------------------------------------------------------------------

const youProviderID = "you"

func init() {
	RegisterProvider(youProviderID, newYouProvider)
}

type youProvider struct {
	cfg     ProviderConfig
	timeout time.Duration
}

func newYouProvider(cfg ProviderConfig) (Provider, error) {
	timeout := cfg.Timeout
	if timeout <= 0 || timeout > 15*time.Second {
		timeout = 15 * time.Second
	}
	return &youProvider{cfg: cfg, timeout: timeout}, nil
}

func (p *youProvider) Name() string { return youProviderID }

type youResponse struct {
	Results struct {
		Web []struct {
			URL         string   `json:"url"`
			Title       string   `json:"title"`
			Snippets    []string `json:"snippets"`
			Description string   `json:"description"`
		} `json:"web"`
	} `json:"results"`
}

func (p *youProvider) Search(ctx context.Context, query string, opt Options) (Response, error) {
	apiKey := lookupCredential(youProviderID, p.cfg)
	if apiKey == "" {
		return Response{}, noCredentialFailure(youProviderID, p.cfg)
	}
	maxResults := opt.MaxResults
	if maxResults < 1 {
		maxResults = 10
	}
	if maxResults > 20 {
		maxResults = 20
	}
	values := url.Values{}
	values.Set("query", query)
	values.Set("count", itoaMd(maxResults))
	separator := "?"
	if strings.Contains(youSearchBaseURL, "?") {
		separator = "&"
	}
	endpoint := youSearchBaseURL + separator + values.Encode()
	headers := map[string]string{
		"X-API-Key": apiKey,
		"Accept":    "application/json",
	}
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	resp, err := doBackendGET(ctx, youProviderID, endpoint, headers)
	if err != nil {
		return Response{}, err
	}
	var parsed youResponse
	if err := common.Unmarshal(resp.Body, &parsed); err != nil {
		return Response{}, newProviderError(youProviderID, ClassInvalidResponse, resp.Status,
			sanitizeMessage(youSearchBaseURL, err.Error()))
	}
	results := make([]Result, 0, len(parsed.Results.Web))
	for _, r := range parsed.Results.Web {
		if r.URL == "" {
			continue
		}
		snippet := r.Description
		if len(r.Snippets) > 0 {
			var parts []string
			for _, s := range r.Snippets {
				if strings.TrimSpace(s) != "" {
					parts = append(parts, s)
				}
			}
			if len(parts) > 0 {
				snippet = strings.Join(parts, " ")
			}
		}
		item := Result{Title: r.Title, URL: r.URL, Snippet: truncateRunes(snippet, 300)}
		results = append(results, sanitizeResultTexts(item))
	}
	return Response{Provider: youProviderID, Results: dedupeResults(results, maxResults)}, nil
}

// ---------------------------------------------------------------------------
// baidu（千帆 AI 搜索 v2：POST + Bearer + X-Appbuilder-From）
// ---------------------------------------------------------------------------

const baiduProviderID = "baidu"

func init() {
	RegisterProvider(baiduProviderID, newBaiduProvider)
}

type baiduProvider struct {
	cfg     ProviderConfig
	timeout time.Duration
}

func newBaiduProvider(cfg ProviderConfig) (Provider, error) {
	timeout := cfg.Timeout
	if timeout <= 0 || timeout > 15*time.Second {
		timeout = 15 * time.Second
	}
	return &baiduProvider{cfg: cfg, timeout: timeout}, nil
}

func (p *baiduProvider) Name() string { return baiduProviderID }

type baiduResponse struct {
	Code       int    `json:"code"`
	Message    string `json:"message"`
	References []struct {
		URL     string `json:"url"`
		Title   string `json:"title"`
		Content string `json:"content"`
		Date    string `json:"date"`
	} `json:"references"`
}

func (p *baiduProvider) Search(ctx context.Context, query string, opt Options) (Response, error) {
	apiKey := lookupCredential(baiduProviderID, p.cfg)
	if apiKey == "" {
		return Response{}, noCredentialFailure(baiduProviderID, p.cfg)
	}
	count := opt.MaxResults
	if count < 1 {
		count = 10
	}
	if count > 50 {
		count = 50
	}
	payload := map[string]any{
		"messages":             []map[string]any{{"content": query, "role": "user"}},
		"search_source":        "baidu_search_v2",
		"resource_type_filter": []map[string]any{{"type": "web", "top_k": count}},
	}
	// 精确时间过滤：page_time {gte, lt}，lt 是明天（含今日）。
	if after := effectivePublishedAfter(opt); !after.IsZero() {
		end := chainNow().Add(24 * time.Hour).UTC().Format("2006-01-02")
		payload["search_filter"] = map[string]any{
			"range": map[string]any{
				"page_time": map[string]any{"gte": after.UTC().Format("2006-01-02"), "lt": end},
			},
		}
	}
	headers := map[string]string{
		"Content-Type":      "application/json",
		"Authorization":     "Bearer " + apiKey,
		"X-Appbuilder-From": "openclaw",
	}
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	return doJSONBackend(ctx, baiduProviderID, baiduSearchBaseURL, payload, headers, func(resp backendResponse) (Response, error) {
		var parsed baiduResponse
		if err := common.Unmarshal(resp.Body, &parsed); err != nil {
			return Response{}, newProviderError(baiduProviderID, ClassInvalidResponse, resp.Status,
				sanitizeMessage(baiduSearchBaseURL, err.Error()))
		}
		if parsed.Code != 0 {
			message := fmt.Sprintf("baidu code %d: %.200s", parsed.Code, parsed.Message)
			return Response{}, newProviderError(baiduProviderID, ClassInvalidResponse, resp.Status,
				sanitizeMessage(baiduSearchBaseURL, message))
		}
		results := make([]Result, 0, len(parsed.References))
		for _, r := range parsed.References {
			if r.URL == "" {
				continue
			}
			item := Result{Title: r.Title, URL: r.URL, Snippet: truncateRunes(r.Content, 300), Date: r.Date}
			results = append(results, sanitizeResultTexts(item))
		}
		return Response{Provider: baiduProviderID, Results: dedupeResults(results, opt.MaxResults)}, nil
	})
}

// ---------------------------------------------------------------------------
// kimi（Moonshot 联网搜索 basic：POST {base_url}/tools/search，base_url 可配
// 国际站 https://api.moonshot.ai/v1）
// ---------------------------------------------------------------------------

const kimiProviderID = "kimi"

func init() {
	RegisterProvider(kimiProviderID, newKimiProvider)
}

type kimiProvider struct {
	cfg     ProviderConfig
	timeout time.Duration
}

func newKimiProvider(cfg ProviderConfig) (Provider, error) {
	timeout := cfg.Timeout
	if timeout <= 0 || timeout > 35*time.Second {
		timeout = 35 * time.Second
	}
	return &kimiProvider{cfg: cfg, timeout: timeout}, nil
}

func (p *kimiProvider) Name() string { return kimiProviderID }

type kimiResponse struct {
	SearchResults []struct {
		URL     string `json:"url"`
		Title   string `json:"title"`
		Snippet string `json:"snippet"`
		Chunks  []struct {
			Text string `json:"text"`
		} `json:"chunks"`
		PublishDate string `json:"publish_date"`
	} `json:"search_results"`
}

func (p *kimiProvider) Search(ctx context.Context, query string, opt Options) (Response, error) {
	apiKey := lookupCredential(kimiProviderID, p.cfg)
	if apiKey == "" {
		return Response{}, noCredentialFailure(kimiProviderID, p.cfg)
	}
	limit := opt.MaxResults
	if limit < 1 {
		limit = 5
	}
	if limit > 20 {
		limit = 20
	}
	endpoint := appendAPIPath(p.cfg.BaseURL, kimiDefaultBaseURL, "/tools/search")
	payload := map[string]any{
		"text_query":      query,
		"limit":           limit,
		"timeout_seconds": 30,
	}
	headers := map[string]string{
		"Content-Type":  "application/json",
		"Authorization": "Bearer " + apiKey,
	}
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	return doJSONBackend(ctx, kimiProviderID, endpoint, payload, headers, func(resp backendResponse) (Response, error) {
		var parsed kimiResponse
		if err := common.Unmarshal(resp.Body, &parsed); err != nil {
			return Response{}, newProviderError(kimiProviderID, ClassInvalidResponse, resp.Status,
				sanitizeMessage(endpoint, err.Error()))
		}
		results := make([]Result, 0, len(parsed.SearchResults))
		for _, r := range parsed.SearchResults {
			if r.URL == "" {
				continue
			}
			snippet := ""
			if len(r.Chunks) > 0 {
				var parts []string
				for _, chunk := range r.Chunks {
					if strings.TrimSpace(chunk.Text) != "" {
						parts = append(parts, chunk.Text)
					}
				}
				snippet = strings.Join(parts, " ")
			}
			if snippet == "" {
				snippet = r.Snippet
			}
			item := Result{Title: r.Title, URL: r.URL, Snippet: truncateRunes(snippet, 300), Date: r.PublishDate}
			results = append(results, sanitizeResultTexts(item))
		}
		return Response{Provider: kimiProviderID, Results: dedupeResults(results, opt.MaxResults)}, nil
	})
}

// ---------------------------------------------------------------------------
// tinyfish（无 key 匿名 MCP / 有 key REST GET；上游不支持条数，本地截断）
// ---------------------------------------------------------------------------

const tinyfishProviderID = "tinyfish"

func init() {
	RegisterProvider(tinyfishProviderID, newTinyfishProvider)
}

type tinyfishProvider struct {
	cfg     ProviderConfig
	timeout time.Duration
}

func newTinyfishProvider(cfg ProviderConfig) (Provider, error) {
	timeout := cfg.Timeout
	if timeout <= 0 || timeout > 20*time.Second {
		timeout = 20 * time.Second
	}
	return &tinyfishProvider{cfg: cfg, timeout: timeout}, nil
}

func (p *tinyfishProvider) Name() string { return tinyfishProviderID }

type tinyfishItem struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet"`
	Text    string `json:"text"`
	Date    string `json:"date"`
}

type tinyfishResponse struct {
	Results []tinyfishItem `json:"results"`
}

func tinyfishResultsFrom(items []tinyfishItem, maxResults int) []Result {
	results := make([]Result, 0, len(items))
	for _, r := range items {
		if r.URL == "" {
			continue
		}
		snippet := r.Snippet
		if snippet == "" {
			snippet = r.Text
		}
		item := Result{Title: r.Title, URL: r.URL, Snippet: truncateRunes(snippet, 300), Date: r.Date}
		results = append(results, sanitizeResultTexts(item))
	}
	return dedupeResults(results, maxResults)
}

// parseTinyfishPayload 解析 tinyfish 响应正文（REST 顶层或 MCP content 文本块
// 内的 JSON）：必须有 results 数组（缺失视为结构不符）。
func parseTinyfishPayload(raw []byte) ([]tinyfishItem, bool) {
	var parsed tinyfishResponse
	if err := common.Unmarshal(raw, &parsed); err != nil {
		return nil, false
	}
	if parsed.Results == nil {
		return nil, false
	}
	return parsed.Results, true
}

func (p *tinyfishProvider) Search(ctx context.Context, query string, opt Options) (Response, error) {
	apiKey := lookupCredential(tinyfishProviderID, p.cfg)
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	if apiKey == "" {
		return p.searchMCP(ctx, query, opt)
	}
	// 配置了 key 必须走 REST；失败按失败分类处理，不静默降级匿名（§3.9.4）。
	return p.searchREST(ctx, query, opt, apiKey)
}

func (p *tinyfishProvider) searchREST(ctx context.Context, query string, opt Options, apiKey string) (Response, error) {
	parsedURL, err := url.Parse(tinyfishRESTBaseURL)
	if err != nil {
		return Response{}, newProviderError(tinyfishProviderID, ClassUnknown, 0,
			sanitizeMessage(tinyfishRESTBaseURL, err.Error()))
	}
	values := parsedURL.Query()
	values.Set("query", query)
	parsedURL.RawQuery = values.Encode()
	headers := map[string]string{
		"X-API-Key": apiKey,
		"Accept":    "application/json",
	}
	resp, err := doBackendGET(ctx, tinyfishProviderID, parsedURL.String(), headers)
	if err != nil {
		return Response{}, err
	}
	items, ok := parseTinyfishPayload(resp.Body)
	if !ok {
		return Response{}, newProviderError(tinyfishProviderID, ClassInvalidResponse, resp.Status,
			"tinyfish response does not contain a results array")
	}
	return Response{Provider: tinyfishProviderID, Results: tinyfishResultsFrom(items, opt.MaxResults)}, nil
}

func (p *tinyfishProvider) searchMCP(ctx context.Context, query string, opt Options) (Response, error) {
	result, err := callMCPToolWithHeaders(ctx, tinyfishProviderID, tinyfishMCPBaseURL, "search",
		map[string]any{"query": query},
		map[string]string{"X-TinyFish-Access-Mode": "keyless"})
	if err != nil {
		return Response{}, err
	}
	if result.IsError {
		return Response{}, newProviderError(tinyfishProviderID, ClassInvalidResponse, 0,
			truncateRunes(sanitizeMessage(tinyfishMCPBaseURL, mcpTextBlocks(result)), 200))
	}
	// structuredContent 优先，其次 text 块（允许非 JSON 文本块穿插）。
	if len(result.StructuredContent) > 0 {
		if items, ok := parseTinyfishPayload(result.StructuredContent); ok {
			return Response{Provider: tinyfishProviderID, Results: tinyfishResultsFrom(items, opt.MaxResults)}, nil
		}
	}
	for _, block := range result.Content {
		if block.Type != "text" {
			continue
		}
		if items, ok := parseTinyfishPayload([]byte(block.Text)); ok {
			return Response{Provider: tinyfishProviderID, Results: tinyfishResultsFrom(items, opt.MaxResults)}, nil
		}
	}
	return Response{}, newProviderError(tinyfishProviderID, ClassInvalidResponse, 0,
		"tinyfish MCP result does not contain a results array")
}

// ---------------------------------------------------------------------------
// aliyun（百炼 EnhancedSearch MCP search_pro）
// ---------------------------------------------------------------------------

const aliyunProviderID = "aliyun"

func init() {
	RegisterProvider(aliyunProviderID, newAliyunProvider)
}

type aliyunProvider struct {
	cfg     ProviderConfig
	timeout time.Duration
}

func newAliyunProvider(cfg ProviderConfig) (Provider, error) {
	timeout := cfg.Timeout
	if timeout <= 0 || timeout > 35*time.Second {
		timeout = 35 * time.Second
	}
	return &aliyunProvider{cfg: cfg, timeout: timeout}, nil
}

func (p *aliyunProvider) Name() string { return aliyunProviderID }

type aliyunPages struct {
	Pages []struct {
		URL         string `json:"url"`
		Title       string `json:"title"`
		Snippet     string `json:"snippet"`
		PublishedAt string `json:"published_at"`
	} `json:"pages"`
}

// aliyunNormalizeQuery：最短 2（不足补空格）、最长 500（dsh 同款）。
func aliyunNormalizeQuery(query string) string {
	trimmed := strings.TrimSpace(query)
	runes := []rune(trimmed)
	if len(runes) < 2 {
		return trimmed + " "
	}
	if len(runes) > 500 {
		return string(runes[:500])
	}
	return trimmed
}

func (p *aliyunProvider) Search(ctx context.Context, query string, opt Options) (Response, error) {
	apiKey := lookupCredential(aliyunProviderID, p.cfg)
	if apiKey == "" {
		return Response{}, noCredentialFailure(aliyunProviderID, p.cfg)
	}
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	result, err := callMCPToolWithHeaders(ctx, aliyunProviderID, aliyunMCPBaseURL, "search_pro",
		map[string]any{"query": aliyunNormalizeQuery(query)},
		map[string]string{"Authorization": "Bearer " + apiKey})
	if err != nil {
		return Response{}, err
	}
	if result.IsError {
		return Response{}, newProviderError(aliyunProviderID, ClassInvalidResponse, 0,
			truncateRunes(sanitizeMessage(aliyunMCPBaseURL, mcpTextBlocks(result)), 200))
	}
	text := ""
	for _, block := range result.Content {
		if block.Type == "text" && strings.TrimSpace(block.Text) != "" {
			text = block.Text
			break
		}
	}
	if text == "" {
		return Response{Provider: aliyunProviderID}, nil
	}
	var inner aliyunPages
	if err := common.UnmarshalJsonStr(text, &inner); err != nil {
		return Response{}, newProviderError(aliyunProviderID, ClassInvalidResponse, 0,
			truncateRunes(sanitizeMessage(aliyunMCPBaseURL, err.Error()), 200))
	}
	results := make([]Result, 0, len(inner.Pages))
	for _, page := range inner.Pages {
		if page.URL == "" {
			continue
		}
		item := Result{Title: page.Title, URL: page.URL, Snippet: truncateRunes(page.Snippet, 300), Date: page.PublishedAt}
		results = append(results, sanitizeResultTexts(item))
	}
	return Response{Provider: aliyunProviderID, Results: dedupeResults(results, opt.MaxResults)}, nil
}

// ---------------------------------------------------------------------------
// zhihu_global / zhihu_site（知乎开放平台 MCP：global_search / zhihu_search）
// ---------------------------------------------------------------------------

const (
	zhihuGlobalProviderID = "zhihu_global"
	zhihuSiteProviderID   = "zhihu_site"
)

func init() {
	RegisterProvider(zhihuGlobalProviderID, newZhihuProvider(zhihuGlobalProviderID))
	RegisterProvider(zhihuSiteProviderID, newZhihuProvider(zhihuSiteProviderID))
}

type zhihuProvider struct {
	id      string
	cfg     ProviderConfig
	timeout time.Duration
}

func newZhihuProvider(id string) ProviderFactory {
	return func(cfg ProviderConfig) (Provider, error) {
		timeout := cfg.Timeout
		if timeout <= 0 || timeout > 20*time.Second {
			timeout = 20 * time.Second
		}
		return &zhihuProvider{id: id, cfg: cfg, timeout: timeout}, nil
	}
}

func (p *zhihuProvider) Name() string { return p.id }

type zhihuPayload struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    struct {
		Items []struct {
			URL        string  `json:"url"`
			Title      string  `json:"title"`
			Summary    string  `json:"summary"`
			EditTime   float64 `json:"edit_time"`
			AuthorName string  `json:"author_name"`
		} `json:"items"`
	} `json:"data"`
}

func (p *zhihuProvider) Search(ctx context.Context, query string, opt Options) (Response, error) {
	apiKey := lookupCredential(p.id, p.cfg)
	if apiKey == "" {
		return Response{}, noCredentialFailure(p.id, p.cfg)
	}
	count := opt.MaxResults
	if count < 1 {
		count = 10
	}
	if count > 20 {
		count = 20
	}
	args := map[string]any{
		"query": truncateRunes(query, 100),
		"count": count,
	}
	tool := "zhihu_search"
	if p.id == zhihuGlobalProviderID {
		tool = "global_search"
		args["search_db"] = "all"
		if after := effectivePublishedAfter(opt); !after.IsZero() {
			args["filter"] = fmt.Sprintf("publish_time>=%d", after.Unix())
		}
	}
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	result, err := callMCPToolWithHeaders(ctx, p.id, zhihuMCPBaseURL, tool, args,
		map[string]string{"Authorization": "Bearer " + apiKey})
	if err != nil {
		return Response{}, err
	}
	if result.IsError {
		return Response{}, newProviderError(p.id, ClassInvalidResponse, 0,
			truncateRunes(sanitizeMessage(zhihuMCPBaseURL, mcpTextBlocks(result)), 200))
	}
	text := strings.TrimSpace(mcpTextBlocks(result))
	if text == "" {
		return Response{Provider: p.id}, nil
	}
	var parsed zhihuPayload
	if err := common.UnmarshalJsonStr(text, &parsed); err != nil {
		return Response{}, newProviderError(p.id, ClassInvalidResponse, 0,
			truncateRunes(sanitizeMessage(zhihuMCPBaseURL, err.Error()), 200))
	}
	if parsed.Code != 0 {
		message := fmt.Sprintf("zhihu code %d: %.200s", parsed.Code, parsed.Message)
		return Response{}, newProviderError(p.id, ClassInvalidResponse, 0,
			sanitizeMessage(zhihuMCPBaseURL, message))
	}
	results := make([]Result, 0, len(parsed.Data.Items))
	for _, item := range parsed.Data.Items {
		if item.URL == "" {
			continue
		}
		date := ""
		if item.EditTime > 0 {
			date = time.Unix(int64(item.EditTime), 0).UTC().Format("2006-01-02T15:04:05Z")
		}
		result := Result{
			Title:    item.Title,
			URL:      item.URL,
			Snippet:  truncateRunes(item.Summary, 300),
			SiteName: item.AuthorName,
			Date:     date,
		}
		results = append(results, sanitizeResultTexts(result))
	}
	return Response{Provider: p.id, Results: dedupeResults(results, opt.MaxResults)}, nil
}

// ---------------------------------------------------------------------------
// zhipu（智谱 Web Search：search_recency_filter 固定档）
// ---------------------------------------------------------------------------

const zhipuProviderID = "zhipu"

func init() {
	RegisterProvider(zhipuProviderID, newZhipuProvider)
}

type zhipuProvider struct {
	cfg     ProviderConfig
	timeout time.Duration
}

func newZhipuProvider(cfg ProviderConfig) (Provider, error) {
	timeout := cfg.Timeout
	if timeout <= 0 || timeout > 15*time.Second {
		timeout = 15 * time.Second
	}
	return &zhipuProvider{cfg: cfg, timeout: timeout}, nil
}

func (p *zhipuProvider) Name() string { return zhipuProviderID }

// recencyTierToCamel 把固定档映射到 oneDay/oneWeek/oneMonth/oneYear（zhipu/bocha 共用）。
var recencyTierToCamel = map[string]string{
	"day":   "oneDay",
	"week":  "oneWeek",
	"month": "oneMonth",
	"year":  "oneYear",
}

type zhipuResponse struct {
	Error *struct {
		Code    any    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
	SearchResult []struct {
		Link        string `json:"link"`
		Title       string `json:"title"`
		Content     string `json:"content"`
		Media       string `json:"media"`
		PublishDate string `json:"publish_date"`
	} `json:"search_result"`
}

func (p *zhipuProvider) Search(ctx context.Context, query string, opt Options) (Response, error) {
	apiKey := lookupCredential(zhipuProviderID, p.cfg)
	if apiKey == "" {
		return Response{}, noCredentialFailure(zhipuProviderID, p.cfg)
	}
	count := opt.MaxResults
	if count < 1 {
		count = 10
	}
	if count > 50 {
		count = 50
	}
	engine := strings.TrimSpace(p.cfg.ZhipuEngine)
	if engine == "" {
		engine = "search_pro"
	}
	payload := map[string]any{
		"search_query":  truncateRunes(query, 70),
		"search_engine": engine,
		"search_intent": false,
		"count":         count,
		"content_size":  "medium",
	}
	if tier, ok := recencyTierToCamel[fixedRecencyTier(opt)]; ok {
		payload["search_recency_filter"] = tier
	}
	headers := map[string]string{
		"Content-Type":  "application/json",
		"Accept":        "application/json",
		"Authorization": "Bearer " + apiKey,
	}
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	return doJSONBackend(ctx, zhipuProviderID, zhipuSearchBaseURL, payload, headers, func(resp backendResponse) (Response, error) {
		var parsed zhipuResponse
		if err := common.Unmarshal(resp.Body, &parsed); err != nil {
			return Response{}, newProviderError(zhipuProviderID, ClassInvalidResponse, resp.Status,
				sanitizeMessage(zhipuSearchBaseURL, err.Error()))
		}
		if parsed.Error != nil {
			message := fmt.Sprintf("zhipu api error %.40v: %.200s", parsed.Error.Code, parsed.Error.Message)
			return Response{}, newProviderError(zhipuProviderID, ClassUnknown, resp.Status,
				sanitizeMessage(zhipuSearchBaseURL, message))
		}
		results := make([]Result, 0, len(parsed.SearchResult))
		for _, r := range parsed.SearchResult {
			if r.Link == "" {
				continue
			}
			date := ""
			if mcpISODateRe.MatchString(r.PublishDate) {
				date = r.PublishDate
			}
			item := Result{Title: r.Title, URL: r.Link, Snippet: truncateRunes(r.Content, 300), SiteName: r.Media, Date: date}
			results = append(results, sanitizeResultTexts(item))
		}
		return Response{Provider: zhipuProviderID, Results: dedupeResults(results, opt.MaxResults)}, nil
	})
}

// ---------------------------------------------------------------------------
// bocha（博查 Web Search：freshness 固定档）
// ---------------------------------------------------------------------------

const bochaProviderID = "bocha"

func init() {
	RegisterProvider(bochaProviderID, newBochaProvider)
}

type bochaProvider struct {
	cfg     ProviderConfig
	timeout time.Duration
}

func newBochaProvider(cfg ProviderConfig) (Provider, error) {
	timeout := cfg.Timeout
	if timeout <= 0 || timeout > 15*time.Second {
		timeout = 15 * time.Second
	}
	return &bochaProvider{cfg: cfg, timeout: timeout}, nil
}

func (p *bochaProvider) Name() string { return bochaProviderID }

type bochaResponse struct {
	Code    *int   `json:"code"`
	Message string `json:"message"`
	Data    struct {
		WebPages struct {
			Value []struct {
				URL      string `json:"url"`
				Name     string `json:"name"`
				Summary  string `json:"summary"`
				Snippet  string `json:"snippet"`
				SiteName string `json:"siteName"`
			} `json:"value"`
		} `json:"webPages"`
	} `json:"data"`
}

func (p *bochaProvider) Search(ctx context.Context, query string, opt Options) (Response, error) {
	apiKey := lookupCredential(bochaProviderID, p.cfg)
	if apiKey == "" {
		return Response{}, noCredentialFailure(bochaProviderID, p.cfg)
	}
	count := opt.MaxResults
	if count < 1 {
		count = 10
	}
	if count > 50 {
		count = 50
	}
	payload := map[string]any{
		"query":     query,
		"count":     count,
		"summary":   true,
		"freshness": "noLimit",
	}
	if tier, ok := recencyTierToCamel[fixedRecencyTier(opt)]; ok {
		payload["freshness"] = tier
	}
	headers := map[string]string{
		"Content-Type":  "application/json",
		"Accept":        "application/json",
		"Authorization": "Bearer " + apiKey,
	}
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	return doJSONBackend(ctx, bochaProviderID, bochaSearchBaseURL, payload, headers, func(resp backendResponse) (Response, error) {
		var parsed bochaResponse
		if err := common.Unmarshal(resp.Body, &parsed); err != nil {
			return Response{}, newProviderError(bochaProviderID, ClassInvalidResponse, resp.Status,
				sanitizeMessage(bochaSearchBaseURL, err.Error()))
		}
		if parsed.Code != nil && *parsed.Code != 0 {
			message := fmt.Sprintf("bocha api error %d: %.200s", *parsed.Code, parsed.Message)
			return Response{}, newProviderError(bochaProviderID, ClassUnknown, resp.Status,
				sanitizeMessage(bochaSearchBaseURL, message))
		}
		items := parsed.Data.WebPages.Value
		results := make([]Result, 0, len(items))
		for _, r := range items {
			if r.URL == "" {
				continue
			}
			snippet := r.Summary
			if snippet == "" {
				snippet = r.Snippet
			}
			item := Result{Title: r.Name, URL: r.URL, Snippet: truncateRunes(snippet, 300), SiteName: r.SiteName}
			results = append(results, sanitizeResultTexts(item))
		}
		return Response{Provider: bochaProviderID, Results: dedupeResults(results, opt.MaxResults)}, nil
	})
}

// ---------------------------------------------------------------------------
// metaso（秘塔 Search API：size 为字符串数字）
// ---------------------------------------------------------------------------

const metasoProviderID = "metaso"

func init() {
	RegisterProvider(metasoProviderID, newMetasoProvider)
}

type metasoProvider struct {
	cfg     ProviderConfig
	timeout time.Duration
}

func newMetasoProvider(cfg ProviderConfig) (Provider, error) {
	timeout := cfg.Timeout
	if timeout <= 0 || timeout > 20*time.Second {
		timeout = 20 * time.Second
	}
	return &metasoProvider{cfg: cfg, timeout: timeout}, nil
}

func (p *metasoProvider) Name() string { return metasoProviderID }

type metasoResponse struct {
	Code    *int   `json:"code"`
	Msg     string `json:"msg"`
	Message string `json:"message"`
	Data    *struct {
		Items []metasoItem `json:"items"`
	} `json:"data"`
	Items []metasoItem `json:"items"`
}

type metasoItem struct {
	Link    string `json:"link"`
	URL     string `json:"url"`
	Title   string `json:"title"`
	Content string `json:"content"`
	Snippet string `json:"snippet"`
}

func (p *metasoProvider) Search(ctx context.Context, query string, opt Options) (Response, error) {
	apiKey := lookupCredential(metasoProviderID, p.cfg)
	if apiKey == "" {
		return Response{}, noCredentialFailure(metasoProviderID, p.cfg)
	}
	size := opt.MaxResults
	if size < 1 {
		size = 10
	}
	if size > 50 {
		size = 50
	}
	scope := strings.TrimSpace(p.cfg.MetasoScope)
	if scope == "" {
		scope = "webpage"
	}
	payload := map[string]any{
		"q":                 query,
		"scope":             scope,
		"size":              itoaMd(size),
		"includeSummary":    false,
		"includeRowContent": false,
	}
	headers := map[string]string{
		"Content-Type":  "application/json",
		"Accept":        "application/json",
		"Authorization": "Bearer " + apiKey,
	}
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	return doJSONBackend(ctx, metasoProviderID, metasoSearchBaseURL, payload, headers, func(resp backendResponse) (Response, error) {
		var parsed metasoResponse
		if err := common.Unmarshal(resp.Body, &parsed); err != nil {
			return Response{}, newProviderError(metasoProviderID, ClassInvalidResponse, resp.Status,
				sanitizeMessage(metasoSearchBaseURL, err.Error()))
		}
		if parsed.Code != nil && *parsed.Code != 0 && parsed.Data == nil {
			reason := parsed.Msg
			if reason == "" {
				reason = parsed.Message
			}
			message := fmt.Sprintf("metaso api error %d: %.200s", *parsed.Code, reason)
			return Response{}, newProviderError(metasoProviderID, ClassUnknown, resp.Status,
				sanitizeMessage(metasoSearchBaseURL, message))
		}
		items := parsed.Items
		if parsed.Data != nil {
			items = parsed.Data.Items
		}
		results := make([]Result, 0, len(items))
		for _, r := range items {
			link := r.Link
			if link == "" {
				link = r.URL
			}
			if link == "" {
				continue
			}
			snippet := r.Content
			if snippet == "" {
				snippet = r.Snippet
			}
			item := Result{Title: r.Title, URL: link, Snippet: truncateRunes(snippet, 300)}
			results = append(results, sanitizeResultTexts(item))
		}
		return Response{Provider: metasoProviderID, Results: dedupeResults(results, opt.MaxResults)}, nil
	})
}

// ---------------------------------------------------------------------------
// doubao（火山引擎联网搜索：HTTP 200 错误信封 ResponseMetadata.Error；
// 摘要上限 2000；TimeRange 固定档或 YYYY-MM-DD..YYYY-MM-DD）
// ---------------------------------------------------------------------------

const doubaoProviderID = "doubao"

func init() {
	RegisterProvider(doubaoProviderID, newDoubaoProvider)
}

type doubaoProvider struct {
	cfg     ProviderConfig
	timeout time.Duration
}

func newDoubaoProvider(cfg ProviderConfig) (Provider, error) {
	timeout := cfg.Timeout
	if timeout <= 0 || timeout > 20*time.Second {
		timeout = 20 * time.Second
	}
	return &doubaoProvider{cfg: cfg, timeout: timeout}, nil
}

func (p *doubaoProvider) Name() string { return doubaoProviderID }

// doubaoTimeRange 把时间过滤映射为 OneDay/OneWeek/OneMonth/OneYear 或
// "YYYY-MM-DD..YYYY-MM-DD"（dsh doubaoTimeRange 语义）。
func doubaoTimeRange(opt Options) string {
	if filter, ok := parseTimeRange(opt.TimeRange); ok {
		if filter.Kind == timeKindAbsolute {
			return filter.Instant.Format("2006-01-02") + ".." + chainNow().Format("2006-01-02")
		}
		tier := filter.Fixed
		if filter.Kind == timeKindRelative {
			days := filter.Days
			switch {
			case days <= 1:
				tier = "day"
			case days <= 7:
				tier = "week"
			case days <= 31:
				tier = "month"
			default:
				tier = "year"
			}
		}
		return doubaoTierValue(tier)
	}
	return doubaoTierValue(opt.Recency)
}

func doubaoTierValue(tier string) string {
	switch tier {
	case "day":
		return "OneDay"
	case "week":
		return "OneWeek"
	case "month":
		return "OneMonth"
	case "year":
		return "OneYear"
	}
	return ""
}

type doubaoResponse struct {
	ResponseMetadata struct {
		Error *struct {
			Code    any    `json:"Code"`
			CodeN   any    `json:"CodeN"`
			Message string `json:"Message"`
		} `json:"Error"`
	} `json:"ResponseMetadata"`
	Result struct {
		WebResults []struct {
			URL         string `json:"Url"`
			Title       string `json:"Title"`
			Summary     string `json:"Summary"`
			Content     string `json:"Content"`
			Snippet     string `json:"Snippet"`
			PublishTime string `json:"PublishTime"`
		} `json:"WebResults"`
	} `json:"Result"`
}

// doubaoErrorCode 提取错误码（CodeN 优先，其次 Code），返回字符串形态。
func doubaoErrorCode(code, codeN any) string {
	preferred := codeN
	if preferred == nil {
		preferred = code
	}
	if preferred == nil {
		return ""
	}
	if number, ok := preferred.(float64); ok {
		return itoaMd(int(number))
	}
	return strings.TrimSpace(fmt.Sprintf("%v", preferred))
}

// doubaoEnvelopeFailure 把 HTTP 200 错误信封归一为失败并分类。
func doubaoEnvelopeFailure(message string, code, codeN any) *ProviderError {
	lower := strings.ToLower(message)
	codeText := doubaoErrorCode(code, codeN)
	failure := newProviderError(doubaoProviderID, ClassUnknown, http.StatusOK,
		truncateRunes("doubao api error "+codeText+": "+sanitizeMessage(doubaoSearchBaseURL, message), 200))
	switch codeText {
	case "700901", "10403":
		failure.Class = ClassAuth
	case "10406", "10407":
		failure.Class = ClassQuota
	case "700429":
		failure.Class = ClassTransient
		failure.RateLimited = true
	case "10500":
		failure.Class = ClassTransient
	default:
		switch {
		case hasAny(lower, quotaSignals):
			failure.Class = ClassQuota
		case hasAny(lower, authSignals):
			failure.Class = ClassAuth
		case hasAny(lower, rateLimitSignals):
			failure.Class = ClassTransient
			failure.RateLimited = true
		case hasAny(lower, botWallSignals):
			failure.Class = ClassBotWall
		}
	}
	return failure
}

func (p *doubaoProvider) Search(ctx context.Context, query string, opt Options) (Response, error) {
	apiKey := lookupCredential(doubaoProviderID, p.cfg)
	if apiKey == "" {
		return Response{}, noCredentialFailure(doubaoProviderID, p.cfg)
	}
	count := opt.MaxResults
	if count < 1 {
		count = 10
	}
	if count > 50 {
		count = 50
	}
	payload := map[string]any{
		"Query":       truncateRunes(query, 100),
		"SearchType":  "web",
		"Count":       count,
		"NeedSummary": true,
		"Filter":      map[string]any{"NeedUrl": true},
	}
	if timerange := doubaoTimeRange(opt); timerange != "" {
		payload["TimeRange"] = timerange
	}
	headers := map[string]string{
		"Content-Type":  "application/json",
		"Authorization": "Bearer " + apiKey,
		"X-Traffic-Tag": "dsh-union-search",
	}
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	return doJSONBackend(ctx, doubaoProviderID, doubaoSearchBaseURL, payload, headers, func(resp backendResponse) (Response, error) {
		var parsed doubaoResponse
		if err := common.Unmarshal(resp.Body, &parsed); err != nil {
			return Response{}, newProviderError(doubaoProviderID, ClassInvalidResponse, resp.Status,
				sanitizeMessage(doubaoSearchBaseURL, err.Error()))
		}
		if errBox := parsed.ResponseMetadata.Error; errBox != nil && (errBox.Code != nil || errBox.CodeN != nil || errBox.Message != "") {
			return Response{}, doubaoEnvelopeFailure(errBox.Message, errBox.Code, errBox.CodeN)
		}
		results := make([]Result, 0, len(parsed.Result.WebResults))
		for _, item := range parsed.Result.WebResults {
			if item.URL == "" {
				continue
			}
			raw := item.Summary
			if raw == "" {
				raw = item.Content
			}
			if raw == "" {
				raw = item.Snippet
			}
			snippet := truncateRunes(strings.Join(strings.Fields(stripHTMLTags(raw)), " "), doubaoSnipetLimit)
			title := strings.TrimSpace(stripHTMLTags(item.Title))
			result := Result{Title: title, URL: item.URL, Snippet: snippet, Date: item.PublishTime}
			results = append(results, sanitizeResultTexts(result))
		}
		return Response{Provider: doubaoProviderID, Results: dedupeResults(results, opt.MaxResults)}, nil
	})
}

// doBackendGET 发送 GET 后端请求（与 doJSONBackend 同一套边界处理）。
func doBackendGET(ctx context.Context, id, endpoint string, headers map[string]string) (backendResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return backendResponse{}, newProviderError(id, ClassUnknown, 0, sanitizeMessage(endpoint, err.Error()))
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	return doBackendRequest(ctx, id, req)
}
