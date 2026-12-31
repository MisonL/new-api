// 模型内置搜索后端（openai / gemini / claude / grok）：显式专用（EXPLICIT_ONLY），
// 走"模型 + 服务端搜索工具"返回引用 URL 转 Result；模型文本回答一律不填
// Response.Answer（与 dsh 一致）。
// 移植来源：dsh-union-search v0.11.0, MIT（lib/index.js 模型内置搜索区域）。
package search

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/QuantumNous/new-api/common"
)

const (
	openaiProviderID = "openai"
	geminiProviderID = "gemini"
	claudeProviderID = "claude"
	grokProviderID   = "grok"
)

var (
	openaiDefaultBaseURL = "https://api.openai.com/v1"
	geminiDefaultBaseURL = "https://generativelanguage.googleapis.com/v1beta"
	claudeDefaultBaseURL = "https://api.anthropic.com/v1"
	grokDefaultBaseURL   = "https://api.x.ai/v1"
)

const (
	openaiDefaultModel = "gpt-6-luna"
	geminiDefaultModel = "gemini-3.8-flash"
	claudeDefaultModel = "claude-sonnet-5-5"
	grokDefaultModel   = "grok-4.2"
)

func init() {
	RegisterProvider(openaiProviderID, newOpenaiProvider)
	RegisterProvider(geminiProviderID, newGeminiProvider)
	RegisterProvider(claudeProviderID, newClaudeProvider)
	RegisterProvider(grokProviderID, newGrokProvider)
}

// bodyErrorMap 识别 HTTP 200 正文里的 truthy error 字段（模型内置 4 个与
// perplexity 共用）。query 用于剥离错误文案里回显的用户查询，避免查询里的
// 信号词（如 balance/credits）把错误误判成 quota 并触发进程级会话冷却。
func bodyErrorMap(body []byte, query string) (string, bool) {
	var probe map[string]any
	if err := common.Unmarshal(body, &probe); err != nil {
		return "", false
	}
	return bodyErrorText(probe, query)
}

// bodyErrorText 从已解析的响应对象里提取 error 字段的分类文本：error 对象的
// message 与 type/code/status 字段一起拼接，机器码（如 insufficient_quota、
// rate_limit_error、RESOURCE_EXHAUSTED）往往只出现在这些字段里。查询回显在
// 参与分类前被剥离。
func bodyErrorText(probe map[string]any, query string) (string, bool) {
	if !truthyJSON(probe, "error") {
		return "", false
	}
	switch value := probe["error"].(type) {
	case map[string]any:
		parts := make([]string, 0, 4)
		for _, key := range []string{"message", "type", "code", "status"} {
			if text, ok := value[key].(string); ok && strings.TrimSpace(text) != "" {
				parts = append(parts, stripQueryEcho(text, query))
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, " "), true
		}
		return stripQueryEcho(fmt.Sprintf("%v", value), query), true
	case string:
		return stripQueryEcho(value, query), true
	default:
		return stripQueryEcho(fmt.Sprintf("%v", value), query), true
	}
}

