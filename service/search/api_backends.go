// API 型后端（anysearch/exa/tavily/keenable/firecrawl/parallel）适配器。
// 移植来源：dsh-union-search v0.10.x, MIT, https://github.com/drscrewdriver/dsh-union-search
// （请求体、双档凭据、MCP SSE 解析与错误分类取自该插件）。
//
// 共性约束（方案 §3.9.2/§3.6）：
//   - 一律 doBackendRequest：拒绝重定向、1MB 上限、失败按 §3.9.3 分类；
//   - 密钥只从环境变量读（lookupCredential），绝不写日志或错误文案；
//   - 429 由 failureFromResponse 解析 Retry-After，冷却只在编排层算；
//   - MCP 匿名档与 REST 账号档是同一后端的两种凭据形态，由是否有 key 决定。
package search

import (
	"context"
	crand "crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
)

// ---------------------------------------------------------------------------
// 通用 MCP 助手（JSON-RPC tools/call，SSE 或纯 JSON 响应）
// ---------------------------------------------------------------------------

// mcpCallResult 是 tools/call 的归一结果。
type mcpCallResult struct {
	Content           []mcpContentBlock
	StructuredContent []byte
	IsError           bool
}

type mcpContentBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type mcpEnvelope struct {
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
	Result *struct {
		Content           []mcpContentBlock `json:"content"`
		StructuredContent json.RawMessage   `json:"structuredContent"`
		IsError           bool              `json:"isError"`
	} `json:"result"`
}

// callMCPTool 发送 JSON-RPC tools/call 并解析 SSE（event: message / data: {...}）
// 或纯 JSON 响应。endpoint 覆盖允许单测指向 httptest。
func callMCPTool(ctx context.Context, id, endpoint, tool string, args map[string]any) (mcpCallResult, error) {
	return callMCPToolWithHeaders(ctx, id, endpoint, tool, args, nil)
}

// callMCPToolWithHeaders 与 callMCPTool 相同但附带额外请求头（鉴权/访问模式）。
func callMCPToolWithHeaders(ctx context.Context, id, endpoint, tool string, args map[string]any, headers map[string]string) (mcpCallResult, error) {
	payload := map[string]any{
		"jsonrpc": "2.0",
		"id":      time.Now().UnixMilli(),
		"method":  "tools/call",
		"params": map[string]any{
			"name":      tool,
			"arguments": args,
		},
	}
	body, err := common.Marshal(payload)
	if err != nil {
		return mcpCallResult{}, newProviderError(id, ClassUnknown, 0, sanitizeMessage(endpoint, err.Error()))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(string(body)))
	if err != nil {
		return mcpCallResult{}, newProviderError(id, ClassUnknown, 0, sanitizeMessage(endpoint, err.Error()))
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for key, value := range headers {
		req.Header.Set(key, value)
	}

	resp, err := doBackendRequest(ctx, id, req)
	if err != nil {
		return mcpCallResult{}, err
	}
	envelope, parseErr := parseMCPEnvelope(resp.Body)
	if parseErr != nil {
		return mcpCallResult{}, newProviderError(id, ClassInvalidResponse, resp.Status,
			sanitizeMessage(endpoint, parseErr.Error()))
	}
	if envelope.Error != nil {
		return mcpCallResult{}, newProviderError(id, ClassInvalidResponse, resp.Status,
			fmt.Sprintf("mcp error: %.200s", sanitizeMessage(endpoint, envelope.Error.Message)))
	}
	if envelope.Result == nil {
		return mcpCallResult{}, newProviderError(id, ClassInvalidResponse, resp.Status, "mcp response has no result")
	}
	return mcpCallResult{
		Content:           envelope.Result.Content,
		StructuredContent: envelope.Result.StructuredContent,
		IsError:           envelope.Result.IsError,
	}, nil
}

// parseMCPEnvelope 兼容 SSE 与纯 JSON 两种形态。
func parseMCPEnvelope(body []byte) (*mcpEnvelope, error) {
	text := string(body)
	if strings.HasPrefix(strings.TrimSpace(text), "data:") || strings.Contains(text, "\ndata: ") {
		for _, line := range strings.Split(text, "\n") {
			trimmed := strings.TrimSpace(line)
			if !strings.HasPrefix(trimmed, "data:") {
				continue
			}
			payload := strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
			if payload == "" {
				continue
			}
			var envelope mcpEnvelope
			if err := common.Unmarshal([]byte(payload), &envelope); err == nil {
				return &envelope, nil
			}
		}
		return nil, fmt.Errorf("sse response has no parseable data frame")
	}
	var envelope mcpEnvelope
	if err := common.Unmarshal(body, &envelope); err != nil {
		return nil, fmt.Errorf("mcp response is not JSON: %w", err)
	}
	return &envelope, nil
}

// mcpTextBlocks 拼接 text 块。
func mcpTextBlocks(result mcpCallResult) string {
	var texts []string
	for _, block := range result.Content {
		if block.Type == "text" {
			texts = append(texts, block.Text)
		}
	}
	return strings.Join(texts, "\n")
}

// ---------------------------------------------------------------------------
// "Title:/URL:/Published:" 文本块解析（exa MCP 与 keenable MCP 共用）
// ---------------------------------------------------------------------------

type mcpSourceBlock struct {
	title     string
	url       string
	published string
	snippet   string
}

// splitTitleBlocks 按行首 "Title:" 切块（dsh 的 /\n(?=Title:)/ 语义；RE2
// 无 lookahead，改为逐行重新开启块）。
func splitTitleBlocks(text string) []string {
	var blocks []string
	var current strings.Builder
	flush := func() {
		if current.Len() > 0 {
			blocks = append(blocks, current.String())
			current.Reset()
		}
	}
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "Title:") {
			flush()
		}
		if current.Len() > 0 {
			current.WriteByte('\n')
		}
		current.WriteString(line)
	}
	flush()
	return blocks
}

