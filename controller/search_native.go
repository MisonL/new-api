// 通道 D：网关原生搜索 API（方案 v2.4 §3.3/§3.9.8/§3.9.9）。
//
// 全部端点：TokenAuth + SearchEndpointRateLimit（中间件链在 router/search-router.go），
// 64KB 请求体上限（handler 内 http.MaxBytesReader + ReadAllWithLimit），不挂
// Distribute。enable_search_api 总开关关闭时返回 404 JSON（不落 SPA HTML）；
// fetch 另需 allow_fetch，video 另需 enable_video_search。错误信封统一
// {"error":{"message":"...","type":"search_backend_error"}}。UsingGroup=="auto"
// 显式 400（auto 需要模型路由解析，无法定价）。计费按 M2：每成功请求 1 次，
// 失败退款；manual 不计费。
package controller

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayhelper "github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/service"
	search "github.com/QuantumNous/new-api/service/search"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
)

// searchBillingModelName 是通道 D 的固定计费模型名（方案 §M2：无客户端 model，
// tool:model 前缀价可覆盖 search:*）。
const searchBillingModelName = "search:native"

// searchMaxBodyBytes 是通道 D 请求体上限（解压后大小）。
const searchMaxBodyBytes int64 = 64 << 10

const searchBackendErrorType = "search_backend_error"

func writeSearchError(c *gin.Context, status int, message string) {
	c.JSON(status, gin.H{
		"error": gin.H{
			"message": message,
			"type":    searchBackendErrorType,
		},
	})
}

// readSearchJSONBody 读取并解析通道 D 请求体：64KB 硬上限，失败时写出错误并
// 返回 false。
func readSearchJSONBody(c *gin.Context, v any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, searchMaxBodyBytes)
	raw, err := common.ReadAllWithLimit(c.Request.Body, searchMaxBodyBytes)
	if err != nil {
		writeSearchError(c, http.StatusRequestEntityTooLarge, "request body exceeds 64KB limit")
		return false
	}
	if len(raw) == 0 {
		writeSearchError(c, http.StatusBadRequest, "request body is required")
		return false
	}
	if err := common.Unmarshal(raw, v); err != nil {
		writeSearchError(c, http.StatusBadRequest, "invalid JSON request body: "+err.Error())
		return false
	}
	return true
}

// prepareSearchEndpoint 准备通道 A/D 请求的公共前置：总开关与分开关检查、
// relayInfo 构造、auto 组 400、价格快照与预扣。count 是本次请求的计费单位数
// （通道 A 的 Codex 多查询按条数，其余为 1）。失败时已写出错误响应。
func prepareSearchEndpoint(c *gin.Context, gate func(*operation_setting.SearchSetting) bool, count int) (*operation_setting.SearchSetting, *service.SearchPriceSnapshot, int, *relaycommon.RelayInfo, bool) {
	settings := operation_setting.GetSearchSetting()
	// search_setting.enabled 是所有搜索端点与边车钩子的总开关（方案 §3.3），
	// 关闭时一律 404，不依赖分开关。
	if !settings.Enabled || !gate(&settings) {
		writeSearchError(c, http.StatusNotFound, "not found")
		return nil, nil, 0, nil, false
	}
	relayInfo := relaycommon.GenRelayInfoSearch(c)
	if common.IsAutoGroup(relayInfo.UsingGroup) {
		writeSearchError(c, http.StatusBadRequest,
			"using group auto requires model routing and cannot be priced for native search endpoints; use a concrete group")
		return nil, nil, 0, nil, false
	}
	groupRatioInfo := relayhelper.HandleGroupRatio(c, relayInfo)
	snapshot, err := service.NewSearchPriceSnapshot(settings.BillingToolName, searchBillingModelName, groupRatioInfo.GroupRatio)
	if err != nil {
		writeSearchError(c, http.StatusInternalServerError,
			"search billing price is not configured: "+err.Error())
		return nil, nil, 0, nil, false
	}
	quota, err := service.ComputeSearchQuota(snapshot, count)
	if err != nil {
		writeSearchError(c, http.StatusInternalServerError, "search quota computation failed: "+err.Error())
		return nil, nil, 0, nil, false
	}
	if apiErr := service.ReserveSearchQuota(c, relayInfo, quota); apiErr != nil {
		writeSearchError(c, apiErr.StatusCode, apiErr.Error())
		return nil, nil, 0, nil, false
	}
	return &settings, &snapshot, quota, relayInfo, true
}