// stripQueryEcho 去掉错误文案里回显的用户查询（大小写不敏感）：只在查询作为
// 完整词出现时删除，避免短查询（如 "q"）掏空 insufficient_quota 这类机器码。
// 全程按 rune 比较与切片：部分字符的小写会改变字节长度（如 U+023A Ⱥ 的小写
// U+2C65 ⱥ 由 2 字节变 3 字节），按 lower 文本的字节偏移切原文会越界。
//
// 上游常把查询拼进 URL 再回显，那时它呈现的是编码形态（%20 / + / %E5%8C%97），
// 与请求里的原文不同形，整词剥离一条也删不掉，所以原文剥离之后再过一遍编码形态
// （见 stripQueryEchoEncoded）。
func stripQueryEcho(text, query string) string {
	query = strings.TrimSpace(query)
	if query == "" || text == "" {
		return text
	}
	textRunes := []rune(text)
	queryRunes := []rune(query)
	if len(queryRunes) == 0 {
		return text
	}
	var out strings.Builder
	cursor := 0
	for cursor < len(textRunes) {
		match := -1
		for start := cursor; start+len(queryRunes) <= len(textRunes); start++ {
			if !runesEqualFold(textRunes[start:start+len(queryRunes)], queryRunes) {
				continue
			}
			if (start == 0 || !isWordRune(textRunes[start-1])) &&
				(start+len(queryRunes) == len(textRunes) || !isWordRune(textRunes[start+len(queryRunes)])) {
				match = start
				break
			}
		}
		if match < 0 {
			break
		}
		out.WriteString(string(textRunes[cursor:match]))
		out.WriteString(" ")
		cursor = match + len(queryRunes)
	}
	out.WriteString(string(textRunes[cursor:]))
	return stripQueryEchoEncoded(out.String(), query)
}

// stripQueryEchoEncoded removes the percent-encoded shapes of the query. Both
// escape styles appear in upstream messages: url.QueryEscape writes a space as
// '+', while a path-style escape writes %20, and the hex digits of a UTF-8 byte
// are upper case in some upstreams and lower case in others (hence the fold
// comparison). Only shapes that actually differ from the raw query are removed
// here - a query that escapes to itself stays governed by the whole-word rule
// above, so a single-letter query still cannot hollow out a machine code.
//
// Still uncovered: a query that the upstream echoed only partially encoded
// (spaces literal, non-ASCII escaped, or the reverse) does not match either
// whole-string shape and leaves its residue. Removing per-word escapes would
// also delete ordinary words, so the gap is left open rather than guessed at.
func stripQueryEchoEncoded(text, query string) string {
	for _, variant := range queryEchoEncodedVariants(query) {
		text = removeRunesFold(text, variant)
	}
	return text
}

func queryEchoEncodedVariants(query string) []string {
	plusEscaped := url.QueryEscape(query)
	variants := make([]string, 0, 2)
	for _, variant := range []string{plusEscaped, strings.ReplaceAll(plusEscaped, "+", "%20")} {
		if variant == "" || variant == query {
			continue
		}
		variants = append(variants, variant)
	}
	return variants
}

// removeRunesFold deletes every case-insensitive occurrence of literal. It walks
// runes rather than a lowered byte copy so a lowering that changes byte length
// cannot misalign the slice.
func removeRunesFold(text, literal string) string {
	source := []rune(text)
	target := []rune(literal)
	if len(source) == 0 || len(target) == 0 {
		return text
	}
	var out strings.Builder
	for index := 0; index < len(source); {
		if index+len(target) <= len(source) && runesEqualFold(source[index:index+len(target)], target) {
			out.WriteString(" ")
			index += len(target)
			continue
		}
		out.WriteRune(source[index])
		index++
	}
	return out.String()
}

func runesEqualFold(left, right []rune) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if unicode.ToLower(left[i]) != unicode.ToLower(right[i]) {
			return false
		}
	}
	return true
}

func isWordRune(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_'
}

// builtinSnippet 把模型文本回答（可能含标签）清洗成摘要（剥离标签、截 300 字）。
func builtinSnippet(text string) string {
	if strings.TrimSpace(text) == "" {
		return ""
	}
	return truncateRunes(strings.Join(strings.Fields(stripHTMLTags(text)), " "), 300)
}

// stripOpenaiTracking 去掉 OpenAI 给引用链接追加的 utm_source=openai 参数。
func stripOpenaiTracking(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	query := parsed.Query()
	if query.Get("utm_source") != "openai" {
		return raw
	}
	query.Del("utm_source")
	parsed.RawQuery = query.Encode()
	return parsed.String()
}

// ---------------------------------------------------------------------------
// openai（Responses API + web_search 工具）
// ---------------------------------------------------------------------------

type openaiProvider struct {
	cfg     ProviderConfig
	timeout time.Duration
}

