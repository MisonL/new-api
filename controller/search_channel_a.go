// 通道 A：三组显式端点（方案 v2.4 §3.3，验收清单第 3-6 条）。
//
//   - Kimi：POST /coding/v1/search、POST /coding/v1/fetch（enable_coding_endpoints）
//   - Codex standalone：POST /v1/alpha/search（enable_codex_standalone，逐条
//     search_query 计费，部分成功按成功条数结算）
//   - Claude Code CCR：POST /v1/code/sessions/{id}/worker/web-search|web-fetch
//     （enable_worker_endpoints）
//
// 统一约定同通道 D：总开关 search_setting.enabled、TokenAuth + SW 限流（router
// 挂载）、64KB 请求体、不挂 Distribute、UsingGroup=auto 显式 400、预扣/退款/
// 四条腿结算。fetch 内核统一走 search.Fetch，不复制第二份 SSRF 逻辑。
package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/service"
	search "github.com/QuantumNous/new-api/service/search"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
)

// channelFetchTimeoutDefault 是通道 A fetch 的兜底超时。
const channelFetchTimeoutDefault = 15000

// sanitizeFieldForLog 截断要进日志的用户字段（查询原文不入日志）。
func sanitizeFieldForLog(value string) string {
	if len(value) > 64 {
		return value[:64] + "..."
	}
	return value
}

// runChannelFetch 统一通道 A 的抓取语义：settings 驱动 UA/Referer/allow_private/
// 超时与 Cookie 组门控（与通道 D 同一策略：命中条目但组不允许时拒绝，不静默
// 降级为无 Cookie）。
func runChannelFetch(c *gin.Context, settings *operation_setting.SearchSetting, rawURL string) (*search.FetchResult, error) {
	timeoutMs := settings.FetchTimeoutMs
	if timeoutMs <= 0 {
		timeoutMs = channelFetchTimeoutDefault
	}
	opt := search.FetchOptions{
		AllowPrivate: settings.FetchAllowPrivate,
		UserAgent:    settings.FetchUserAgent,
		Referer:      settings.FetchReferer,
	}
	if settings.FetchCookieEnabled && settings.FetchCookieMapEnv != "" {
		table := search.ReadFetchCookieMapEnv(settings.FetchCookieMapEnv)
		if table != "" {
			usingGroup := common.GetContextKeyString(c, constant.ContextKeyUsingGroup)
			allowed := false
			for _, group := range settings.FetchCookieGroups {
				if strings.TrimSpace(group) == usingGroup {
					allowed = true
					break
				}
			}
			if !allowed && cookieTableMatchesURL(table, rawURL) {
				return nil, errors.New("fetch cookie table applies to this host but your group is not allowed by fetch_cookie_groups")
			}
			if allowed {
				opt.CookieMap = table
			}
		}
	}
	fetchCtx, cancel := context.WithTimeout(c.Request.Context(), time.Duration(timeoutMs)*time.Millisecond)
	defer cancel()
	return search.Fetch(fetchCtx, rawURL, opt)
}

// ---------------------------------------------------------------------------
// Kimi：/coding/v1/search 与 /coding/v1/fetch
// ---------------------------------------------------------------------------

type kimiSearchRequest struct {
	TextQuery  string `json:"text_query"`
	SearchMode string `json:"search_mode"`
}

type kimiSearchResult struct {
	SiteName string `json:"site_name,omitempty"`
	Title    string `json:"title"`
	URL      string `json:"url"`
	Snippet  string `json:"snippet,omitempty"`
	Date     string `json:"date,omitempty"`
}

func searchResultToKimi(item search.Result) kimiSearchResult {
	return kimiSearchResult{
		SiteName: item.SiteName,
		Title:    item.Title,
		URL:      item.URL,
		Snippet:  item.Snippet,
		Date:     item.Date,
	}
}