// prepareSearchNative 是通道 D 的公共前置（enable_search_api，单次计费）。
func prepareSearchNative(c *gin.Context) (*operation_setting.SearchSetting, *service.SearchPriceSnapshot, int, *relaycommon.RelayInfo, bool) {
	return prepareSearchEndpoint(c, func(s *operation_setting.SearchSetting) bool { return s.EnableSearchAPI }, 1)
}

// refundAndSettleFailure 在 Provider 执行阶段失败时退款并返回 502。
func refundAndSettleFailure(c *gin.Context, relayInfo *relaycommon.RelayInfo, err error) {
	service.RefundSearchQuota(c, relayInfo)
	writeSearchError(c, http.StatusBadGateway, "search backend failed: "+err.Error())
}

func settleSearchOne(c *gin.Context, relayInfo *relaycommon.RelayInfo, snapshot *service.SearchPriceSnapshot, provider string, quota int) {
	_, settleErr := service.SettleSearchQuota(c, relayInfo, service.SearchSettleRequest{
		Snapshot:       *snapshot,
		ReservedQuota:  quota,
		ActualQuota:    quota,
		RequestedCount: 1,
		OkCount:        1,
		Provider:       provider,
	})
	if settleErr != nil {
		// 结算错误已按对账路径落日志，不影响已写出的成功响应。
		logger.LogError(c, "search settle error: "+settleErr.Error())
	}
}

// cacheScopeForUser 返回按用户隔离的缓存 scope；缓存关闭时为空（禁用）。
func cacheScopeForUser(settings *operation_setting.SearchSetting, relayInfo *relaycommon.RelayInfo) string {
	if !settings.CacheEnabled {
		return ""
	}
	return fmt.Sprintf("user:%d", relayInfo.UserId)
}

// ---------------------------------------------------------------------------
// POST /v1/search
// ---------------------------------------------------------------------------

type searchAPIRequest struct {
	Query          string   `json:"query"`
	MaxResults     int      `json:"max_results"`
	TimeRange      string   `json:"time_range"`
	Engine         string   `json:"engine"`
	Engines        []string `json:"engines"`
	Language       string   `json:"language"`
	AllowedDomains []string `json:"allowed_domains"`
	BlockedDomains []string `json:"blocked_domains"`
}

type searchAPIResponse struct {
	Provider  string          `json:"provider"`
	Results   []search.Result `json:"results"`
	Answer    string          `json:"answer,omitempty"`
	Note      string          `json:"note,omitempty"`
	Truncated bool            `json:"truncated,omitempty"`
	Cache     string          `json:"cache,omitempty"`
}