func newOpenaiProvider(cfg ProviderConfig) (Provider, error) {
	timeout := cfg.Timeout
	if timeout <= 0 || timeout > 45*time.Second {
		timeout = 45 * time.Second
	}
	return &openaiProvider{cfg: cfg, timeout: timeout}, nil
}

func (p *openaiProvider) Name() string { return openaiProviderID }

type responsesAPIResponse struct {
	Output []struct {
		Type    string `json:"type"`
		Content []struct {
			Type        string `json:"type"`
			Text        string `json:"text"`
			Annotations []struct {
				Type  string `json:"type"`
				URL   string `json:"url"`
				Href  string `json:"href"`
				Title string `json:"title"`
			} `json:"annotations"`
		} `json:"content"`
	} `json:"output"`
}

func (p *openaiProvider) Search(ctx context.Context, query string, opt Options) (Response, error) {
	apiKey := lookupCredential(openaiProviderID, p.cfg)
	if apiKey == "" {
		return Response{}, noCredentialFailure(openaiProviderID, p.cfg)
	}
	model := strings.TrimSpace(p.cfg.Model)
	if model == "" {
		model = openaiDefaultModel
	}
	endpoint := appendAPIPath(p.cfg.BaseURL, openaiDefaultBaseURL, "/responses")
	payload := map[string]any{
		"model": model,
		"input": query,
		"tools": []map[string]any{{"type": "web_search"}},
	}
	headers := map[string]string{
		"Content-Type":  "application/json",
		"Authorization": "Bearer " + apiKey,
	}
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	return doJSONBackend(ctx, openaiProviderID, endpoint, payload, headers, func(resp backendResponse) (Response, error) {
		if text, hasError := bodyErrorMap(resp.Body, query); hasError {
			return Response{}, bodyErrorFailure(openaiProviderID, resp.Status, text)
		}
		var parsed responsesAPIResponse
		if err := common.Unmarshal(resp.Body, &parsed); err != nil {
			return Response{}, newProviderError(openaiProviderID, ClassInvalidResponse, resp.Status,
				sanitizeMessage(endpoint, err.Error()))
		}
		var results []Result
		for _, item := range parsed.Output {
			if item.Type != "message" {
				continue
			}
			for _, part := range item.Content {
				snippet := builtinSnippet(part.Text)
				for _, annotation := range part.Annotations {
					if annotation.Type != "url_citation" || annotation.URL == "" {
						continue
					}
					result := Result{
						Title:   annotation.Title,
						URL:     stripOpenaiTracking(annotation.URL),
						Snippet: snippet,
					}
					results = append(results, sanitizeResultTexts(result))
				}
			}
		}
		return Response{Provider: openaiProviderID, Results: dedupeResults(results, opt.MaxResults)}, nil
	})
}

// ---------------------------------------------------------------------------
// gemini（Interactions API + google_search 工具）
// ---------------------------------------------------------------------------

type geminiProvider struct {
	cfg     ProviderConfig
	timeout time.Duration
}

func newGeminiProvider(cfg ProviderConfig) (Provider, error) {
	timeout := cfg.Timeout
	if timeout <= 0 || timeout > 45*time.Second {
		timeout = 45 * time.Second
	}
	return &geminiProvider{cfg: cfg, timeout: timeout}, nil
}

func (p *geminiProvider) Name() string { return geminiProviderID }

type geminiInteractionsResponse struct {
	Steps []struct {
		Type    string `json:"type"`
		Content []struct {
			Type        string `json:"type"`
			Text        string `json:"text"`
			Annotations []struct {
				Type  string `json:"type"`
				URL   string `json:"url"`
				Title string `json:"title"`
			} `json:"annotations"`
		} `json:"content"`
	} `json:"steps"`
}