// parseTitleURLBlocks 解析 "Title: X\nURL: Y\nPublished: Z\nSnippets/Highlights:" 块。
// 只保留日期形态（ISO 前缀），过滤 "N/A" 等占位符。
func parseTitleURLBlocks(text string, snippetHeader string) []mcpSourceBlock {
	var out []mcpSourceBlock
	for _, block := range splitTitleBlocks(text) {
		if !strings.Contains(block, "URL: ") {
			continue
		}
		entry := mcpSourceBlock{}
		if m := mcpTitleLineRe.FindStringSubmatch(block); m != nil {
			entry.title = strings.TrimSpace(m[1])
		}
		if m := mcpURLLineRe.FindStringSubmatch(block); m != nil {
			entry.url = strings.TrimSpace(m[1])
		}
		if m := mcpPublishedLineRe.FindStringSubmatch(block); m != nil {
			entry.published = strings.TrimSpace(m[1])
		} else if m := mcpAcquiredLineRe.FindStringSubmatch(block); m != nil {
			entry.published = strings.TrimSpace(m[1])
		}
		if m := snippetBlockAfter(block, snippetHeader); m != "" {
			entry.snippet = m
		}
		if entry.url == "" {
			continue
		}
		out = append(out, entry)
	}
	return out
}

func regexpMustCompileMultiline(pattern string) *regexp.Regexp { return regexp.MustCompile(pattern) }

var (
	mcpTitleLineRe     = regexpMustCompileMultiline(`(?m)^Title: (.+)$`)
	mcpURLLineRe       = regexpMustCompileMultiline(`(?m)^URL: (\S+)$`)
	mcpPublishedLineRe = regexpMustCompileMultiline(`(?m)^Published: (.+)$`)
	mcpAcquiredLineRe  = regexpMustCompileMultiline(`(?m)^Acquired: (.+)$`)
	mcpISODateRe       = regexpMustCompileMultiline(`^\d{4}-\d{2}-\d{2}`)
)

// snippetBlockAfter 取 header 之后的非空行前 3 行合并。
func snippetBlockAfter(block, header string) string {
	idx := strings.Index(block, header)
	if idx < 0 {
		return ""
	}
	rest := block[idx+len(header):]
	rest = strings.TrimPrefix(rest, "\n")
	var lines []string
	for _, line := range strings.Split(rest, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || trimmed == "..." || strings.HasPrefix(trimmed, "URL: ") {
			if len(lines) > 0 {
				break
			}
			continue
		}
		lines = append(lines, trimmed)
		if len(lines) >= 3 {
			break
		}
	}
	return strings.Join(lines, " ")
}

func mcpBlockToResult(entry mcpSourceBlock) (Result, bool) {
	result := Result{Title: entry.title, URL: entry.url}
	if entry.snippet != "" {
		result.Snippet = truncateRunes(entry.snippet, 300)
	}
	if entry.published != "" && mcpISODateRe.MatchString(entry.published) {
		result.Date = entry.published
	}
	if result.URL == "" {
		return Result{}, false
	}
	return result, true
}

func truncateRunes(s string, limit int) string {
	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}
	return string(runes[:limit])
}

// ---------------------------------------------------------------------------
// anysearch（免 key 匿名额度，可选 Bearer；401/403 时同引擎内改发匿名一次）
// ---------------------------------------------------------------------------

