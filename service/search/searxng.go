// Package search 的 SearXNG 适配器。移植来源：dsh-union-search v0.11.0, MIT,
// https://github.com/drscrewdriver/dsh-union-search （三态选路、双发合并、语言
// 检测与 infobox/answers 归一取自该插件）。
package search

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

const searxngProviderID = "searxng"

// publicSearxngInstances 是内置公网池。属第三方 egress，只有管理员把
// searxng_mode 显式设为 public 才会使用（本仓默认 local，与 dsh 默认 public 不同）。
var publicSearxngInstances = []string{
	"https://opnxng.com",
	"https://priv.au",
	"https://searx.be",
	"https://searx.tiekoetter.com",
	"https://search.inetol.net",
	"https://paulgo.io",
}

type searxngProvider struct {
	mode          string
	endpoints     []string
	language      string
	queryLanguage string
	timeout       time.Duration
}

func newSearxngProvider(cfg ProviderConfig) (Provider, error) {
	mode := strings.ToLower(strings.TrimSpace(cfg.SearxngMode))
	if mode == "" {
		mode = operation_setting.DefaultSearxngMode
	}
	switch mode {
	case "local", "custom", "public":
	default:
		return nil, fmt.Errorf("searxng_mode %q 不合法", cfg.SearxngMode)
	}
	endpoints := []string(nil)
	switch mode {
	case "local":
		if strings.TrimSpace(cfg.Endpoint) == "" {
			return nil, fmt.Errorf("searxng local 模式缺少 endpoint")
		}
		endpoints = []string{strings.TrimRight(cfg.Endpoint, "/")}
	case "custom":
		if len(cfg.Endpoints) == 0 {
			return nil, fmt.Errorf("searxng custom 模式缺少 endpoints")
		}
		endpoints = trimSlashes(cfg.Endpoints)
	case "public":
		endpoints = trimSlashes(publicSearxngInstances)
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = backendDefaultTimeout(searxngProviderID)
	}
	return &searxngProvider{
		mode:          mode,
		endpoints:     endpoints,
		language:      cfg.SearxngLanguage,
		queryLanguage: cfg.Language,
		timeout:       timeout,
	}, nil
}

func init() {
	RegisterProvider(searxngProviderID, newSearxngProvider)
}