func (p *geminiProvider) Search(ctx context.Context, query string, opt Options) (Response, error) {
	apiKey := lookupCredential(geminiProviderID, p.cfg)
	if apiKey == "" {
		return Response{}, noCredentialFailure(geminiProviderID, p.cfg)
	}
	model := strings.TrimSpace(p.cfg.Model)
	if model == "" {
		model = geminiDefaultModel
	}
	endpoint := appendAPIPath(p.cfg.BaseURL, geminiDefaultBaseURL, "/interactions")
	payload := map[string]any{
		"model": model,
		"input": query,
		"tools": []map[string]any{{"type": "google_search"}},
	}
	headers := map[string]string{
		"Content-Type":   "application/json",
		"x-goog-api-key": apiKey,
	}
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	return doJSONBackend(ctx, geminiProviderID, endpoint, payload, headers, func(resp backendResponse) (Response, error) {
		if text, hasError := bodyErrorMap(resp.Body, query); hasError {
			return Response{}, bodyErrorFailure(geminiProviderID, resp.Status, text)
		}
		var parsed geminiInteractionsResponse
		if err := common.Unmarshal(resp.Body, &parsed); err != nil {
			return Response{}, newProviderError(geminiProviderID, ClassInvalidResponse, resp.Status,
				sanitizeMessage(endpoint, err.Error()))
		}
		// 模型文本回答丢弃（Answer 不填）；只取 url_citation 注解转结果。
		var results []Result
		for _, step := range parsed.Steps {
			if step.Type != "model_output" {
				continue
			}
			for _, block := range step.Content {
				if block.Type != "text" {
					continue
				}
				snippet := builtinSnippet(block.Text)
				for _, annotation := range block.Annotations {
					if annotation.Type != "url_citation" || annotation.URL == "" {
						continue
					}
					result := Result{
						Title:   annotation.Title,
						URL:     annotation.URL,
						Snippet: snippet,
					}
					results = append(results, sanitizeResultTexts(result))
				}
			}
		}
		return Response{Provider: geminiProviderID, Results: dedupeResults(results, opt.MaxResults)}, nil
	})
}

// ---------------------------------------------------------------------------
// claude（Messages API + web_search_20250305 工具）
// ---------------------------------------------------------------------------

type claudeBuiltinProvider struct {
	cfg     ProviderConfig
	timeout time.Duration
}

func newClaudeProvider(cfg ProviderConfig) (Provider, error) {
	timeout := cfg.Timeout
	if timeout <= 0 || timeout > 45*time.Second {
		timeout = 45 * time.Second
	}
	return &claudeBuiltinProvider{cfg: cfg, timeout: timeout}, nil
}

func (p *claudeBuiltinProvider) Name() string { return claudeProviderID }

type claudeBuiltinResponse struct {
	Content []struct {
		Type      string `json:"type"`
		Citations []struct {
			Type  string `json:"type"`
			URL   string `json:"url"`
			Title string `json:"title"`
		} `json:"citations"`
		Content []struct {
			Type    string `json:"type"`
			URL     string `json:"url"`
			Title   string `json:"title"`
			PageAge string `json:"page_age"`
		} `json:"content"`
	} `json:"content"`
}