// CodingSearchHandler 是 Kimi CLI 的 /coding/v1/search。成功必须恰好 HTTP 200；
// search_mode 接受但只支持默认语义（未知取值忽略并记日志，不 400）。
func CodingSearchHandler(c *gin.Context) {
	settings, snapshot, quota, relayInfo, ok := prepareSearchEndpoint(c, func(s *operation_setting.SearchSetting) bool {
		return s.EnableCodingEndpoints
	}, 1)
	if !ok {
		return
	}
	var req kimiSearchRequest
	if !readSearchJSONBody(c, &req) {
		service.RefundSearchQuota(c, relayInfo)
		return
	}
	if mode := strings.TrimSpace(req.SearchMode); mode != "" && mode != "links" {
		logger.LogInfo(c, "kimi search_mode ignored: "+sanitizeFieldForLog(mode))
	}
	query := strings.TrimSpace(req.TextQuery)
	if query == "" {
		service.RefundSearchQuota(c, relayInfo)
		writeSearchError(c, http.StatusBadRequest, "text_query is required")
		return
	}
	opt := search.Options{Language: settings.Language}
	response, _, err := search.SearchWithChain(c.Request.Context(), query, opt, search.ChainRequest{
		Preferred:  settings.Provider,
		CacheScope: cacheScopeForUser(settings, relayInfo),
	})
	if err != nil {
		if errors.Is(err, search.ErrEngineNotAllowed) {
			service.RefundSearchQuota(c, relayInfo)
			writeSearchError(c, http.StatusBadRequest, err.Error())
			return
		}
		refundAndSettleFailure(c, relayInfo, err)
		return
	}
	settleSearchOne(c, relayInfo, snapshot, response.Provider, quota)
	results := make([]kimiSearchResult, 0, len(response.Results))
	for _, item := range response.Results {
		results = append(results, searchResultToKimi(item))
	}
	c.JSON(http.StatusOK, gin.H{"search_results": results})
}

// CodingFetchHandler 是 Kimi CLI 的 /coding/v1/fetch：纯文本 markdown 响应，
// 成功同样必须恰好 HTTP 200（客户端非 200 会回落本地直连抓取）。
func CodingFetchHandler(c *gin.Context) {
	settings, snapshot, quota, relayInfo, ok := prepareSearchEndpoint(c, func(s *operation_setting.SearchSetting) bool {
		return s.EnableCodingEndpoints
	}, 1)
	if !ok {
		return
	}
	var req struct {
		URL string `json:"url"`
	}
	if !readSearchJSONBody(c, &req) {
		service.RefundSearchQuota(c, relayInfo)
		return
	}
	rawURL := strings.TrimSpace(req.URL)
	if rawURL == "" {
		service.RefundSearchQuota(c, relayInfo)
		writeSearchError(c, http.StatusBadRequest, "url is required")
		return
	}
	result, err := runChannelFetch(c, settings, rawURL)
	if err != nil {
		service.RefundSearchQuota(c, relayInfo)
		writeSearchError(c, http.StatusBadGateway, "fetch failed: "+err.Error())
		return
	}
	settleSearchOne(c, relayInfo, snapshot, "fetch", quota)
	body := result.Markdown
	if body == "" {
		body = result.Text
	}
	c.Data(http.StatusOK, "text/markdown; charset=utf-8", []byte(body))
}

// ---------------------------------------------------------------------------
// Codex standalone：/v1/alpha/search
// ---------------------------------------------------------------------------

// codexSearchQueryLimit 是单次 search_query 上限（codex 0.177.4 文案）。
const codexSearchQueryLimit = 4

type codexSearchQuery struct {
	Q       string   `json:"q"`
	Recency int      `json:"recency"`
	Domains []string `json:"domains"`
}

type codexSearchRequest struct {
	ID     string `json:"id"`
	Model  string `json:"model"`
	Stream bool   `json:"stream"`
	// Commands 是按命令名索引的对象（二进制错误串：search commands schema
	// must be an object），不是 [{type,query}] 数组。json.RawMessage 只作类型
	// 引用，实际解码走 common.Unmarshal。
	Commands map[string]json.RawMessage `json:"commands"`
}

