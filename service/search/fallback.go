package search

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

// ---------------------------------------------------------------------------
// 回退链编排（移植 dsh provider.search 链逻辑，§3.9.2/§3.9.3）
// ---------------------------------------------------------------------------

// ChainRequest 是编排层入口的请求参数。CacheScope 只参与缓存键（调用方的用户 ID），
// 绝不传给 Provider。
type ChainRequest struct {
	Preferred  string   // 配置 provider
	Engine     string   // 请求显式 engine（只改变首选，仍按链回退）
	Engines    []string // multi 的显式并发列表
	CacheScope string   // 空 = 禁用缓存
}

// CacheStatus 是通道 D 的 cache 标记来源。
type CacheStatus string

const (
	CacheHit      CacheStatus = "hit"
	CacheMiss     CacheStatus = "miss"
	CacheDisabled CacheStatus = "disabled"
)

// 可注入时间源：冷却与缓存 TTL 都要能在测试里前移，避免真实 sleep。
var (
	clockMu      sync.RWMutex
	clockNowFunc = time.Now
)

func chainNow() time.Time {
	clockMu.RLock()
	fn := clockNowFunc
	clockMu.RUnlock()
	return fn()
}

// setClockForTest 只给测试用，返回还原函数。
func setClockForTest(now func() time.Time) func() {
	clockMu.Lock()
	previous := clockNowFunc
	clockNowFunc = now
	clockMu.Unlock()
	return func() {
		clockMu.Lock()
		clockNowFunc = previous
		clockMu.Unlock()
	}
}

// backendTimeoutDefaults 是单后端默认超时（§3.9.1 表内值）。
//
// 表内明确给出的：searxng 8s、bing/ddg/ddg_lite 12s（HTML 抓取单次）、
// perplexity 25s、deepseek_official 20s、serpbase/serply/you/baidu/zhipu/bocha 15s、
// kimi/aliyun 35s、tinyfish/zhihu/metaso/doubao 20s、模型内置 45s。
// anysearch/exa/tavily/keenable/firecrawl/parallel 表内未逐项标注，按 API 类后端
// 取 20s；该假设随 §6 第 9 条一起抓包校正。
var backendTimeoutDefaults = map[string]time.Duration{
	"searxng":           8 * time.Second,
	"bing":              12 * time.Second,
	"ddg":               12 * time.Second,
	"ddg_lite":          12 * time.Second,
	"anysearch":         20 * time.Second,
	"exa":               20 * time.Second,
	"tavily":            20 * time.Second,
	"keenable":          20 * time.Second,
	"firecrawl":         20 * time.Second,
	"parallel":          20 * time.Second,
	"perplexity":        25 * time.Second,
	"deepseek_official": 20 * time.Second,
	"serpbase":          15 * time.Second,
	"serply":            15 * time.Second,
	"you":               15 * time.Second,
	"baidu":             15 * time.Second,
	"kimi":              35 * time.Second,
	"tinyfish":          20 * time.Second,
	"aliyun":            35 * time.Second,
	"zhihu_global":      20 * time.Second,
	"zhihu_site":        20 * time.Second,
	"zhipu":             15 * time.Second,
	"bocha":             15 * time.Second,
	"metaso":            20 * time.Second,
	"doubao":            20 * time.Second,
	"openai":            45 * time.Second,
	"gemini":            45 * time.Second,
	"claude":            45 * time.Second,
	"grok":              45 * time.Second,
}

func backendDefaultTimeout(id string) time.Duration {
	if value, ok := backendTimeoutDefaults[normalizeProviderID(id)]; ok {
		return value
	}
	return 20 * time.Second
}

// timeCapableProviders 是 TIME_ENGINES：支持时间过滤的后端（§3.9.5 映射表）。
var timeCapableProviders = map[string]bool{
	"tavily": true, "exa": true, "keenable": true, "firecrawl": true, "parallel": true,
	"perplexity": true, "searxng": true, "ddg": true, "ddg_lite": true,
	"baidu": true, "doubao": true, "zhihu_global": true, "zhipu": true, "bocha": true,
}

func supportsTimeFilter(id string) bool {
	return timeCapableProviders[normalizeProviderID(id)]
}

// autoHeadCJK / autoHeadOther 是 auto 路由的头部偏好（移植 dsh routeEngines）。
var (
	autoHeadCJK   = []string{"bing", "baidu", "aliyun", "anysearch"}
	autoHeadOther = []string{"bing", "exa", "tavily"}
)

// defaultCooldown 是 429/bot-wall 缺少 Retry-After 时的冷却时长。
const defaultCooldown = 60 * time.Second

// ---------------------------------------------------------------------------
// 冷却表（进程内；多副本各自独立，见 §6 第 16 条）
// ---------------------------------------------------------------------------

type cooldownEntry struct {
	until     time.Time
	permanent bool // quota/auth 的会话级冷却，直到重启
	reason    string
}