func SearchHandler(c *gin.Context) {
	settings, snapshot, quota, relayInfo, ok := prepareSearchNative(c)
	if !ok {
		return
	}
	var req searchAPIRequest
	if !readSearchJSONBody(c, &req) {
		service.RefundSearchQuota(c, relayInfo)
		return
	}
	query := strings.TrimSpace(req.Query)
	if query == "" {
		service.RefundSearchQuota(c, relayInfo)
		writeSearchError(c, http.StatusBadRequest, "query is required")
		return
	}
	opt := search.Options{
		MaxResults:     req.MaxResults,
		Language:       req.Language,
		TimeRange:      req.TimeRange,
		AllowedDomains: req.AllowedDomains,
		BlockedDomains: req.BlockedDomains,
	}
	response, cacheStatus, err := search.SearchWithChain(c.Request.Context(), query, opt, search.ChainRequest{
		Preferred:  settings.Provider,
		Engine:     req.Engine,
		Engines:    req.Engines,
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
	c.JSON(http.StatusOK, searchAPIResponse{
		Provider:  response.Provider,
		Results:   response.Results,
		Answer:    response.Answer,
		Note:      response.Note,
		Truncated: response.Truncated,
		Cache:     string(cacheStatus),
	})
}

// ---------------------------------------------------------------------------
// POST /v1/search/platform
// ---------------------------------------------------------------------------

type searchPlatformRequest struct {
	Platform   string `json:"platform"`
	Query      string `json:"query"`
	MaxResults int    `json:"max_results"`
}

type searchPlatformResponse struct {
	Platform string          `json:"platform"`
	Results  []search.Result `json:"results"`
	Note     string          `json:"note,omitempty"`
}

func SearchPlatformHandler(c *gin.Context) {
	settings, snapshot, quota, relayInfo, ok := prepareSearchNative(c)
	if !ok {
		return
	}
	var req searchPlatformRequest
	if !readSearchJSONBody(c, &req) {
		service.RefundSearchQuota(c, relayInfo)
		return
	}
	platform := strings.ToLower(strings.TrimSpace(req.Platform))
	query := strings.TrimSpace(req.Query)
	if query == "" {
		service.RefundSearchQuota(c, relayInfo)
		writeSearchError(c, http.StatusBadRequest, "query is required")
		return
	}
	if !search.IsKnownPlatform(platform) {
		service.RefundSearchQuota(c, relayInfo)
		writeSearchError(c, http.StatusBadRequest, fmt.Sprintf("unknown platform %q", platform))
		return
	}
	if !platformEnabled(settings.Platforms, platform) {
		service.RefundSearchQuota(c, relayInfo)
		writeSearchError(c, http.StatusBadRequest,
			fmt.Sprintf("platform %q is not enabled in search_setting.platforms", platform))
		return
	}
	opt := search.Options{MaxResults: req.MaxResults, Language: settings.Language}
	response, err := search.SearchPlatform(c.Request.Context(), platform, query, opt)
	if err != nil {
		refundAndSettleFailure(c, relayInfo, err)
		return
	}
	settleSearchOne(c, relayInfo, snapshot, response.Provider, quota)
	c.JSON(http.StatusOK, searchPlatformResponse{
		Platform: platform,
		Results:  response.Results,
		Note:     response.Note,
	})
}

func platformEnabled(allowed []string, platform string) bool {
	for _, id := range allowed {
		if strings.ToLower(strings.TrimSpace(id)) == platform {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// POST /v1/search/video
// ---------------------------------------------------------------------------

type searchVideoRequest struct {
	Query      string `json:"query"`
	Source     string `json:"source"`
	MaxResults int    `json:"max_results"`
}

type searchVideoResponse struct {
	Provider string          `json:"provider"`
	Results  []search.Result `json:"results"`
	Note     string          `json:"note,omitempty"`
}

func SearchVideoHandler(c *gin.Context) {
	settings, snapshot, quota, relayInfo, ok := prepareSearchNative(c)
	if !ok {
		return
	}
	if !settings.EnableVideoSearch {
		service.RefundSearchQuota(c, relayInfo)
		writeSearchError(c, http.StatusNotFound, "not found")
		return
	}
	var req searchVideoRequest
	if !readSearchJSONBody(c, &req) {
		service.RefundSearchQuota(c, relayInfo)
		return
	}
	query := strings.TrimSpace(req.Query)
	if query == "" {
		service.RefundSearchQuota(c, relayInfo)
		writeSearchError(c, http.StatusBadRequest, "query is required")
		return
	}
	opt := search.Options{MaxResults: req.MaxResults, Language: settings.Language}
	response, err := search.SearchVideos(c.Request.Context(), query, req.Source, opt)
	if err != nil {
		refundAndSettleFailure(c, relayInfo, err)
		return
	}
	settleSearchOne(c, relayInfo, snapshot, response.Provider, quota)
	c.JSON(http.StatusOK, searchVideoResponse{
		Provider: response.Provider,
		Results:  response.Results,
		Note:     response.Note,
	})
}

// ---------------------------------------------------------------------------
// POST /v1/search/fetch
// ---------------------------------------------------------------------------

type searchFetchRequest struct {
	URL      string `json:"url"`
	Selector string `json:"selector"`
	Fields   string `json:"fields"`
	Mode     string `json:"mode"`
	MaxChars int    `json:"max_chars"`
}

func SearchFetchHandler(c *gin.Context) {
	settings, snapshot, quota, relayInfo, ok := prepareSearchNative(c)
	if !ok {
		return
	}
	if !settings.AllowFetch {
		service.RefundSearchQuota(c, relayInfo)
		writeSearchError(c, http.StatusNotFound, "not found")
		return
	}
	var req searchFetchRequest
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

	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode != "" && mode != "markdown" && mode != "text" {
		service.RefundSearchQuota(c, relayInfo)
		writeSearchError(c, http.StatusBadRequest, "mode must be markdown or text")
		return
	}

	// Cookie 表按组门控：fetch_cookie_enabled=true 且目标 host 命中条目但用户组
	// 不在 fetch_cookie_groups 时返回 403，不静默降级为无 Cookie 抓取。
	cookieMap := ""
	if settings.FetchCookieEnabled && settings.FetchCookieMapEnv != "" {
		table := search.ReadFetchCookieMapEnv(settings.FetchCookieMapEnv)
		if table != "" {
			if !cookieGroupAllowed(settings, relayInfo.UsingGroup) && cookieTableMatchesURL(table, rawURL) {
				service.RefundSearchQuota(c, relayInfo)
				writeSearchError(c, http.StatusForbidden,
					"fetch cookie table applies to this host but your group is not allowed by fetch_cookie_groups")
				return
			}
			if cookieGroupAllowed(settings, relayInfo.UsingGroup) {
				cookieMap = table
			}
		}
	}

	opt := search.FetchOptions{
		Selector:     req.Selector,
		Fields:       req.Fields,
		Mode:         mode,
		MaxChars:     req.MaxChars,
		AllowPrivate: settings.FetchAllowPrivate,
		CookieMap:    cookieMap,
		UserAgent:    settings.FetchUserAgent,
		Referer:      settings.FetchReferer,
	}
	fetchCtx, cancel := context.WithTimeout(c.Request.Context(), time.Duration(settings.FetchTimeoutMs)*time.Millisecond)
	defer cancel()
	result, err := search.Fetch(fetchCtx, rawURL, opt)
	if err != nil {
		service.RefundSearchQuota(c, relayInfo)
		writeSearchError(c, http.StatusBadGateway, "fetch failed: "+err.Error())
		return
	}
	settleSearchOne(c, relayInfo, snapshot, "fetch", quota)
	c.JSON(http.StatusOK, result)
}

func cookieGroupAllowed(settings *operation_setting.SearchSetting, usingGroup string) bool {
	for _, group := range settings.FetchCookieGroups {
		if strings.TrimSpace(group) == usingGroup {
			return true
		}
	}
	return false
}

func cookieTableMatchesURL(table, rawURL string) bool {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Hostname() == "" {
		return false
	}
	return search.CookieTableMatchesHost(table, parsed.Hostname())
}

// ---------------------------------------------------------------------------
// GET /v1/search/manual（不计费）
// ---------------------------------------------------------------------------

func SearchManualHandler(c *gin.Context) {
	settings := operation_setting.GetSearchSetting()
	if !settings.Enabled || !settings.EnableSearchAPI {
		writeSearchError(c, http.StatusNotFound, "not found")
		return
	}
	topic := strings.ToLower(strings.TrimSpace(c.Query("topic")))
	if topic == "" {
		topic = "list"
	}
	if topic == "engines" {
		// 公开端点不返回引擎清单：避免向任意 token 暴露后端部署。
		writeSearchError(c, http.StatusNotFound, "not found")
		return
	}
	if topic == "list" {
		c.JSON(http.StatusOK, gin.H{"topic": "list", "text": search.ManualListText()})
		return
	}
	if search.IsManualToolTopic(topic) {
		text, err := search.ManualToolText(topic)
		if err != nil {
			writeSearchError(c, http.StatusNotFound, "not found")
			return
		}
		c.JSON(http.StatusOK, gin.H{"topic": topic, "text": text})
		return
	}
	text, err := search.ManualStaticText(topic)
	if err != nil {
		writeSearchError(c, http.StatusNotFound, "unknown topic; use topic=list to enumerate")
		return
	}
	c.JSON(http.StatusOK, gin.H{"topic": topic, "text": text})
}

// ---------------------------------------------------------------------------
// 管理端：POST /api/option/search/test、POST /api/option/search/probe、
// GET /api/option/search/manual（RootAuth，router/api-router.go 注册）
// ---------------------------------------------------------------------------

func SearchEngineTestHandler(c *gin.Context) {
	var req struct {
		Engines    []string `json:"engines"`
		Query      string   `json:"query"`
		TimeRange  string   `json:"time_range"`
		MaxResults int      `json:"max_results"`
	}
	if err := common.UnmarshalBodyReusable(c, &req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid JSON body: " + err.Error()})
		return
	}
	results := search.RunEngineTests(c.Request.Context(), search.EngineTestRequest{
		Engines:    req.Engines,
		Query:      req.Query,
		TimeRange:  req.TimeRange,
		MaxResults: req.MaxResults,
	})
	// 应用日志记 admin 用户 ID、引擎列表与状态，不写 query 原文。
	statuses := make([]string, 0, len(results))
	for _, result := range results {
		statuses = append(statuses, result.Engine+"="+result.Status)
	}
	logger.LogInfo(c, fmt.Sprintf("search engine test: adminId %d engines [%s]",
		c.GetInt("id"), strings.Join(statuses, ", ")))
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"results": results}})
}

func SearchProbeHandler(c *gin.Context) {
	var req struct {
		URLs []string `json:"urls"`
	}
	if err := common.UnmarshalBodyReusable(c, &req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid JSON body: " + err.Error()})
		return
	}
	results, err := search.ProbeInstances(c.Request.Context(), req.URLs)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"results": results}})
}