type codexSearchResponse struct {
	Output  string          `json:"output"`
	Results []search.Result `json:"results"`
}

// codexRecencyToOptions 把 codex 的 recency 数值近似到固定档（值语义未确证，
// 按"天"解释并记 note：<=1 day、<=7 week、<=30 month、其余 year）。
func codexRecencyToOptions(recency int) (string, string) {
	if recency <= 0 {
		return "", ""
	}
	switch {
	case recency <= 1:
		return "day", "recency approximated to day"
	case recency <= 7:
		return "week", "recency approximated to week"
	case recency <= 30:
		return "month", "recency approximated to month"
	default:
		return "year", "recency approximated to year"
	}
}

// CodexSearchHandler 是 Codex standalone 的 /v1/alpha/search：commands.search_query
// 逐条搜索并计费（上限 4 条），单条失败停止后续并返回含失败序号的错误，已成功
// 部分照常结算（M2 部分成功语义）；未知命令 501。
func CodexSearchHandler(c *gin.Context) {
	// 需要先解析请求才能知道计费条数：开关与 auto 组检查放在条数确定之后做预扣，
	// 但总开关/分组校验必须先于任何上游调用。这里先做只读检查。
	settings := operation_setting.GetSearchSetting()
	if !settings.Enabled || !settings.EnableCodexStandalone {
		writeSearchError(c, http.StatusNotFound, "not found")
		return
	}
	var req codexSearchRequest
	if !readSearchJSONBody(c, &req) {
		return
	}
	// 未知命令：除 search_query 外的任何非空命令都返回 501（客户端据此降级）。
	unsupported := make([]string, 0, len(req.Commands))
	for name, raw := range req.Commands {
		if name == "search_query" {
			continue
		}
		trimmed := strings.TrimSpace(string(raw))
		if trimmed != "" && trimmed != "null" && trimmed != "[]" && trimmed != "{}" {
			unsupported = append(unsupported, name)
		}
	}
	if len(unsupported) > 0 {
		writeSearchError(c, http.StatusNotImplemented,
			"unsupported search commands: "+strings.Join(unsupported, ", ")+"; only search_query is implemented")
		return
	}
	var queries []codexSearchQuery
	if raw, exists := req.Commands["search_query"]; exists {
		if err := common.Unmarshal(raw, &queries); err != nil {
			writeSearchError(c, http.StatusBadRequest, "commands.search_query must be an array of {q, recency?, domains?}")
			return
		}
	}
	if len(queries) == 0 {
		writeSearchError(c, http.StatusBadRequest, "commands.search_query is required")
		return
	}
	if len(queries) > codexSearchQueryLimit {
		writeSearchError(c, http.StatusBadRequest,
			fmt.Sprintf("at most %d search_query entries per call", codexSearchQueryLimit))
		return
	}
	for _, query := range queries {
		if strings.TrimSpace(query.Q) == "" {
			writeSearchError(c, http.StatusBadRequest, "search_query entries must have a non-empty q")
			return
		}
	}

	_, snapshot, quota, relayInfo, ok := prepareSearchEndpoint(c, func(s *operation_setting.SearchSetting) bool {
		return s.EnableCodexStandalone
	}, len(queries))
	if !ok {
		return
	}

	collected := make([]search.Result, 0, len(queries)*5)
	okCount := 0
	failedIndex := 0
	var failErr error
	notes := make([]string, 0, len(queries))
	var lastProvider string
	for index, item := range queries {
		recency, note := codexRecencyToOptions(item.Recency)
		if note != "" {
			notes = append(notes, note)
		}
		opt := search.Options{
			Language:       settings.Language,
			Recency:        recency,
			AllowedDomains: trimStringList(item.Domains),
		}
		response, _, err := search.SearchWithChain(c.Request.Context(), strings.TrimSpace(item.Q), opt, search.ChainRequest{
			Preferred:  settings.Provider,
			CacheScope: cacheScopeForUser(&settings, relayInfo),
		})
		if err != nil {
			failedIndex = index + 1
			failErr = err
			break
		}
		okCount++
		lastProvider = response.Provider
		collected = append(collected, response.Results...)
	}

	if okCount == 0 {
		service.RefundSearchQuota(c, relayInfo)
		message := "search backend failed"
		if failErr != nil {
			message = "search backend failed: " + failErr.Error()
		}
		writeSearchError(c, http.StatusBadGateway,
			fmt.Sprintf("search_query #%d failed: %s", failedIndex, message))
		return
	}

	// 部分成功：按成功条数换算额度结算，已成功部分不退款（M2）；响应仍返回
	// 含失败序号的错误。
	actualQuota, quotaErr := service.ComputeSearchQuota(*snapshot, okCount)
	if quotaErr != nil {
		actualQuota = quota
	}
	if _, settleErr := service.SettleSearchQuota(c, relayInfo, service.SearchSettleRequest{
		Snapshot:       *snapshot,
		ReservedQuota:  quota,
		ActualQuota:    actualQuota,
		RequestedCount: len(queries),
		OkCount:        okCount,
		Provider:       lastProvider,
	}); settleErr != nil {
		logger.LogError(c, "search settle error: "+settleErr.Error())
	}

	if failErr != nil {
		writeSearchError(c, http.StatusBadGateway,
			fmt.Sprintf("search_query #%d failed: search backend failed: %s", failedIndex, failErr.Error()))
		return
	}
	c.JSON(http.StatusOK, codexSearchResponse{
		Output:  buildCodexOutput(queries, collected, notes),
		Results: collected,
	})
}