const anysearchProviderID = "anysearch"

// anysearchKeyInvalidNote 是结果级提示（不进日志的密钥信息，只是状态说明）。
const anysearchKeyInvalidNote = "AnySearch key 无效，本次已忽略该 key，改回免费匿名"

// anysearchIgnoredKeyFingerprints 是进程内 sticky 忽略表：键为 provider + key
// 的 SHA-256 前 12 位十六进制（不存明文，env key 指纹变化即自动清除）。
var anysearchIgnoredKeyFingerprints = map[string]bool{}

var anysearchBaseURL = "https://api.anysearch.com/v1/search"

func init() {
	RegisterProvider(anysearchProviderID, newAnysearchProvider)
}

type anysearchProvider struct {
	cfg     ProviderConfig
	timeout time.Duration
}

func newAnysearchProvider(cfg ProviderConfig) (Provider, error) {
	timeout := cfg.Timeout
	if timeout <= 0 || timeout > 20*time.Second {
		timeout = 12 * time.Second
	}
	return &anysearchProvider{cfg: cfg, timeout: timeout}, nil
}

func (p *anysearchProvider) Name() string { return anysearchProviderID }

type anysearchResponse struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    struct {
		Results []struct {
			Title   string `json:"title"`
			URL     string `json:"url"`
			Snippet string `json:"snippet"`
		} `json:"results"`
	} `json:"data"`
}

func (p *anysearchProvider) Search(ctx context.Context, query string, opt Options) (Response, error) {
	apiKey := lookupCredential(anysearchProviderID, p.cfg)
	keyFingerprint := credentialFingerprint(anysearchProviderID, apiKey)
	sendKey := ""
	if apiKey != "" && !anysearchIgnoredKeyFingerprints[keyFingerprint] {
		sendKey = apiKey
	}

	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()

	// doBackendRequest 对 4xx/5xx 返回 *ProviderError 而不是响应对象：401/403
	// 只能从错误路径识别。带 key 被拒时标记指纹忽略并匿名重试一次；
	// 已在忽略表中的 key（sticky）同样必须输出提示，禁止静默降级到匿名档。
	keyRejected := false
	keyIgnoredSticky := apiKey != "" && anysearchIgnoredKeyFingerprints[keyFingerprint]
	response, err := p.doRequest(ctx, query, opt, sendKey)
	if err != nil {
		var failure *ProviderError
		if sendKey != "" && errors.As(err, &failure) &&
			(failure.Status == http.StatusUnauthorized || failure.Status == http.StatusForbidden) {
			anysearchIgnoredKeyFingerprints[keyFingerprint] = true
			keyRejected = true
			response, err = p.doRequest(ctx, query, opt, "")
		}
		if err != nil {
			return Response{}, err
		}
	}
	if response.Status >= 400 {
		return Response{}, failureFromResponse(anysearchProviderID, response.Status, response.Header, string(response.Body))
	}
	var parsed anysearchResponse
	if err := common.Unmarshal(response.Body, &parsed); err != nil {
		return Response{}, newProviderError(anysearchProviderID, ClassInvalidResponse, response.Status,
			sanitizeMessage(anysearchBaseURL, err.Error()))
	}
	if parsed.Code != 0 {
		return Response{}, newProviderError(anysearchProviderID, ClassInvalidResponse, response.Status,
			fmt.Sprintf("AnySearch API error: %.200s", parsed.Message))
	}
	results := make([]Result, 0, len(parsed.Data.Results))
	for _, r := range parsed.Data.Results {
		if r.URL == "" {
			continue
		}
		item := Result{Title: r.Title, URL: r.URL, Snippet: truncateRunes(r.Snippet, 300)}
		results = append(results, sanitizeResultTexts(item))
	}
	out := Response{Provider: anysearchProviderID, Results: dedupeResults(results, opt.MaxResults)}
	if keyRejected || keyIgnoredSticky {
		out.Note = anysearchKeyInvalidNote
	}
	return out, nil
}

func (p *anysearchProvider) doRequest(ctx context.Context, query string, opt Options, apiKey string) (backendResponse, error) {
	payload := map[string]any{"query": query, "max_results": opt.MaxResults}
	body, err := common.Marshal(payload)
	if err != nil {
		return backendResponse{}, newProviderError(anysearchProviderID, ClassUnknown, 0, err.Error())
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, anysearchBaseURL, strings.NewReader(string(body)))
	if err != nil {
		return backendResponse{}, newProviderError(anysearchProviderID, ClassUnknown, 0, err.Error())
	}
	req.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	return doBackendRequest(ctx, anysearchProviderID, req)
}