func trimSlashes(values []string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		if trimmed := strings.TrimRight(strings.TrimSpace(value), "/"); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func (p *searxngProvider) Name() string { return searxngProviderID }

// Search 按三态执行。custom 且实例数 >=2 时前两个实例并发双发并按 URL 合并；
// local/public 顺序故障转移。任一态都不向其他态回落。
func (p *searxngProvider) Search(ctx context.Context, query string, opt Options) (Response, error) {
	language := p.resolveLanguage(query)
	timeRange := searxngTimeRange(opt)

	if p.mode == "custom" && len(p.endpoints) >= 2 {
		return p.searchDual(ctx, query, opt, language, timeRange)
	}
	return p.searchSequential(ctx, query, opt, language, timeRange)
}

// searxngTimeRange 只接受固定档（SearXNG 的 time_range 语义）。
func searxngTimeRange(opt Options) string {
	switch strings.ToLower(strings.TrimSpace(opt.Recency)) {
	case "day", "week", "month", "year":
		return strings.ToLower(strings.TrimSpace(opt.Recency))
	}
	return ""
}

func (p *searxngProvider) searchSequential(ctx context.Context, query string, opt Options, language string, timeRange string) (Response, error) {
	var reasons []string
	var lastFailure *ProviderError
	for index, endpoint := range p.endpoints {
		response, err := p.queryOne(ctx, endpoint, query, opt, language, timeRange)
		if err == nil {
			return response, nil
		}
		failure := asProviderError(searxngProviderID, err)
		lastFailure = failure
		// 聚合失败原因只写应用日志，并先剥离实例 endpoint（§3.9.7）。
		reasons = append(reasons, fmt.Sprintf("#%d %s", index+1, failure.Detail()))
		logSearxngInstanceFailure(endpoint, failure)
		if ctx.Err() != nil {
			break
		}
	}
	if lastFailure == nil {
		lastFailure = newProviderError(searxngProviderID, ClassUnknown, 0, "no searxng endpoint configured")
	}
	if len(reasons) > 0 {
		common.SysLog("searxng instances failed: " + truncateForLog(strings.Join(reasons, "; "), messageLimit))
	}
	return Response{}, lastFailure
}

func (p *searxngProvider) searchDual(ctx context.Context, query string, opt Options, language string, timeRange string) (Response, error) {
	type slot struct {
		response Response
		err      error
	}
	first, second := p.endpoints[0], p.endpoints[1]
	results := make([]slot, 2)
	var wg sync.WaitGroup
	for i, endpoint := range []string{first, second} {
		wg.Add(1)
		go func(index int, endpoint string) {
			defer wg.Done()
			response, err := p.queryOne(ctx, endpoint, query, opt, language, timeRange)
			results[index] = slot{response: response, err: err}
		}(i, endpoint)
	}
	wg.Wait()

	if results[0].err == nil && results[1].err == nil {
		return mergeSearxngResponses(results[0].response, results[1].response), nil
	}
	if results[0].err == nil {
		return results[0].response, nil
	}
	if results[1].err == nil {
		return results[1].response, nil
	}
	for _, endpoint := range []string{first, second} {
		logSearxngInstanceFailure(endpoint, asProviderError(searxngProviderID, results[0].err))
		break
	}
	// 双发都失败后按顺序兜底剩余实例。
	if len(p.endpoints) <= 2 {
		return Response{}, asProviderError(searxngProviderID, results[0].err)
	}
	rest := &searxngProvider{mode: p.mode, endpoints: p.endpoints[2:], language: p.language, queryLanguage: p.queryLanguage, timeout: p.timeout}
	return rest.searchSequential(ctx, query, opt, language, timeRange)
}

// mergeSearxngResponses 按 URL（去尾斜杠）去重合并，两实例都命中的条目优先置前，
// 其余保持首次出现顺序。
func mergeSearxngResponses(primary, secondary Response) Response {
	primaryURLs := map[string]bool{}
	for _, result := range primary.Results {
		primaryURLs[normalizeResultURL(result.URL)] = true
	}
	secondaryURLs := map[string]bool{}
	for _, result := range secondary.Results {
		secondaryURLs[normalizeResultURL(result.URL)] = true
	}

	seen := map[string]bool{}
	both := make([]Result, 0, len(primary.Results))
	rest := make([]Result, 0, len(primary.Results)+len(secondary.Results))
	for _, result := range primary.Results {
		key := normalizeResultURL(result.URL)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		if secondaryURLs[key] {
			both = append(both, result)
		} else {
			rest = append(rest, result)
		}
	}
	for _, result := range secondary.Results {
		key := normalizeResultURL(result.URL)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		rest = append(rest, result)
	}

	merged := append(both, rest...)
	answer := strings.TrimSpace(primary.Answer)
	if answer == "" {
		answer = strings.TrimSpace(secondary.Answer)
	}
	return Response{Provider: searxngProviderID, Results: merged, Answer: answer}
}

type searxngResponse struct {
	Results []struct {
		URL     string `json:"url"`
		Title   string `json:"title"`
		Content string `json:"content"`
	} `json:"results"`
	Infoboxes []struct {
		ID       string `json:"id"`
		Infobox  string `json:"infobox"`
		Title    string `json:"title"`
		Content  string `json:"content"`
		URL      string `json:"url"`
		Infinity []struct {
			URL   string `json:"url"`
			Title string `json:"title"`
		} `json:"urls"`
	} `json:"infoboxes"`
	Answers []string `json:"answers"`
}

func (p *searxngProvider) queryOne(ctx context.Context, endpoint string, query string, opt Options, language string, timeRange string) (Response, error) {
	attemptCtx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()

	params := url.Values{}
	params.Set("format", "json")
	params.Set("q", query)
	if language != "" {
		params.Set("language", language)
	}
	if timeRange != "" {
		params.Set("time_range", timeRange)
	}
	if opt.MaxResults > 0 {
		// SearXNG 没有分页条数参数，pagnumber 仅影响翻页；这里不发未文档化参数。
		_ = opt.MaxResults
	}
	target := endpoint + "/search?" + params.Encode()

	req, err := http.NewRequestWithContext(attemptCtx, http.MethodGet, target, nil)
	if err != nil {
		return Response{}, newProviderError(searxngProviderID, ClassUnknown, 0, sanitizeMessage(endpoint, err.Error()))
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", defaultSearchUserAgent)

	resp, err := doBackendRequest(attemptCtx, searxngProviderID, req)
	if err != nil {
		if statusOf(err) == http.StatusForbidden {
			// 运维提示只进应用日志：token 用户不得看到实例地址与 settings.yml 细节。
			logSearxngInstanceFailure(endpoint, asProviderError(searxngProviderID, err))
		}
		return Response{}, err
	}
	var payload searxngResponse
	if err := common.UnmarshalJsonStr(string(resp.Body), &payload); err != nil {
		return Response{}, newProviderError(searxngProviderID, ClassInvalidResponse, resp.Status,
			"searxng response is not valid json")
	}
	results := make([]Result, 0, len(payload.Results))
	for _, item := range payload.Results {
		results = append(results, Result{
			Title:   strings.TrimSpace(item.Title),
			URL:     strings.TrimSpace(item.URL),
			Snippet: strings.TrimSpace(item.Content),
		})
	}
	for _, box := range payload.Infoboxes {
		link := strings.TrimSpace(box.URL)
		if link == "" && len(box.Infinity) > 0 {
			link = strings.TrimSpace(box.Infinity[0].URL)
		}
		if link == "" {
			continue
		}
		title := strings.TrimSpace(box.Title)
		if title == "" {
			title = strings.TrimSpace(box.Infobox)
		}
		if title == "" {
			title = strings.TrimSpace(box.ID)
		}
		results = append(results, Result{Title: title, URL: link, Snippet: strings.TrimSpace(box.Content)})
	}
	return Response{
		Provider: searxngProviderID,
		Results:  results,
		Answer:   strings.Join(nonEmptyStrings(payload.Answers), "\n"),
	}, nil
}

func nonEmptyStrings(values []string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func statusOf(err error) int {
	failure := asProviderError("", err)
	if failure == nil {
		return 0
	}
	return failure.Status
}

func logSearxngInstanceFailure(endpoint string, failure *ProviderError) {
	if failure == nil {
		return
	}
	host := ""
	if parsed, err := url.Parse(endpoint); err == nil {
		host = parsed.Host
	}
	if failure.Status == http.StatusForbidden {
		common.SysLog(fmt.Sprintf("searxng instance %s returned 403: 需在 settings.yml 的 search.formats 放行 json", host))
		return
	}
	common.SysLog(fmt.Sprintf("searxng instance %s failed: %s", host, failure.Detail()))
}

func truncateForLog(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit]) + "..."
}

// ---------------------------------------------------------------------------
// 语言（§3.9.7）
// ---------------------------------------------------------------------------

// resolveLanguage 优先用显式锁定的 searxng_language，其次按 query 文字检测，
// 最后回退到配置语言映射。
func (p *searxngProvider) resolveLanguage(query string) string {
	if locked := normalizeSearxngLanguage(p.language); locked != "" {
		return locked
	}
	if detected := detectQueryLanguage(query); detected != "" {
		return detected
	}
	if mapped := mapConfigLanguage(p.queryLanguage); mapped != "" {
		return mapped
	}
	return "zh-CN"
}

// normalizeSearxngLanguage 归一显式语言值：auto 返回空串（交给检测），
// all/none 保留，zh-Hans 等变体归一为 zh-CN，其余取主子标签。
func normalizeSearxngLanguage(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return ""
	}
	lowered := strings.ToLower(trimmed)
	if lowered == "auto" {
		return ""
	}
	if lowered == "all" || lowered == "none" {
		return lowered
	}
	switch lowered {
	case "zh", "zh-hans", "zh-cn", "zh_hans":
		return "zh-CN"
	case "zh-hant", "zh-tw", "zh-hk":
		return "zh-TW"
	}
	if subtags := strings.FieldsFunc(trimmed, func(r rune) bool { return r == '-' || r == '_' }); len(subtags) > 0 {
		return strings.ToLower(subtags[0])
	}
	return ""
}

func detectQueryLanguage(query string) string {
	for _, r := range query {
		switch {
		case r >= 0x3040 && r <= 0x30FF:
			return "ja"
		case r >= 0xAC00 && r <= 0xD7AF, r >= 0x1100 && r <= 0x11FF:
			return "ko"
		case r >= 0x0400 && r <= 0x04FF:
			return "ru"
		case r >= 0x4E00 && r <= 0x9FFF, r >= 0x3400 && r <= 0x4DBF:
			return "zh-CN"
		}
	}
	return ""
}

func mapConfigLanguage(language string) string {
	switch strings.ToLower(strings.TrimSpace(language)) {
	case "zh", "zh-cn", "zh-hans", "":
		return "zh-CN"
	case "en":
		return "en"
	case "ru":
		return "ru"
	case "ja":
		return "ja"
	case "de":
		return "de"
	case "fr":
		return "fr"
	case "es":
		return "es"
	case "ko":
		return "ko"
	}
	return ""
}