func (p *claudeBuiltinProvider) Search(ctx context.Context, query string, opt Options) (Response, error) {
	apiKey := lookupCredential(claudeProviderID, p.cfg)
	if apiKey == "" {
		return Response{}, noCredentialFailure(claudeProviderID, p.cfg)
	}
	model := strings.TrimSpace(p.cfg.Model)
	if model == "" {
		model = claudeDefaultModel
	}
	endpoint := appendAPIPath(p.cfg.BaseURL, claudeDefaultBaseURL, "/messages")
	payload := map[string]any{
		"model":      model,
		"max_tokens": 1024,
		"messages":   []map[string]any{{"role": "user", "content": query}},
		"tools": []map[string]any{{
			"type":     "web_search_20250305",
			"name":     "web_search",
			"max_uses": 5,
		}},
	}
	headers := map[string]string{
		"Content-Type":      "application/json",
		"x-api-key":         apiKey,
		"anthropic-version": "2023-06-01",
	}
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	return doJSONBackend(ctx, claudeProviderID, endpoint, payload, headers, func(resp backendResponse) (Response, error) {
		if text, hasError := bodyErrorMap(resp.Body, query); hasError {
			return Response{}, bodyErrorFailure(claudeProviderID, resp.Status, text)
		}
		var parsed claudeBuiltinResponse
		if err := common.Unmarshal(resp.Body, &parsed); err != nil {
			return Response{}, newProviderError(claudeProviderID, ClassInvalidResponse, resp.Status,
				sanitizeMessage(endpoint, err.Error()))
		}
		var results []Result
		for _, block := range parsed.Content {
			if block.Type == "web_search_tool_result" {
				for _, hit := range block.Content {
					if hit.Type != "web_search_result" || hit.URL == "" {
						continue
					}
					item := Result{Title: hit.Title, URL: hit.URL, Date: hit.PageAge}
					results = append(results, sanitizeResultTexts(item))
				}
			}
			if block.Type == "text" {
				for _, citation := range block.Citations {
					if citation.Type != "web_search_result_location" || citation.URL == "" {
						continue
					}
					item := Result{Title: citation.Title, URL: citation.URL}
					results = append(results, sanitizeResultTexts(item))
				}
			}
		}
		return Response{Provider: claudeProviderID, Results: dedupeResults(results, opt.MaxResults)}, nil
	})
}

// ---------------------------------------------------------------------------
// grok（xAI Responses API + x_search 工具）
// ---------------------------------------------------------------------------

type grokProvider struct {
	cfg     ProviderConfig
	timeout time.Duration
}

func newGrokProvider(cfg ProviderConfig) (Provider, error) {
	timeout := cfg.Timeout
	if timeout <= 0 || timeout > 45*time.Second {
		timeout = 45 * time.Second
	}
	return &grokProvider{cfg: cfg, timeout: timeout}, nil
}

func (p *grokProvider) Name() string { return grokProviderID }

func (p *grokProvider) Search(ctx context.Context, query string, opt Options) (Response, error) {
	apiKey := lookupCredential(grokProviderID, p.cfg)
	if apiKey == "" {
		return Response{}, noCredentialFailure(grokProviderID, p.cfg)
	}
	model := strings.TrimSpace(p.cfg.Model)
	if model == "" {
		model = grokDefaultModel
	}
	endpoint := appendAPIPath(p.cfg.BaseURL, grokDefaultBaseURL, "/responses")
	payload := map[string]any{
		"model": model,
		"input": query,
		"tools": []map[string]any{{"type": "x_search"}},
	}
	headers := map[string]string{
		"Content-Type":  "application/json",
		"Authorization": "Bearer " + apiKey,
	}
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	return doJSONBackend(ctx, grokProviderID, endpoint, payload, headers, func(resp backendResponse) (Response, error) {
		if text, hasError := bodyErrorMap(resp.Body, query); hasError {
			return Response{}, bodyErrorFailure(grokProviderID, resp.Status, text)
		}
		var parsed responsesAPIResponse
		if err := common.Unmarshal(resp.Body, &parsed); err != nil {
			return Response{}, newProviderError(grokProviderID, ClassInvalidResponse, resp.Status,
				sanitizeMessage(endpoint, err.Error()))
		}
		var results []Result
		for _, item := range parsed.Output {
			for _, part := range item.Content {
				for _, annotation := range part.Annotations {
					rawURL := annotation.URL
					if rawURL == "" {
						rawURL = annotation.Href
					}
					if rawURL == "" {
						continue
					}
					entry := Result{Title: annotation.Title, URL: rawURL}
					results = append(results, sanitizeResultTexts(entry))
				}
			}
		}
		return Response{Provider: grokProviderID, Results: dedupeResults(results, opt.MaxResults)}, nil
	})
}