// ---------------------------------------------------------------------------
// exa（有 key REST / 无 key MCP）
// ---------------------------------------------------------------------------

const exaProviderID = "exa"

var (
	exaRESTBaseURL = "https://api.exa.ai/search"
	exaMCPBaseURL  = "https://mcp.exa.ai/mcp"
)

func init() {
	RegisterProvider(exaProviderID, newExaProvider)
}

type exaProvider struct {
	cfg     ProviderConfig
	timeout time.Duration
}

func newExaProvider(cfg ProviderConfig) (Provider, error) {
	timeout := cfg.Timeout
	if timeout <= 0 || timeout > 25*time.Second {
		timeout = 20 * time.Second
	}
	return &exaProvider{cfg: cfg, timeout: timeout}, nil
}

func (p *exaProvider) Name() string { return exaProviderID }

func (p *exaProvider) Search(ctx context.Context, query string, opt Options) (Response, error) {
	apiKey := lookupCredential(exaProviderID, p.cfg)
	if apiKey != "" {
		return p.searchREST(ctx, query, opt, apiKey)
	}
	return p.searchMCP(ctx, query, opt)
}

type exaRESTResponse struct {
	Results []struct {
		Title         string   `json:"title"`
		URL           string   `json:"url"`
		PublishedDate string   `json:"publishedDate"`
		Highlights    []string `json:"highlights"`
	} `json:"results"`
}

func (p *exaProvider) searchREST(ctx context.Context, query string, opt Options, apiKey string) (Response, error) {
	payload := map[string]any{
		"query":      query,
		"type":       "auto",
		"contents":   map[string]any{"highlights": map[string]any{"highlightsPerUrl": 1}},
		"numResults": opt.MaxResults,
	}
	// startPublishedDate 精确：绝对日期原样、相对值换算为起点 ISO 日期。
	if !opt.PublishedAfter.IsZero() {
		payload["startPublishedDate"] = opt.PublishedAfter.UTC().Format("2006-01-02T15:04:05Z")
	} else if opt.Recency != "" {
		payload["startPublishedDate"] = isoDaysAgo(fixedDays(opt.Recency))
	}
	return p.doREST(ctx, exaRESTBaseURL, payload, func(resp backendResponse) (Response, error) {
		var parsed exaRESTResponse
		if err := common.Unmarshal(resp.Body, &parsed); err != nil {
			return Response{}, newProviderError(exaProviderID, ClassInvalidResponse, resp.Status,
				sanitizeMessage(exaRESTBaseURL, err.Error()))
		}
		results := make([]Result, 0, len(parsed.Results))
		for _, r := range parsed.Results {
			snippet := ""
			for _, h := range r.Highlights {
				if strings.TrimSpace(h) != "" {
					snippet = h
					break
				}
			}
			if snippet == "" {
				continue
			}
			item := Result{Title: r.Title, URL: r.URL, Snippet: snippet, Date: r.PublishedDate}
			results = append(results, sanitizeResultTexts(item))
		}
		return Response{Provider: exaProviderID, Results: dedupeResults(results, opt.MaxResults)}, nil
	})
}

func (p *exaProvider) searchMCP(ctx context.Context, query string, opt Options) (Response, error) {
	attemptCtx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	result, err := callMCPTool(attemptCtx, exaProviderID, exaMCPBaseURL, "web_search_exa",
		map[string]any{"query": query, "numResults": opt.MaxResults})
	if err != nil {
		return Response{}, err
	}
	if result.IsError {
		return Response{}, newProviderError(exaProviderID, ClassInvalidResponse, 0,
			truncateRunes(sanitizeMessage(exaMCPBaseURL, mcpTextBlocks(result)), 200))
	}
	results := make([]Result, 0, len(result.Content))
	for _, entry := range parseTitleURLBlocks(mcpTextBlocks(result), "Highlights:") {
		if item, ok := mcpBlockToResult(entry); ok {
			results = append(results, sanitizeResultTexts(item))
		}
	}
	return Response{Provider: exaProviderID, Results: dedupeResults(results, opt.MaxResults)}, nil
}

// doREST 是 exa REST 路径的请求骨架。
func (p *exaProvider) doREST(ctx context.Context, endpoint string, payload map[string]any, parse func(backendResponse) (Response, error)) (Response, error) {
	apiKey := lookupCredential(exaProviderID, p.cfg)
	return doJSONBackend(ctx, exaProviderID, endpoint, payload, map[string]string{
		"Authorization": "Bearer " + apiKey,
		"Content-Type":  "application/json",
		"Accept":        "application/json",
	}, parse)
}