func SearchAdminManualHandler(c *gin.Context) {
	topic := strings.ToLower(strings.TrimSpace(c.Query("topic")))
	if topic == "" || topic == "list" {
		list := append([]string{}, search.ManualStaticTopicIDs()...)
		list = append(list, "engines")
		c.JSON(http.StatusOK, gin.H{"topic": "list", "text": search.ManualListText() +
			"\nAdmin-only topic: engines."})
		return
	}
	if topic == "engines" {
		view := buildEnabledEnginesView()
		c.JSON(http.StatusOK, gin.H{"topic": "engines", "text": search.ManualEnginesText(view)})
		return
	}
	if search.IsManualToolTopic(topic) {
		text, err := search.ManualToolText(topic)
		if err != nil {
			c.JSON(http.StatusNotFound, gin.H{"success": false, "message": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"topic": topic, "text": text})
		return
	}
	text, err := search.ManualStaticText(topic)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "unknown topic"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"topic": topic, "text": text})
}

// buildEnabledEnginesView 从当前配置构建管理端 engines 主题的视图。
// 缺 key 的启用后端计入 HiddenUnusableCount（只报数量不列 id）。
func buildEnabledEnginesView() search.EnabledEnginesView {
	settings := operation_setting.GetSearchSetting()
	enabled := map[string]bool{}
	if normalized := strings.ToLower(strings.TrimSpace(settings.Provider)); normalized != "" {
		enabled[normalized] = true
	}
	for _, id := range settings.ProviderOrder {
		if normalized := strings.ToLower(strings.TrimSpace(id)); normalized != "" {
			enabled[normalized] = true
		}
	}
	for _, id := range settings.ExplicitEngineAllowlist {
		if normalized := strings.ToLower(strings.TrimSpace(id)); normalized != "" {
			enabled[normalized] = true
		}
	}

	view := search.EnabledEnginesView{}
	for _, id := range operation_setting.AllProviderIDs() {
		if !enabled[id] {
			continue
		}
		view.Usable = append(view.Usable, id)
		if search.IsExplicitOnlyProvider(id) {
			view.ExplicitOnly = append(view.ExplicitOnly, id)
		} else {
			view.Enabled = append(view.Enabled, id)
		}
		if envName := search.MissingCredentialEnv(id); envName != "" {
			view.HiddenUnusableCount++
		}
	}
	for _, id := range search.FreeProviderIDs {
		if enabled[id] && search.MissingCredentialEnv(id) == "" {
			view.Free = append(view.Free, id)
		}
	}
	return view
}