// buildCodexOutput 生成面向模型的文本摘要（output 字段）。
func buildCodexOutput(queries []codexSearchQuery, results []search.Result, notes []string) string {
	var builder strings.Builder
	builder.WriteString("Web search results:\n")
	for _, item := range results {
		builder.WriteString("- ")
		if item.Title != "" {
			builder.WriteString(item.Title)
			builder.WriteString(" - ")
		}
		builder.WriteString(item.URL)
		if item.Snippet != "" {
			builder.WriteString("\n  ")
			builder.WriteString(item.Snippet)
		}
		builder.WriteString("\n")
	}
	for _, note := range notes {
		builder.WriteString("Note: ")
		builder.WriteString(note)
		builder.WriteString("\n")
	}
	return builder.String()
}

func trimStringList(items []string) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		if trimmed := strings.TrimSpace(item); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// Claude Code CCR：/v1/code/sessions/{id}/worker/web-search 与 web-fetch
// ---------------------------------------------------------------------------

// ccrErrorTypeRe 是客户端会透传的 error_type 形状（^\\w{1,64}$）。
var ccrErrorTypeRe = regexp.MustCompile(`^\w{1,64}$`)

type ccrSearchRequest struct {
	Query          string   `json:"query"`
	AllowedDomains []string `json:"allowed_domains"`
	BlockedDomains []string `json:"blocked_domains"`
	SearchProfile  string   `json:"search_profile"`
}

type ccrSearchResult struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet,omitempty"`
}

type ccrError struct {
	ErrorType    string `json:"error_type"`
	ErrorMessage string `json:"error_message"`
}