// ---------------------------------------------------------------------------
// tavily（免 key keyless 档 / Bearer key）
// ---------------------------------------------------------------------------

const tavilyProviderID = "tavily"

var tavilyBaseURL = "https://api.tavily.com/search"

func init() {
	RegisterProvider(tavilyProviderID, newTavilyProvider)
}

type tavilyProvider struct {
	cfg     ProviderConfig
	timeout time.Duration
}

func newTavilyProvider(cfg ProviderConfig) (Provider, error) {
	timeout := cfg.Timeout
	if timeout <= 0 || timeout > 20*time.Second {
		timeout = 15 * time.Second
	}
	return &tavilyProvider{cfg: cfg, timeout: timeout}, nil
}

func (p *tavilyProvider) Name() string { return tavilyProviderID }

type tavilyResponse struct {
	Results []struct {
		Title   string `json:"title"`
		URL     string `json:"url"`
		Content string `json:"content"`
	} `json:"results"`
}

func (p *tavilyProvider) Search(ctx context.Context, query string, opt Options) (Response, error) {
	apiKey := lookupCredential(tavilyProviderID, p.cfg)
	maxResults := opt.MaxResults
	if maxResults <= 0 {
		maxResults = 5
	}
	if maxResults > 20 {
		maxResults = 20
	}
	payload := map[string]any{
		"query":        query,
		"max_results":  maxResults,
		"search_depth": "basic",
	}
	// time_range 固定档近似。
	switch opt.Recency {
	case "day", "week", "month", "year":
		payload["time_range"] = opt.Recency
	}
	headers := map[string]string{"Content-Type": "application/json", "Accept": "application/json"}
	if apiKey != "" {
		headers["Authorization"] = "Bearer " + apiKey
	} else {
		headers["X-Tavily-Access-Mode"] = "keyless"
	}
	return doJSONBackend(ctx, tavilyProviderID, tavilyBaseURL, payload, headers, func(resp backendResponse) (Response, error) {
		var parsed tavilyResponse
		if err := common.Unmarshal(resp.Body, &parsed); err != nil {
			return Response{}, newProviderError(tavilyProviderID, ClassInvalidResponse, resp.Status,
				sanitizeMessage(tavilyBaseURL, err.Error()))
		}
		results := make([]Result, 0, len(parsed.Results))
		for _, r := range parsed.Results {
			if r.URL == "" {
				continue
			}
			item := Result{Title: r.Title, URL: r.URL, Snippet: truncateRunes(r.Content, 300)}
			results = append(results, sanitizeResultTexts(item))
		}
		return Response{Provider: tavilyProviderID, Results: dedupeResults(results, maxResults)}, nil
	})
}

// ---------------------------------------------------------------------------
// keenable（有 key REST x-api-key / 无 key MCP）
// ---------------------------------------------------------------------------

const keenableProviderID = "keenable"

var (
	keenableRESTBaseURL = "https://api.keenable.ai/v1/search"
	keenableMCPBaseURL  = "https://api.keenable.ai/mcp"
)

func init() {
	RegisterProvider(keenableProviderID, newKeenableProvider)
}

type keenableProvider struct {
	cfg     ProviderConfig
	timeout time.Duration
}

func newKeenableProvider(cfg ProviderConfig) (Provider, error) {
	timeout := cfg.Timeout
	if timeout <= 0 || timeout > 30*time.Second {
		timeout = 20 * time.Second
	}
	return &keenableProvider{cfg: cfg, timeout: timeout}, nil
}

func (p *keenableProvider) Name() string { return keenableProviderID }

type keenableResponse struct {
	Results []struct {
		Title       string `json:"title"`
		URL         string `json:"url"`
		Snippet     string `json:"snippet"`
		Description string `json:"description"`
		PublishedAt string `json:"published_at"`
	} `json:"results"`
}

// formatKeenableRelative 把天数换算成 12h/Nd/Nmo/Ny。
func formatKeenableRelative(days int) string {
	switch {
	case days <= 0:
		return "12h"
	case days == 1:
		return "1d"
	case days < 30:
		return itoaMd(days) + "d"
	case days < 365:
		return itoaMd(days/30) + "mo"
	default:
		return itoaMd(days/365) + "y"
	}
}

func (p *keenableProvider) Search(ctx context.Context, query string, opt Options) (Response, error) {
	apiKey := lookupCredential(keenableProviderID, p.cfg)
	if apiKey != "" {
		return p.searchREST(ctx, query, opt, apiKey)
	}
	return p.searchMCP(ctx, query, opt)
}