type cooldownTable struct {
	mu      sync.Mutex
	entries map[string]cooldownEntry
}

func newCooldownTable() *cooldownTable {
	return &cooldownTable{entries: map[string]cooldownEntry{}}
}

func (t *cooldownTable) active(id string) (bool, string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	entry, ok := t.entries[id]
	if !ok {
		return false, ""
	}
	if entry.permanent {
		return true, entry.reason
	}
	if chainNow().Before(entry.until) {
		return true, entry.reason
	}
	delete(t.entries, id)
	return false, ""
}

func (t *cooldownTable) put(id string, duration time.Duration, reason string) {
	if duration <= 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.entries[id] = cooldownEntry{until: chainNow().Add(duration), reason: reason}
}

// putSession 记录会话级冷却（quota/auth），直到进程重启。
func (t *cooldownTable) putSession(id string, reason string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.entries[id] = cooldownEntry{permanent: true, reason: reason}
}

func (t *cooldownTable) clear(id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.entries, id)
}

func (t *cooldownTable) reset() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.entries = map[string]cooldownEntry{}
}

// searchCooldown 与 searchCache 是进程级全局状态：一个租户触发的冷却会影响其他
// 租户的选路，缓存淘汰也不按租户配额。这是已接受的多租户边界（与 dsh 相同）。
var (
	searchCooldown = newCooldownTable()
	searchCache    = newResponseCache(cacheCapacity)
)

// ---------------------------------------------------------------------------
// 时间过滤解析（移植 dsh parseTimeRange / approximateTimeRange）
// ---------------------------------------------------------------------------

const (
	timeKindFixed    = "fixed"
	timeKindRelative = "relative"
	timeKindAbsolute = "absolute"
)

// TimeFilter 是解析后的时间维度。
type TimeFilter struct {
	Raw      string
	Kind     string
	Fixed    string // 固定档 day/week/month/year（相对值按天数近似到档位）
	Days     int
	Duration time.Duration
	Instant  time.Time // 绝对日期
}

var (
	relativeRe = regexp.MustCompile(`^(\d+)(hour|hours|h|day|days|d|week|weeks|w|month|months|mo|year|years|y)$`)
	absoluteRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
)

// parseTimeRange 解析固定档、相对值与绝对日期。无法解析时 ok=false，
// 调用方忽略过滤并记 note（不是错误）。
func parseTimeRange(raw string) (TimeFilter, bool) {
	value := strings.ToLower(strings.TrimSpace(raw))
	if value == "" {
		return TimeFilter{}, false
	}
	switch value {
	case "hour":
		return TimeFilter{Raw: raw, Kind: timeKindRelative, Fixed: "day", Days: 1, Duration: time.Hour}, true
	case "day", "week", "month", "year":
		days := fixedDays(value)
		return TimeFilter{Raw: raw, Kind: timeKindFixed, Fixed: value, Days: days, Duration: time.Duration(days) * 24 * time.Hour}, true
	}
	if match := relativeRe.FindStringSubmatch(strings.ReplaceAll(value, " ", "")); match != nil {
		count, err := strconv.Atoi(match[1])
		if err != nil || count <= 0 {
			return TimeFilter{}, false
		}
		filter := TimeFilter{Raw: raw, Kind: timeKindRelative}
		switch match[2] {
		case "hour", "hours", "h":
			filter.Duration = time.Duration(count) * time.Hour
			filter.Days = 1
		case "day", "days", "d":
			filter.Duration = time.Duration(count) * 24 * time.Hour
			filter.Days = count
		case "week", "weeks", "w":
			filter.Duration = time.Duration(count) * 7 * 24 * time.Hour
			filter.Days = count * 7
		case "month", "months", "mo":
			filter.Duration = time.Duration(count) * 30 * 24 * time.Hour
			filter.Days = count * 30
		case "year", "years", "y":
			filter.Duration = time.Duration(count) * 365 * 24 * time.Hour
			filter.Days = count * 365
		}
		filter.Fixed = approximateFixed(filter.Days)
		return filter, true
	}
	if absoluteRe.MatchString(value) {
		instant, err := time.Parse("2006-01-02", value)
		if err != nil {
			return TimeFilter{}, false
		}
		// 绝对日期在只支持固定档的后端按 7 天窗口近似（dsh 的 days ?? 7）。
		return TimeFilter{Raw: raw, Kind: timeKindAbsolute, Instant: instant, Days: 7, Fixed: "week"}, true
	}
	return TimeFilter{}, false
}

func fixedDays(fixed string) int {
	switch fixed {
	case "day":
		return 1
	case "week":
		return 7
	case "month":
		return 30
	case "year":
		return 365
	}
	return 0
}

// approximateFixed 把天数换算到只支持固定档的后端使用的档位（dsh approximateTimeRange）。
func approximateFixed(days int) string {
	switch {
	case days <= 2:
		return "day"
	case days <= 14:
		return "week"
	case days <= 90:
		return "month"
	default:
		return "year"
	}
}