// WorkerSearchHandler 是 CCR 的 web-search。sessionId 不校验存在性（仅作路径
// 参数，不入日志原文）。业务失败返回 HTTP 200 + error 字段（客户端按 error
// 判断，工具协议风格）；参数/鉴权类错误走标准信封。
func WorkerSearchHandler(c *gin.Context) {
	settings, snapshot, quota, relayInfo, ok := prepareSearchEndpoint(c, func(s *operation_setting.SearchSetting) bool {
		return s.EnableWorkerEndpoints
	}, 1)
	if !ok {
		return
	}
	var req ccrSearchRequest
	if !readSearchJSONBody(c, &req) {
		service.RefundSearchQuota(c, relayInfo)
		return
	}
	if profile := strings.TrimSpace(req.SearchProfile); profile != "" {
		logger.LogInfo(c, "ccr search_profile ignored: "+sanitizeFieldForLog(profile))
	}
	query := strings.TrimSpace(req.Query)
	if query == "" {
		service.RefundSearchQuota(c, relayInfo)
		writeSearchError(c, http.StatusBadRequest, "query is required")
		return
	}
	opt := search.Options{
		Language:       settings.Language,
		AllowedDomains: trimStringList(req.AllowedDomains),
		BlockedDomains: trimStringList(req.BlockedDomains),
	}
	response, _, err := search.SearchWithChain(c.Request.Context(), query, opt, search.ChainRequest{
		Preferred:  settings.Provider,
		CacheScope: cacheScopeForUser(settings, relayInfo),
	})
	if err != nil {
		service.RefundSearchQuota(c, relayInfo)
		c.JSON(http.StatusOK, gin.H{
			"results": []search.Result{},
			"error":   ccrErrorFor(err),
		})
		return
	}
	settleSearchOne(c, relayInfo, snapshot, response.Provider, quota)
	results := make([]ccrSearchResult, 0, len(response.Results))
	for _, item := range response.Results {
		results = append(results, ccrSearchResult{Title: item.Title, URL: item.URL, Snippet: item.Snippet})
	}
	c.JSON(http.StatusOK, gin.H{"results": results, "error": nil})
}

// ccrErrorFor 把内部错误映射为 {error_type,error_message}：error_type 必须是
// ^\w{1,64}$ 形状（客户端才透传），失败类别直接作为类型。
func ccrErrorFor(err error) ccrError {
	errorType := "search_error"
	var failure *search.ProviderError
	if errors.As(err, &failure) {
		errorType = strings.ReplaceAll(string(failure.Class), "-", "_")
	}
	if !ccrErrorTypeRe.MatchString(errorType) {
		errorType = "search_error"
	}
	message := err.Error()
	if len([]rune(message)) > 1024 {
		message = string([]rune(message)[:1024])
	}
	return ccrError{ErrorType: errorType, ErrorMessage: message}
}

// WorkerFetchHandler 是 CCR 的 web-fetch：{url, destination_url?, title?, text,
// content_type?, error?}。客户端取 text 为正文，content_type 缺省视为 text/plain。
func WorkerFetchHandler(c *gin.Context) {
	settings, snapshot, quota, relayInfo, ok := prepareSearchEndpoint(c, func(s *operation_setting.SearchSetting) bool {
		return s.EnableWorkerEndpoints
	}, 1)
	if !ok {
		return
	}
	var req struct {
		URL string `json:"url"`
	}
	if !readSearchJSONBody(c, &req) {
		service.RefundSearchQuota(c, relayInfo)
		return
	}
	rawURL := strings.TrimSpace(req.URL)
	if rawURL == "" {
		service.RefundSearchQuota(c, relayInfo)
		writeSearchError(c, http.StatusBadRequest, "url is required")
		return
	}
	result, err := runChannelFetch(c, settings, rawURL)
	if err != nil {
		service.RefundSearchQuota(c, relayInfo)
		c.JSON(http.StatusOK, gin.H{
			"url":   rawURL,
			"text":  "",
			"error": ccrErrorFor(err),
		})
		return
	}
	settleSearchOne(c, relayInfo, snapshot, "fetch", quota)
	text := result.Markdown
	if text == "" {
		text = result.Text
	}
	payload := gin.H{
		"url":  result.URL,
		"text": text,
	}
	if result.FinalURL != "" && result.FinalURL != result.URL {
		payload["destination_url"] = result.FinalURL
	}
	if result.ContentType != "" {
		payload["content_type"] = result.ContentType
	}
	c.JSON(http.StatusOK, payload)
}