func (p *keenableProvider) keenableAfter(opt Options) string {
	if !opt.PublishedAfter.IsZero() {
		return opt.PublishedAfter.UTC().Format("2006-01-02")
	}
	if opt.Recency != "" {
		return formatKeenableRelative(fixedDays(opt.Recency))
	}
	return ""
}

func (p *keenableProvider) searchREST(ctx context.Context, query string, opt Options, apiKey string) (Response, error) {
	payload := map[string]any{"query": query, "mode": "realtime"}
	if after := p.keenableAfter(opt); after != "" {
		payload["published_after"] = after
	}
	headers := map[string]string{
		"X-API-Key":    apiKey,
		"Content-Type": "application/json",
		"Accept":       "application/json",
	}
	return doJSONBackend(ctx, keenableProviderID, keenableRESTBaseURL, payload, headers, func(resp backendResponse) (Response, error) {
		var parsed keenableResponse
		if err := common.Unmarshal(resp.Body, &parsed); err != nil {
			return Response{}, newProviderError(keenableProviderID, ClassInvalidResponse, resp.Status,
				sanitizeMessage(keenableRESTBaseURL, err.Error()))
		}
		results := make([]Result, 0, len(parsed.Results))
		for _, r := range parsed.Results {
			if r.URL == "" {
				continue
			}
			snippet := r.Snippet
			if snippet == "" {
				snippet = r.Description
			}
			item := Result{Title: r.Title, URL: r.URL, Snippet: truncateRunes(snippet, 300), Date: r.PublishedAt}
			results = append(results, sanitizeResultTexts(item))
		}
		return Response{Provider: keenableProviderID, Results: dedupeResults(results, opt.MaxResults)}, nil
	})
}

func (p *keenableProvider) searchMCP(ctx context.Context, query string, opt Options) (Response, error) {
	args := map[string]any{"query": query}
	if after := p.keenableAfter(opt); after != "" {
		args["published_after"] = after
	}
	attemptCtx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	result, err := callMCPTool(attemptCtx, keenableProviderID, keenableMCPBaseURL, "search_web_pages", args)
	if err != nil {
		return Response{}, err
	}
	text := mcpTextBlocks(result)
	if result.IsError {
		return Response{}, newProviderError(keenableProviderID, ClassInvalidResponse, 0,
			truncateRunes(sanitizeMessage(keenableMCPBaseURL, text), 200))
	}
	results := make([]Result, 0, len(result.Content))
	for _, entry := range parseTitleURLBlocks(text, "Snippets:") {
		if item, ok := mcpBlockToResult(entry); ok {
			results = append(results, sanitizeResultTexts(item))
		}
	}
	return Response{Provider: keenableProviderID, Results: dedupeResults(results, opt.MaxResults)}, nil
}

// ---------------------------------------------------------------------------
// firecrawl（免 key 匿名额度 / Bearer key）
// ---------------------------------------------------------------------------

const firecrawlProviderID = "firecrawl"

var firecrawlBaseURL = "https://api.firecrawl.dev/v2/search"

// firecrawlTBS 与 dsh 一致的固定档 tbs。
var firecrawlTBS = map[string]string{"day": "qdr:d", "week": "qdr:w", "month": "qdr:m", "year": "qdr:y"}

func init() {
	RegisterProvider(firecrawlProviderID, newFirecrawlProvider)
}

type firecrawlProvider struct {
	cfg     ProviderConfig
	timeout time.Duration
}

func newFirecrawlProvider(cfg ProviderConfig) (Provider, error) {
	timeout := cfg.Timeout
	if timeout <= 0 || timeout > 30*time.Second {
		timeout = 20 * time.Second
	}
	return &firecrawlProvider{cfg: cfg, timeout: timeout}, nil
}

func (p *firecrawlProvider) Name() string { return firecrawlProviderID }

type firecrawlResponse struct {
	Data struct {
		Web []struct {
			Title       string `json:"title"`
			URL         string `json:"url"`
			Description string `json:"description"`
		} `json:"web"`
	} `json:"data"`
}