// ---------------------------------------------------------------------------
// 编排入口
// ---------------------------------------------------------------------------

// SearchWithChain 按当前配置执行一次搜索（含缓存、auto/multi、回退链）。
// 返回的 error 一律是 *ProviderError 或明确的编排错误，绝不返回空结果冒充成功。
func SearchWithChain(ctx context.Context, query string, opt Options, req ChainRequest) (Response, CacheStatus, error) {
	settings := operation_setting.GetSearchSetting()
	query = strings.TrimSpace(query)
	if query == "" {
		return Response{}, CacheDisabled, errors.New("search query is empty")
	}

	preferred := normalizeProviderID(req.Engine)
	if preferred == "" {
		preferred = normalizeProviderID(req.Preferred)
	}
	if preferred == "" {
		preferred = normalizeProviderID(settings.Provider)
	}
	if opt.MaxResults <= 0 {
		opt.MaxResults = settings.MaxResults
	}
	if opt.MaxResults > operation_setting.MaxMaxResults {
		opt.MaxResults = operation_setting.MaxMaxResults
	}
	if strings.TrimSpace(opt.Language) == "" {
		opt.Language = settings.Language
	}

	totalBudget := time.Duration(settings.TotalTimeoutMs) * time.Millisecond
	if totalBudget <= 0 {
		totalBudget = time.Duration(operation_setting.DefaultTotalTimeoutMs) * time.Millisecond
	}
	if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > totalBudget {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, totalBudget)
		defer cancel()
	}

	filter, hasTimeFilter := parseTimeRange(opt.TimeRange)
	var notes []string
	if hasTimeFilter {
		// 归一化下发给适配器：Recency 为固定档（相对/绝对按近似档），
		// PublishedAfter 为起点时间（绝对日期原样、相对值换算为 N 天前）。
		opt.Recency = filter.Fixed
		if filter.Kind == timeKindAbsolute {
			opt.PublishedAfter = filter.Instant
		} else {
			opt.PublishedAfter = chainNow().Add(-filter.Duration)
		}
	} else if strings.TrimSpace(opt.TimeRange) != "" {
		// 无法解析的取值：忽略过滤（不是失败），但必须留下说明。
		opt.Recency = ""
		opt.PublishedAfter = time.Time{}
		notes = append(notes, fmt.Sprintf("time-range %q ignored (unparseable)", opt.TimeRange))
	}

	disabled := normalizedList(settings.DisabledProviders)
	if err := validateExplicitEngine(preferred, settings, disabled); err != nil {
		return Response{}, CacheDisabled, err
	}

	switch preferred {
	case operation_setting.ProviderMulti:
		return searchWithMulti(ctx, settings, query, opt, req, preferred, hasTimeFilter, filter, disabled, notes)
	case operation_setting.ProviderAuto:
		chain := routeAuto(settings, query, hasTimeFilter, disabled)
		if len(chain) == 0 {
			return Response{}, CacheDisabled, errors.New("auto 路由没有可用的已启用后端（provider_order 需非空）")
		}
		return runChain(ctx, settings, query, opt, req, chain, preferred, hasTimeFilter, disabled, notes)
	default:
		chain, skippedPreferred := buildChain(preferred, settings.ProviderOrder, disabled, hasTimeFilter)
		if skippedPreferred {
			notes = append(notes, "preferred skipped (time-filter)")
		}
		if len(chain) == 0 {
			return Response{}, CacheDisabled, fmt.Errorf("search provider %q 不可用（已禁用、不支持时间过滤或未配置回退链）", preferred)
		}
		return runChain(ctx, settings, query, opt, req, chain, preferred, hasTimeFilter, disabled, notes)
	}
}

// enabledEngineSet 是请求显式 engine 允许落在的集合：provider + provider_order +
// explicit_engine_allowlist，去掉禁用项。
func enabledEngineSet(settings operation_setting.SearchSetting, disabled []string) map[string]bool {
	set := map[string]bool{}
	add := func(id string) {
		id = normalizeProviderID(id)
		if id != "" && !containsString(disabled, id) {
			set[id] = true
		}
	}
	add(settings.Provider)
	for _, id := range settings.ProviderOrder {
		add(id)
	}
	for _, id := range settings.ExplicitEngineAllowlist {
		add(id)
	}
	return set
}

// ErrEngineNotAllowed 表示请求显式指定的 engine/engines 不在启用集合与显式
// 白名单内。通道 D handler 据此返回 400（参数错误）而不是 502。
var ErrEngineNotAllowed = errors.New("search engine is not in the enabled set")

func validateExplicitEngine(preferred string, settings operation_setting.SearchSetting, disabled []string) error {
	if preferred == operation_setting.ProviderAuto || preferred == operation_setting.ProviderMulti {
		return nil
	}
	if !enabledEngineSet(settings, disabled)[preferred] {
		return fmt.Errorf("%w: engine %q 不在已启用集合与显式白名单内", ErrEngineNotAllowed, preferred)
	}
	return nil
}