func (p *firecrawlProvider) Search(ctx context.Context, query string, opt Options) (Response, error) {
	apiKey := lookupCredential(firecrawlProviderID, p.cfg)
	limit := opt.MaxResults
	if limit < 1 {
		limit = 1
	}
	if limit > 10 {
		limit = 10
	}
	payload := map[string]any{"query": query, "limit": limit}
	// tbs：绝对日期 cdr 语法（cd_min 用 M/D/YYYY），固定档 qdr。
	if !opt.PublishedAfter.IsZero() {
		payload["tbs"] = fmt.Sprintf("cdr:1,cd_min:%d/%d/%d",
			int(opt.PublishedAfter.Month()), opt.PublishedAfter.Day(), opt.PublishedAfter.Year())
	} else if tbs, ok := firecrawlTBS[opt.Recency]; ok {
		payload["tbs"] = tbs
	}
	headers := map[string]string{"Content-Type": "application/json", "Accept": "application/json"}
	if apiKey != "" {
		headers["Authorization"] = "Bearer " + apiKey
	}
	return doJSONBackend(ctx, firecrawlProviderID, firecrawlBaseURL, payload, headers, func(resp backendResponse) (Response, error) {
		var parsed firecrawlResponse
		if err := common.Unmarshal(resp.Body, &parsed); err != nil {
			return Response{}, newProviderError(firecrawlProviderID, ClassInvalidResponse, resp.Status,
				sanitizeMessage(firecrawlBaseURL, err.Error()))
		}
		results := make([]Result, 0, len(parsed.Data.Web))
		for _, r := range parsed.Data.Web {
			if r.URL == "" {
				continue
			}
			item := Result{Title: r.Title, URL: r.URL, Snippet: truncateRunes(r.Description, 300)}
			results = append(results, sanitizeResultTexts(item))
		}
		return Response{Provider: firecrawlProviderID, Results: dedupeResults(results, limit)}, nil
	})
}

// ---------------------------------------------------------------------------
// parallel（有 key REST x-api-key / 无 key MCP；MCP 无时间参数，退化为
// objective 新鲜度软提示）
// ---------------------------------------------------------------------------

const parallelProviderID = "parallel"

var (
	parallelRESTBaseURL = "https://api.parallel.ai/v1/search"
	parallelMCPBaseURL  = "https://search.parallel.ai/mcp"
)

func init() {
	RegisterProvider(parallelProviderID, newParallelProvider)
}

type parallelProvider struct {
	cfg     ProviderConfig
	timeout time.Duration
}

func newParallelProvider(cfg ProviderConfig) (Provider, error) {
	timeout := cfg.Timeout
	if timeout <= 0 || timeout > 30*time.Second {
		timeout = 25 * time.Second
	}
	return &parallelProvider{cfg: cfg, timeout: timeout}, nil
}

func (p *parallelProvider) Name() string { return parallelProviderID }

type parallelResponse struct {
	Results []struct {
		Title       string   `json:"title"`
		URL         string   `json:"url"`
		Excerpts    []string `json:"excerpts"`
		PublishDate string   `json:"publish_date"`
	} `json:"results"`
}

func parallelResultsFrom(payload parallelResponse, maxResults int) []Result {
	results := make([]Result, 0, len(payload.Results))
	for _, r := range payload.Results {
		if r.URL == "" {
			continue
		}
		snippet := ""
		for _, e := range r.Excerpts {
			if strings.TrimSpace(e) != "" {
				snippet = e
				break
			}
		}
		item := Result{Title: r.Title, URL: r.URL, Snippet: truncateRunes(snippet, 300), Date: r.PublishDate}
		results = append(results, sanitizeResultTexts(item))
	}
	return dedupeResults(results, maxResults)
}

func (p *parallelProvider) Search(ctx context.Context, query string, opt Options) (Response, error) {
	apiKey := lookupCredential(parallelProviderID, p.cfg)
	if apiKey != "" {
		return p.searchREST(ctx, query, opt, apiKey)
	}
	return p.searchMCP(ctx, query, opt)
}

func (p *parallelProvider) searchREST(ctx context.Context, query string, opt Options, apiKey string) (Response, error) {
	maxResults := opt.MaxResults
	if maxResults < 1 {
		maxResults = 5
	}
	if maxResults > 20 {
		maxResults = 20
	}
	advanced := map[string]any{"max_results": maxResults}
	// after_date 精确（YYYY-MM-DD）。
	if !opt.PublishedAfter.IsZero() {
		advanced["source_policy"] = map[string]any{"after_date": opt.PublishedAfter.UTC().Format("2006-01-02")}
	} else if opt.Recency != "" {
		advanced["source_policy"] = map[string]any{"after_date": isoDaysAgo(fixedDays(opt.Recency))}
	}
	payload := map[string]any{
		"objective":         query,
		"search_queries":    []string{query},
		"mode":              "fast",
		"advanced_settings": advanced,
	}
	headers := map[string]string{
		"X-API-Key":    apiKey,
		"Content-Type": "application/json",
		"Accept":       "application/json",
	}
	return doJSONBackend(ctx, parallelProviderID, parallelRESTBaseURL, payload, headers, func(resp backendResponse) (Response, error) {
		var parsed parallelResponse
		if err := common.Unmarshal(resp.Body, &parsed); err != nil {
			return Response{}, newProviderError(parallelProviderID, ClassInvalidResponse, resp.Status,
				sanitizeMessage(parallelRESTBaseURL, err.Error()))
		}
		return Response{Provider: parallelProviderID, Results: parallelResultsFrom(parsed, maxResults)}, nil
	})
}