// buildChain 构造普通回退链：首选 + provider_order，去重、去禁用；带时间过滤时
// 支持时间过滤的后端排前，且首选不支持时间过滤时直接跳过（不以无过滤结果兜底），
// 返回 skippedPreferred 供调用方记 note。
func buildChain(preferred string, order []string, disabled []string, hasTimeFilter bool) ([]string, bool) {
	chain := make([]string, 0, len(order)+1)
	seen := map[string]bool{}
	appendID := func(id string, allowExplicitOnly bool) {
		id = normalizeProviderID(id)
		if id == "" || seen[id] {
			return
		}
		if !allowExplicitOnly && isExplicitOnly(id) {
			return
		}
		if containsString(disabled, id) {
			return
		}
		seen[id] = true
		chain = append(chain, id)
	}
	appendID(preferred, true)
	for _, id := range order {
		appendID(id, false)
	}
	if !hasTimeFilter {
		return chain, false
	}
	skippedPreferred := false
	if len(chain) > 0 && !supportsTimeFilter(chain[0]) {
		skippedPreferred = true
		chain = chain[1:]
	}
	supported := make([]string, 0, len(chain))
	unsupported := make([]string, 0, len(chain))
	for _, id := range chain {
		if supportsTimeFilter(id) {
			supported = append(supported, id)
		} else {
			unsupported = append(unsupported, id)
		}
	}
	return append(supported, unsupported...), skippedPreferred
}

// routeAuto 移植 dsh routeEngines：启用集合为 provider_order（去重、去禁用），
// CJK 与非 CJK 各有头部偏好；显式专用后端永不进入 auto。
func routeAuto(settings operation_setting.SearchSetting, query string, hasTimeFilter bool, disabled []string) []string {
	enabled := make([]string, 0, len(settings.ProviderOrder))
	seen := map[string]bool{}
	for _, id := range settings.ProviderOrder {
		id = normalizeProviderID(id)
		if id == "" || seen[id] || containsString(disabled, id) || isExplicitOnly(id) {
			continue
		}
		seen[id] = true
		enabled = append(enabled, id)
	}
	head := autoHeadOther
	if containsCJK(query) {
		head = autoHeadCJK
	}
	headInSet := make([]string, 0, len(head))
	for _, id := range head {
		if seen[id] {
			headInSet = append(headInSet, id)
		}
	}
	rest := make([]string, 0, len(enabled))
	for _, id := range enabled {
		if !containsString(headInSet, id) {
			rest = append(rest, id)
		}
	}
	if !hasTimeFilter {
		return append(headInSet, rest...)
	}
	headSupported, headUnsupported := []string{}, []string{}
	restSupported, restUnsupported := []string{}, []string{}
	for _, id := range headInSet {
		if supportsTimeFilter(id) {
			headSupported = append(headSupported, id)
		} else {
			headUnsupported = append(headUnsupported, id)
		}
	}
	for _, id := range rest {
		if supportsTimeFilter(id) {
			restSupported = append(restSupported, id)
		} else {
			restUnsupported = append(restUnsupported, id)
		}
	}
	chain := make([]string, 0, len(enabled))
	chain = append(chain, headSupported...)
	chain = append(chain, restSupported...)
	chain = append(chain, headUnsupported...)
	chain = append(chain, restUnsupported...)
	return chain
}

func containsCJK(query string) bool {
	for _, r := range query {
		switch {
		case r >= 0x4E00 && r <= 0x9FFF, // CJK 统一汉字
			r >= 0x3400 && r <= 0x4DBF, // 扩展 A
			r >= 0x3040 && r <= 0x30FF, // 平假名/片假名
			r >= 0xAC00 && r <= 0xD7AF: // 谚文
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// 链执行
// ---------------------------------------------------------------------------

type chainOutcome struct {
	failed  []string
	skipped []string
	ignored []string
}

// runChain 依次尝试链上后端。fallback_on 决定哪些失败可以换后端；
// transient（超时/5xx/网络）同后端重试一次，429 与 3xx 不重试直接回退。
func runChain(
	ctx context.Context,
	settings operation_setting.SearchSetting,
	query string,
	opt Options,
	req ChainRequest,
	chain []string,
	preferred string,
	hasTimeFilter bool,
	disabled []string,
	notes []string,
) (Response, CacheStatus, error) {
	cacheKey := buildCacheKey(req, query, opt, preferred, chain, disabled)
	if cacheKey != "" {
		if cached, ok := searchCache.get(cacheKey); ok {
			return cached, CacheHit, nil
		}
	}
	cacheStatus := CacheDisabled
	if cacheKey != "" {
		cacheStatus = CacheMiss
	}

	fallbackOn := operation_setting.EffectiveFallbackOn(settings.FallbackOn)
	outcome := chainOutcome{}
	var lastErr error

	for _, id := range chain {
		if ctx.Err() != nil {
			lastErr = newProviderError(id, ClassTransient, 0, "search chain budget exhausted")
			break
		}
		if cooling, reason := searchCooldown.active(id); cooling {
			outcome.skipped = append(outcome.skipped, fmt.Sprintf("%s (cooldown: %s)", id, reason))
			continue
		}
		entry := settings.Providers[id]
		cfg := providerConfigFrom(id, entry, opt.MaxResults, opt.Language)
		if requiresCredential(id) && lookupCredential(id, cfg) == "" {
			outcome.skipped = append(outcome.skipped, fmt.Sprintf("%s (skipped: no key)", id))
			continue
		}
		provider, buildErr := BuildProvider(cfg)
		if buildErr != nil {
			failure := newProviderError(id, ClassUnknown, 0, sanitizeMessage("", buildErr.Error()))
			outcome.failed = append(outcome.failed, id+":"+string(failure.Class))
			lastErr = failure
			if !fallbackOn[string(failure.Class)] {
				return Response{}, cacheStatus, failure
			}
			continue
		}

		response, failure := attemptProvider(ctx, settings, provider, id, query, opt)
		if failure != nil {
			applyCooldown(id, failure)
			outcome.failed = append(outcome.failed, id+":"+string(failure.Class))
			lastErr = failure
			logChainFailure(id, failure)
			if !fallbackOn[string(failure.Class)] {
				return Response{}, cacheStatus, failure
			}
			continue
		}
		if len(response.Results) == 0 {
			// 0 结果按 invalid-response 处理：不得把空结果当成功返回。
			// answers-only（SearXNG 只有 answers）同样如此：链层按 0 结果回退，
			// 全部后端如此则报错，不返回空成功（§3.9.2）。
			message := "provider returned 0 results"
			if strings.TrimSpace(response.Answer) != "" {
				message = "provider returned answers without results"
			}
			failure := newProviderError(id, ClassInvalidResponse, 0, message)
			outcome.failed = append(outcome.failed, id+":"+string(failure.Class))
			lastErr = failure
			if !fallbackOn[string(failure.Class)] {
				return Response{}, cacheStatus, failure
			}
			continue
		}
		if hasTimeFilter && !supportsTimeFilter(id) {
			outcome.ignored = append(outcome.ignored, fmt.Sprintf("time-filter ignored by %s", id))
		}

		searchCooldown.clear(id)
		return finalizeSuccess(settings, response, id, preferred, opt, cacheKey, cacheStatus, notes, outcome)
	}

	if lastErr == nil {
		lastErr = fmt.Errorf("没有可用后端（skipped: %s）", strings.Join(outcome.skipped, ", "))
	}
	return Response{}, cacheStatus, lastErr
}

// attemptProvider 执行单个后端，含 transient 的一次重试（429 与 3xx 不重试）。
func attemptProvider(ctx context.Context, settings operation_setting.SearchSetting, provider Provider, id string, query string, opt Options) (Response, *ProviderError) {
	var lastFailure *ProviderError
	for attempt := 0; attempt < 2; attempt++ {
		attemptCtx, cancel := context.WithTimeout(ctx, perAttemptTimeout(ctx, settings, id))
		response, err := provider.Search(attemptCtx, query, opt)
		cancel()
		if err == nil {
			return response, nil
		}
		lastFailure = asProviderError(id, err)
		if lastFailure.Class != ClassTransient || lastFailure.RateLimited || isRedirectStatus(lastFailure.Status) {
			return Response{}, lastFailure
		}
		if attempt == 1 || ctx.Err() != nil {
			break
		}
	}
	return Response{}, lastFailure
}

func isRedirectStatus(status int) bool {
	return status >= 300 && status < 400
}

// perAttemptTimeout 取 min(§3.9.1 表内默认值, timeout_ms, 剩余总预算)。
func perAttemptTimeout(ctx context.Context, settings operation_setting.SearchSetting, id string) time.Duration {
	timeout := backendDefaultTimeout(id)
	if settings.TimeoutMs > 0 {
		if configured := time.Duration(settings.TimeoutMs) * time.Millisecond; configured < timeout {
			timeout = configured
		}
	}
	if deadline, ok := ctx.Deadline(); ok {
		if remaining := time.Until(deadline); remaining < timeout {
			timeout = remaining
		}
	}
	if timeout <= 0 {
		return time.Millisecond
	}
	return timeout
}

func applyCooldown(id string, failure *ProviderError) {
	switch failure.Class {
	case ClassQuota, ClassAuth:
		searchCooldown.putSession(id, string(failure.Class))
	case ClassBotWall:
		searchCooldown.put(id, cooldownDuration(failure), string(failure.Class))
	case ClassTransient:
		if failure.RateLimited || failure.Status == http.StatusTooManyRequests {
			searchCooldown.put(id, cooldownDuration(failure), "rate-limited")
		}
	}
}

// cooldownDuration 取 Retry-After（适配器已钳制到 1-86400 秒），否则缺省 60s。
func cooldownDuration(failure *ProviderError) time.Duration {
	if failure.RetryAfter > 0 {
		return failure.RetryAfter
	}
	return defaultCooldown
}

// finalizeSuccess 做结果卫生、域名过滤、截断、清洗与写缓存。
func finalizeSuccess(
	settings operation_setting.SearchSetting,
	response Response,
	actual string,
	preferred string,
	opt Options,
	cacheKey string,
	cacheStatus CacheStatus,
	notes []string,
	outcome chainOutcome,
) (Response, CacheStatus, error) {
	results, dropped := processResults(response.Results, opt)
	cleanResponseSnippets(actual, results)
	response.Results = results
	response.Provider = actual

	collected := append([]string(nil), notes...)
	collected = append(collected, outcome.ignored...)
	if actual != preferred && len(outcome.failed) > 0 {
		collected = append(collected, fmt.Sprintf("fallback %s -> %s after %s", preferred, actual, strings.Join(outcome.failed, ",")))
	}
	if len(outcome.skipped) > 0 && actual != preferred {
		collected = append(collected, "skipped: "+strings.Join(outcome.skipped, ","))
	}
	if dropped > 0 {
		collected = append(collected, fmt.Sprintf("dropped %d invalid result URLs", dropped))
	}
	response.Note = strings.Join(dedupeStrings(collected), "; ")

	if cacheKey != "" {
		ttl := time.Duration(settings.CacheTTLMinutes) * time.Minute
		if ttl > 0 && actual != preferred {
			ttl = fallbackTTL(ttl)
		}
		searchCache.put(cacheKey, cloneResponse(response), ttl)
	}
	return cloneResponse(response), cacheStatus, nil
}

// fallbackTTL 是回退条目的 TTL：配置值的 1/5，最小 1s。
func fallbackTTL(ttl time.Duration) time.Duration {
	fallback := ttl / 5
	if fallback < minimumFallbackTTL {
		fallback = minimumFallbackTTL
	}
	return fallback
}

// ---------------------------------------------------------------------------
// multi（移植 dsh runMultiSearch）
// ---------------------------------------------------------------------------

func searchWithMulti(
	ctx context.Context,
	settings operation_setting.SearchSetting,
	query string,
	opt Options,
	req ChainRequest,
	preferred string,
	hasTime bool,
	filter TimeFilter,
	disabled []string,
	notes []string,
) (Response, CacheStatus, error) {
	// 显式并发列表同样受白名单约束（验收 31/35）：任何未启用 id 都是参数错误。
	if len(req.Engines) > 0 {
		allowed := enabledEngineSet(settings, disabled)
		for _, id := range req.Engines {
			normalized := normalizeProviderID(id)
			if normalized == "" {
				continue
			}
			if !allowed[normalized] {
				return Response{}, CacheDisabled,
					fmt.Errorf("%w: engine %q 不在已启用集合与显式白名单内", ErrEngineNotAllowed, normalized)
			}
		}
	}
	targets, explicit := multiTargets(settings, req, query, hasTime, disabled)
	if len(targets) == 0 {
		return Response{}, CacheDisabled, errors.New("multi 没有可用的目标后端")
	}
	cacheKey := buildCacheKey(req, query, opt, preferred, targets, disabled)
	if cacheKey != "" {
		if cached, ok := searchCache.get(cacheKey); ok {
			return cached, CacheHit, nil
		}
	}
	cacheStatus := CacheDisabled
	if cacheKey != "" {
		cacheStatus = CacheMiss
	}

	type multiOutcome struct {
		id       string
		response Response
		failure  *ProviderError
		skipped  string
	}
	outcomes := make([]multiOutcome, len(targets))
	var wg sync.WaitGroup
	for i, id := range targets {
		if cooling, reason := searchCooldown.active(id); cooling {
			outcomes[i] = multiOutcome{id: id, skipped: fmt.Sprintf("%s (cooldown: %s)", id, reason)}
			continue
		}
		entry := settings.Providers[id]
		cfg := providerConfigFrom(id, entry, opt.MaxResults, opt.Language)
		if requiresCredential(id) && lookupCredential(id, cfg) == "" {
			outcomes[i] = multiOutcome{id: id, skipped: fmt.Sprintf("%s (skipped: no key)", id)}
			continue
		}
		provider, buildErr := BuildProvider(cfg)
		if buildErr != nil {
			outcomes[i] = multiOutcome{id: id, failure: newProviderError(id, ClassUnknown, 0, sanitizeMessage("", buildErr.Error()))}
			continue
		}
		wg.Add(1)
		go func(index int, id string, provider Provider) {
			defer wg.Done()
			response, failure := attemptProvider(ctx, settings, provider, id, query, opt)
			if failure != nil {
				applyCooldown(id, failure)
				outcomes[index] = multiOutcome{id: id, failure: failure}
				return
			}
			if len(response.Results) == 0 {
				outcomes[index] = multiOutcome{id: id, failure: newProviderError(id, ClassInvalidResponse, 0, "provider returned 0 results")}
				return
			}
			searchCooldown.clear(id)
			outcomes[index] = multiOutcome{id: id, response: response}
		}(i, id, provider)
	}
	wg.Wait()

	merged := make([]Result, 0, len(targets)*opt.MaxResults)
	byURL := map[string]int{}
	firstSeen := map[string]int{}
	sequence := 0
	var used, failed, skipped []string
	for _, outcome := range outcomes {
		if outcome.skipped != "" {
			skipped = append(skipped, outcome.skipped)
			continue
		}
		if outcome.failure != nil {
			failed = append(failed, outcome.id+":"+string(outcome.failure.Class))
			continue
		}
		used = append(used, outcome.id)
		// 先做 URL/文本卫生（不做域名过滤，域名过滤在合并后统一做）。
		results, _ := processResults(outcome.response.Results, Options{})
		for _, result := range results {
			key := normalizeResultURL(result.URL)
			if key == "" {
				continue
			}
			if position, ok := byURL[key]; ok {
				merged[position].SeenIn = append(merged[position].SeenIn, outcome.id)
				mergeEmptyFields(&merged[position], result)
				continue
			}
			result.SeenIn = []string{outcome.id}
			byURL[key] = len(merged)
			firstSeen[key] = sequence
			sequence++
			merged = append(merged, result)
		}
	}

	if len(used) == 0 {
		// multi 整体失败：回退到普通单引擎链并记 note。
		// 回退到普通单引擎链：起点是 provider_order，不把虚拟模式 multi 当成后端塞进链里。
		fallbackChain, skippedPreferred := buildChain("", settings.ProviderOrder, disabled, hasTime)
		combined := append([]string(nil), notes...)
		if skippedPreferred {
			combined = append(combined, "preferred skipped (time-filter)")
		}
		if len(fallbackChain) == 0 {
			message := fmt.Sprintf("multi 全部后端失败（failed: %s; skipped: %s）", strings.Join(failed, ","), strings.Join(skipped, ","))
			return Response{}, cacheStatus, errors.New(message)
		}
		combined = append(combined, fmt.Sprintf("multi failed (%s), fell back to chain", strings.Join(failed, ",")))
		return runChain(ctx, settings, query, opt, req, fallbackChain, normalizeProviderID(settings.Provider), hasTime, disabled, combined)
	}

	// 域名过滤在合并后统一做（blocked 优先于 allowed），再排序、截断。
	allowed := normalizeDomains(opt.AllowedDomains)
	blocked := normalizeDomains(opt.BlockedDomains)
	filtered := merged[:0]
	for _, result := range merged {
		host := urlHost(result.URL)
		if host == "" || !domainAllowed(host, allowed, blocked) {
			continue
		}
		filtered = append(filtered, result)
	}
	merged = filtered

	sort.SliceStable(merged, func(i, j int) bool {
		if len(merged[i].SeenIn) != len(merged[j].SeenIn) {
			return len(merged[i].SeenIn) > len(merged[j].SeenIn)
		}
		return firstSeen[normalizeResultURL(merged[i].URL)] < firstSeen[normalizeResultURL(merged[j].URL)]
	})

	limit := opt.MaxResults
	if limit <= 0 {
		limit = settings.MaxResults
	}
	truncated := false
	if limit > 0 && len(merged) > limit {
		merged = merged[:limit]
		truncated = true
	}
	cleanResponseSnippets(operation_setting.ProviderMulti, merged)

	collected := append([]string(nil), notes...)
	if explicit {
		collected = append(collected, "enginesUsed: "+strings.Join(used, ","))
	} else {
		collected = append(collected, fmt.Sprintf("enginesUsed: %s (auto route top %d)", strings.Join(used, ","), settings.MultiMaxEngines))
	}
	if len(failed) > 0 {
		collected = append(collected, "failed: "+strings.Join(failed, ","))
	}
	if len(skipped) > 0 {
		collected = append(collected, "skipped: "+strings.Join(skipped, ","))
	}
	response := Response{
		Provider:  operation_setting.ProviderMulti,
		Results:   merged,
		Note:      strings.Join(dedupeStrings(collected), "; "),
		Truncated: truncated,
	}
	if cacheKey != "" {
		ttl := time.Duration(settings.CacheTTLMinutes) * time.Minute
		searchCache.put(cacheKey, cloneResponse(response), ttl)
	}
	return cloneResponse(response), cacheStatus, nil
}

// multiTargets 决定 multi 的目标后端：请求显式 engines（去重、去禁用）优先，
// 否则取 auto 路由前 multi_max_engines 个。
func multiTargets(settings operation_setting.SearchSetting, req ChainRequest, query string, hasTime bool, disabled []string) ([]string, bool) {
	if len(req.Engines) > 0 {
		out := make([]string, 0, len(req.Engines))
		seen := map[string]bool{}
		for _, id := range req.Engines {
			id = normalizeProviderID(id)
			if id == "" || seen[id] || containsString(disabled, id) {
				continue
			}
			seen[id] = true
			out = append(out, id)
		}
		return out, true
	}
	count := settings.MultiMaxEngines
	if count <= 0 {
		count = operation_setting.DefaultMultiMaxEngines
	}
	routed := routeAuto(settings, query, hasTime, disabled)
	if len(routed) > count {
		routed = routed[:count]
	}
	return routed, false
}

func mergeEmptyFields(target *Result, source Result) {
	if target.Title == "" {
		target.Title = source.Title
	}
	if target.Snippet == "" {
		target.Snippet = source.Snippet
	}
	if target.SiteName == "" {
		target.SiteName = source.SiteName
	}
	if target.Date == "" {
		target.Date = source.Date
	}
}

// ---------------------------------------------------------------------------
// 结果卫生、域名过滤与去重（§3.9.2）
// ---------------------------------------------------------------------------

// processResults 先做 URL/文本卫生，再按域名过滤，最后才截断到 max_results，
// 避免坏条目或过滤前的结果挤掉可用结果。返回丢弃的 URL 条目数。
func processResults(results []Result, opt Options) ([]Result, int) {
	allowed := normalizeDomains(opt.AllowedDomains)
	blocked := normalizeDomains(opt.BlockedDomains)
	out := make([]Result, 0, len(results))
	dropped := 0
	for _, result := range results {
		cleanURL, ok := sanitizeResultURL(result.URL)
		if !ok {
			dropped++
			continue
		}
		result.URL = cleanURL
		result = sanitizeResultTexts(result)
		host := urlHost(cleanURL)
		if host == "" {
			dropped++
			continue
		}
		if result.SiteName == "" {
			result.SiteName = host
		}
		result.Date = normalizeResultDate(result.Date)
		if !domainAllowed(host, allowed, blocked) {
			continue
		}
		out = append(out, result)
	}
	if opt.MaxResults > 0 && len(out) > opt.MaxResults {
		out = out[:opt.MaxResults]
	}
	return out, dropped
}

func normalizeResultDate(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return ""
	}
	switch strings.ToLower(trimmed) {
	case "n/a", "null", "none", "-":
		return ""
	}
	if len(trimmed) >= 10 && isoDateRe.MatchString(trimmed[:10]) {
		return trimmed[:10]
	}
	return ""
}

var isoDateRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

func normalizeDomains(values []string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		domain := strings.ToLower(strings.Trim(strings.TrimSpace(value), "."))
		if domain == "" || !strings.Contains(domain, ".") {
			continue
		}
		out = append(out, domain)
	}
	return out
}

// domainAllowed 按 host 等于域名或以 ".域名" 结尾匹配；blocked 优先于 allowed。
func domainAllowed(host string, allowed []string, blocked []string) bool {
	for _, domain := range blocked {
		if hostMatchesDomain(host, domain) {
			return false
		}
	}
	if len(allowed) == 0 {
		return true
	}
	for _, domain := range allowed {
		if hostMatchesDomain(host, domain) {
			return true
		}
	}
	return false
}

func hostMatchesDomain(host string, domain string) bool {
	host = strings.ToLower(host)
	if host == domain {
		return true
	}
	return strings.HasSuffix(host, "."+domain)
}

func urlHost(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.ToLower(parsed.Hostname())
}

// normalizeResultURL 是 multi 合并与去重用的规范 URL：scheme + 小写 host(含端口) +
// 去尾斜杠的 path + query + fragment。
func normalizeResultURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return strings.ToLower(trimmed)
	}
	if parsed.Scheme == "" || parsed.Host == "" {
		return strings.ToLower(trimmed)
	}
	path := strings.TrimSuffix(parsed.Path, "/")
	rebuilt := parsed.Scheme + "://" + strings.ToLower(parsed.Host) + path
	if parsed.RawQuery != "" {
		rebuilt += "?" + parsed.RawQuery
	}
	if parsed.Fragment != "" {
		rebuilt += "#" + parsed.Fragment
	}
	return rebuilt
}

// ---------------------------------------------------------------------------
// 小工具
// ---------------------------------------------------------------------------

func normalizedList(values []string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		if id := normalizeProviderID(value); id != "" {
			out = append(out, id)
		}
	}
	return out
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func dedupeStrings(values []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

// logChainFailure 把失败链写进应用日志（不含上游响应体原文）。
func logChainFailure(provider string, failure *ProviderError) {
	if failure == nil {
		return
	}
	common.SysLog(fmt.Sprintf("search provider failure: provider=%s class=%s status=%d", provider, failure.Class, failure.Status))
}