func (p *parallelProvider) searchMCP(ctx context.Context, query string, opt Options) (Response, error) {
	objective := query
	if !opt.PublishedAfter.IsZero() {
		objective = fmt.Sprintf("%s (prefer results published after %s)", query, opt.PublishedAfter.UTC().Format("2006-01-02"))
	} else if opt.Recency != "" {
		objective = fmt.Sprintf("%s (prefer results published after %s)", query, isoDaysAgo(fixedDays(opt.Recency)))
	}
	args := map[string]any{
		"objective":      objective,
		"search_queries": []string{query},
		"session_id":     parallelMCPSessionID(),
	}
	attemptCtx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	result, err := callMCPTool(attemptCtx, parallelProviderID, parallelMCPBaseURL, "web_search", args)
	if err != nil {
		return Response{}, err
	}
	blocks := mcpTextBlocks(result)
	if result.IsError {
		return Response{}, newProviderError(parallelProviderID, ClassInvalidResponse, 0,
			truncateRunes(sanitizeMessage(parallelMCPBaseURL, blocks), 200))
	}
	var payload parallelResponse
	// content 是 JSON 文本块。
	for _, block := range result.Content {
		if block.Type != "text" {
			continue
		}
		if err := common.UnmarshalJsonStr(block.Text, &payload); err == nil {
			break
		}
	}
	return Response{Provider: parallelProviderID, Results: parallelResultsFrom(payload, opt.MaxResults)}, nil
}

// parallelMCPSessionID 生成 32 字符十六进制会话 id（dsh 语义）。用 crypto/rand：
// LCG 以时间播种在并发与低分辨率时钟下可预测且可重复，不适合做会话标识。
func parallelMCPSessionID() string {
	var raw [16]byte
	if _, err := crand.Read(raw[:]); err != nil {
		// crypto/rand 失败属于系统级异常：显式报错，不用时间回退伪造。
		panic(fmt.Sprintf("search: 生成 parallel 会话 id 失败: %v", err))
	}
	return hex.EncodeToString(raw[:])
}

// ---------------------------------------------------------------------------
// 共享助手
// ---------------------------------------------------------------------------

// doJSONBackend 是 REST 后端共享骨架：marshal、发请求、HTTP 层失败分类、
// 200 交由 parse 回调。
func doJSONBackend(ctx context.Context, id, endpoint string, payload map[string]any, headers map[string]string, parse func(backendResponse) (Response, error)) (Response, error) {
	body, err := common.Marshal(payload)
	if err != nil {
		return Response{}, newProviderError(id, ClassUnknown, 0, err.Error())
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(string(body)))
	if err != nil {
		return Response{}, newProviderError(id, ClassUnknown, 0, sanitizeMessage(endpoint, err.Error()))
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	resp, err := doBackendRequest(ctx, id, req)
	if err != nil {
		return Response{}, err
	}
	return parse(resp)
}

// credentialFingerprint 返回 provider+key 的 SHA-256 前 12 位十六进制指纹，
// 供进程内忽略表使用（不存明文，env key 变化即视为新指纹）。
func credentialFingerprint(id, apiKey string) string {
	sum := sha256.Sum256([]byte(id + "\x00" + apiKey))
	return hex.EncodeToString(sum[:])[:12]
}

// credentialEnvOr 返回后端的规范环境变量名（供只带 id 的 lookupCredential 调用）。
func credentialEnvOr(id string) string {
	return CredentialEnvName(id, ProviderConfig{})
}

// isoDaysAgo 返回 N 天前的 ISO 日期（dsh isoDaysAgo 语义）。
func isoDaysAgo(days int) string {
	return time.Now().UTC().Add(-time.Duration(days) * 24 * time.Hour).Format("2006-01-02")
}

// dedupeResults 按 URL 去重并截断到 maxResults。
func dedupeResults(results []Result, maxResults int) []Result {
	seen := map[string]bool{}
	out := make([]Result, 0, len(results))
	for _, r := range results {
		if r.URL == "" || seen[r.URL] {
			continue
		}
		seen[r.URL] = true
		out = append(out, r)
		if maxResults > 0 && len(out) >= maxResults {
			break
		}
	}
	return out
}
