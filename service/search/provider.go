// Package search 提供网关自建的搜索后端抽象、回退链与抓取内核。
//
// 设计依据 docs/architecture/ai-tools-search-support-plan-v2.md §3.1/§3.9。
// 移植来源：dsh-union-search v0.11.0, MIT, https://github.com/drscrewdriver/dsh-union-search
// （分类顺序、auto/multi 路由、时间过滤换算与抓取语义取自该插件）。
package search

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

// Result 是一条搜索结果。字段名与 JSON tag 是通道 D 的对外契约。
type Result struct {
	Title    string   `json:"title"`
	URL      string   `json:"url"`
	Snippet  string   `json:"snippet"`
	SiteName string   `json:"site_name,omitempty"`
	Date     string   `json:"date,omitempty"`
	SeenIn   []string `json:"seen_in,omitempty"`
}

// Response 是单个后端或回退链的输出。
type Response struct {
	// Provider 是实际回答的后端 id；multi 命中时为 multi。
	Provider string
	Results  []Result
	// Answer 只可能来自 SearXNG 的 answers 聚合；模型内置引擎与 Perplexity
	// Search API 一律不填（与 dsh 一致：只返回 sources）。
	Answer string
	// Note 只在网关原生端点（通道 D）输出，客户端协议端点不得插入该字段。
	Note      string
	Truncated bool
}

// Options 是后端无关的查询选项。时间维度同时给出三种形态：Recency 是固定档，
// PublishedAfter 是绝对日期，TimeRange 是客户端原始值（note 与缓存键需要它）。
type Options struct {
	MaxResults     int
	Language       string
	Recency        string
	PublishedAfter time.Time
	TimeRange      string
	AllowedDomains []string
	BlockedDomains []string
}

// Provider 只做单后端的请求与解析。抓取（Fetch）不属于本接口：SearXNG 没有
// 抓取 API，任意 URL 抓取是网关自己的 SSRF/解码/正文抽取逻辑，放在 fetch.go。
type Provider interface {
	Name() string
	Search(ctx context.Context, query string, opt Options) (Response, error)
}

// ProviderConfig 是运行时后端配置。配置侧的 operation_setting.SearchProviderSetting
// 由编排层转换而来，setting 包不得反向依赖本包。
type ProviderConfig struct {
	Name            string
	Endpoint        string
	Endpoints       []string
	SearxngMode     string
	SearxngLanguage string
	CredentialEnv   string
	BingMarket      string
	Region          string
	SafeSearch      string
	Model           string
	BaseURL         string
	ZhipuEngine     string
	MetasoScope     string
	// perplexity 专用可选参数（方案 §3.9.1）：search_type 默认 web；country 是大写
	// ISO 3166-1 alpha-2；SearchLanguageFilter 是小写 ISO 639-1 语言码。
	SearchType           string
	Country              string
	SearchLanguageFilter []string
	// MaxResults/Timeout/Language 由编排层按 min(后端默认, timeout_ms, 剩余预算)
	// 与配置语言下发，适配器不得自行放大。
	MaxResults int
	Timeout    time.Duration
	Language   string
}

type ProviderFactory func(cfg ProviderConfig) (Provider, error)

// FailureClass 是回退链的失败类别（§3.9.3）。
type FailureClass string

const (
	ClassQuota           FailureClass = "quota"
	ClassAuth            FailureClass = "auth"
	ClassBotWall         FailureClass = "bot-wall"
	ClassTransient       FailureClass = "transient"
	ClassInvalidResponse FailureClass = "invalid-response"
	ClassUnknown         FailureClass = "unknown"
)

// failureClassOrder 是分类判定顺序，与 dsh classifyFailure 一致。
var failureClassOrder = []FailureClass{
	ClassQuota, ClassAuth, ClassBotWall, ClassTransient, ClassInvalidResponse, ClassUnknown,
}

func allFailureClasses() []FailureClass { return append([]FailureClass(nil), failureClassOrder...) }

// ProviderError 是适配器归一后的失败。Message 不得含上游响应体原文与完整
// endpoint（§3.6）；RetryAfter/RateLimited 由适配器从响应头解析，冷却时长只在
// 编排层一处计算。
type ProviderError struct {
	Provider    string
	Class       FailureClass
	Status      int
	Message     string
	RetryAfter  time.Duration
	RateLimited bool
}

func (e *ProviderError) Error() string {
	if e == nil {
		return "search provider failure"
	}
	if e.Status > 0 {
		return fmt.Sprintf("search provider %s failed: %s (status %d)", e.Provider, e.Class, e.Status)
	}
	return fmt.Sprintf("search provider %s failed: %s", e.Provider, e.Class)
}

// Detail 返回可写进日志的类别+状态码组合，不含上游原文。
func (e *ProviderError) Detail() string {
	if e == nil {
		return "unknown"
	}
	if e.Status > 0 {
		return fmt.Sprintf("%s status=%d", e.Class, e.Status)
	}
	return string(e.Class)
}

func newProviderError(provider string, class FailureClass, status int, message string) *ProviderError {
	return &ProviderError{Provider: provider, Class: class, Status: status, Message: message}
}

// backendPayloadFailure 把上游正文里的业务错误（HTTP 200 但带 error 字段）
// 归一成 ProviderError。分类只看归一后的错误文案，不把上游原文写进 Message。
func backendPayloadFailure(provider string, class FailureClass, status int) *ProviderError {
	failure := newProviderError(provider, class, status, "")
	failure.Message = failure.Error()
	return failure
}

// normalizeErrorText 把上游错误文案归一为可匹配信号的小写文本。下划线与连字符
// 转空格，让 "insufficient_quota"、"invalid_api_key" 这类机器码也能命中 §3.9.3
// 的信号表（信号表按散文形态书写）。
func normalizeErrorText(text string) string {
	normalized := strings.ToLower(text)
	normalized = strings.ReplaceAll(normalized, "_", " ")
	normalized = strings.ReplaceAll(normalized, "-", " ")
	return normalized
}

// bodyErrorFailure 把 HTTP 200 正文里的业务错误按 §3.9.3 归类。判定顺序与
// failureFromResponse 一致（quota → auth → bot-wall → transient），差别在于：
// 200 正文的 error 是上游明确报出的失败而不是响应异常，命中限流文案时置
// RateLimited（同后端不重试、直接回退）。未命中任何信号时为 unknown。
func bodyErrorFailure(id string, status int, errorText string) *ProviderError {
	class, rateLimited := classifyBodyErrorText(errorText)
	failure := backendPayloadFailure(id, class, status)
	failure.RateLimited = rateLimited
	return failure
}

// classifyBodyErrorText 按 §3.9.3 的信号表给一段上游错误文案归类，返回类别与
// 是否命中限流。原文小写与归一文本（下划线/连字符视作空格）都参与匹配：机器码
// （insufficient_quota）命中散文形态的信号，带下划线的信号（no_more_credits、
// rate-limited）则由原文命中。
func classifyBodyErrorText(errorText string) (FailureClass, bool) {
	lower := strings.ToLower(errorText)
	normalized := normalizeErrorText(errorText)
	hit := func(signals []string) bool {
		return hasAny(lower, signals) || hasAny(normalized, signals)
	}
	switch {
	case hit(quotaSignals):
		return ClassQuota, false
	case hit(authSignals):
		return ClassAuth, false
	case hit(botWallSignals):
		return ClassBotWall, false
	case hit(rateLimitSignals):
		return ClassTransient, true
	}
	return ClassUnknown, false
}

// asProviderError 把任意错误归一为 ProviderError。适配器若返回普通错误，说明它
// 没有按契约分类，一律按 unknown 处理而不是当成成功或空结果。
func asProviderError(provider string, err error) *ProviderError {
	if err == nil {
		return nil
	}
	var pe *ProviderError
	if errors.As(err, &pe) {
		if pe.Provider == "" {
			pe.Provider = provider
		}
		return pe
	}
	return newProviderError(provider, ClassUnknown, 0, sanitizeMessage("", err.Error()))
}

// messageLimit 是失败文案的字符上限。聚合的失败原因只进应用日志，超长文案
// 无益于定位问题。
const messageLimit = 300

// maxResponseBytes 是搜索后端与抓取响应的硬上限（1MB）。超限由
// common.ReadAllWithLimit 报错，不静默截断。
const maxResponseBytes int64 = 1 << 20

// defaultSearchUserAgent 是搜索后端与平台抓取使用的浏览器 UA（dsh 同款 Chrome UA）。
const defaultSearchUserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

// sanitizeMessage 生成可安全外发/入日志的失败文案：剥离 endpoint（含内网主机与
// 端口）、脱敏密钥形态，并截断到 messageLimit。
func sanitizeMessage(endpoint string, raw string) string {
	text := raw
	if endpoint != "" {
		text = strings.ReplaceAll(text, endpoint, "<endpoint>")
		if parsed, err := url.Parse(endpoint); err == nil && parsed.Host != "" {
			text = strings.ReplaceAll(text, parsed.Host, "<host>")
		}
	}
	text = common.MaskSensitiveInfo(text)
	text = strings.Join(strings.Fields(text), " ")
	runes := []rune(text)
	if len(runes) > messageLimit {
		text = string(runes[:messageLimit]) + "..."
	}
	return text
}

// ---------------------------------------------------------------------------
// 密钥解析（§3.9.4）
// ---------------------------------------------------------------------------

// canonicalCredentialEnvs 是每个后端的规范环境变量名；credential_env 为空时使用。
// doubao 与 gemini 另有回退名（与 dsh 一致）。
var canonicalCredentialEnvs = map[string][]string{
	"anysearch":         {"ANYSEARCH_API_KEY"},
	"exa":               {"EXA_API_KEY"},
	"tavily":            {"TAVILY_API_KEY"},
	"keenable":          {"KEENABLE_API_KEY"},
	"firecrawl":         {"FIRECRAWL_API_KEY"},
	"parallel":          {"PARALLEL_API_KEY"},
	"perplexity":        {"PERPLEXITY_API_KEY"},
	"tinyfish":          {"TINYFISH_API_KEY"},
	"deepseek_official": {"DEEPSEEK_API_KEY"},
	"serpbase":          {"SERPBASE_API_KEY"},
	"serply":            {"SERPLY_API_KEY"},
	"you":               {"YOUCOM_API_KEY"},
	"baidu":             {"BAIDU_API_KEY"},
	"kimi":              {"MOONSHOT_API_KEY"},
	"aliyun":            {"DASHSCOPE_API_KEY"},
	"zhihu_global":      {"ZHIHU_API_KEY"},
	"zhihu_site":        {"ZHIHU_API_KEY"},
	"zhipu":             {"ZHIPU_API_KEY"},
	"bocha":             {"BOCHA_API_KEY"},
	"metaso":            {"METASO_API_KEY"},
	"doubao":            {"DOUBAO_SEARCH_API_KEY", "WEB_SEARCH_API_KEY"},
	"openai":            {"OPENAI_API_KEY"},
	"gemini":            {"GEMINI_API_KEY", "GOOGLE_API_KEY"},
	"claude":            {"ANTHROPIC_API_KEY"},
	"grok":              {"XAI_API_KEY"},
}

// keylessProviders 是允许无密钥调用的后端（匿名额度或 MCP 匿名档）。
var keylessProviders = map[string]bool{
	"searxng":   true,
	"bing":      true,
	"ddg":       true,
	"ddg_lite":  true,
	"anysearch": true,
	"exa":       true,
	"tavily":    true,
	"keenable":  true,
	"firecrawl": true,
	"parallel":  true,
	"tinyfish":  true,
}

// ErrCredentialMissing 表示后端需要密钥但未配置。编排层按"跳过"处理，
// 不算失败、不触发回退冷却。
var ErrCredentialMissing = errors.New("credential not configured")

// CredentialEnvName 返回该后端实际使用的环境变量名（用于缺 key 的提示文案）。
func CredentialEnvName(id string, cfg ProviderConfig) string {
	if cfg.CredentialEnv != "" {
		return cfg.CredentialEnv
	}
	if names, ok := canonicalCredentialEnvs[id]; ok && len(names) > 0 {
		return names[0]
	}
	return ""
}

// lookupCredential 读取密钥。运行时每次 os.Getenv，便于测试与热更新；
// 返回值绝不写日志、错误文案或消费日志。
func lookupCredential(id string, cfg ProviderConfig) string {
	if cfg.CredentialEnv != "" {
		return strings.TrimSpace(os.Getenv(cfg.CredentialEnv))
	}
	for _, name := range canonicalCredentialEnvs[id] {
		if value := strings.TrimSpace(os.Getenv(name)); value != "" {
			return value
		}
	}
	return ""
}

// requiresCredential 报告后端是否必须密钥。
func requiresCredential(id string) bool {
	return !keylessProviders[id]
}

// ---------------------------------------------------------------------------
// 后端 HTTP 助手
// ---------------------------------------------------------------------------

// backendResponse 是已完成读取与限额校验的后端响应。
type backendResponse struct {
	Status   int
	Header   http.Header
	Body     []byte
	FinalURL string
}

// doBackendRequest 发送后端请求并按 §3.6/§3.9.2 处理边界：
//   - 一律使用拒绝重定向的克隆客户端（NewSearchBackendHTTPClient）；
//   - 响应体经 common.ReadAllWithLimit 强制 1MB 上限，超限报错而非截断；
//   - 传输层错误与超时归 transient；3xx 归 transient（调用方不重试）；
//   - 4xx/5xx 按 §3.9.3 顺序分类，并解析 Retry-After / X-RateLimit-Reset。
//
// 返回的 error 一律是 *ProviderError，Message 已剥离 endpoint 与密钥形态。
func doBackendRequest(ctx context.Context, id string, req *http.Request) (backendResponse, error) {
	if req == nil || req.URL == nil {
		return backendResponse{}, newProviderError(id, ClassUnknown, 0, "search request is missing a URL")
	}
	endpoint := req.URL.String()
	client, err := service.NewSearchBackendHTTPClient()
	if err != nil {
		return backendResponse{}, newProviderError(id, ClassTransient, 0, sanitizeMessage(endpoint, err.Error()))
	}
	resp, err := client.Do(req.WithContext(ctx))
	if err != nil {
		class := ClassTransient
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			class = ClassTransient
		}
		return backendResponse{}, newProviderError(id, class, 0, sanitizeMessage(endpoint, err.Error()))
	}
	defer resp.Body.Close()

	body, readErr := common.ReadAllWithLimit(resp.Body, maxResponseBytes)
	if readErr != nil {
		// 超限是响应质量问题：不冷却后端，但必须换下一个（不得解析半截正文）。
		return backendResponse{}, newProviderError(id, ClassInvalidResponse, resp.StatusCode,
			sanitizeMessage(endpoint, readErr.Error()))
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		// 端点由管理员固定配置，重定向目标未被配置过：不跟随、不重试，直接回退。
		return backendResponse{}, newProviderError(id, ClassTransient, resp.StatusCode,
			fmt.Sprintf("redirect refused (status %d)", resp.StatusCode))
	}
	if resp.StatusCode >= 400 {
		return backendResponse{}, failureFromResponse(id, resp.StatusCode, resp.Header, string(body))
	}
	return backendResponse{Status: resp.StatusCode, Header: resp.Header, Body: body, FinalURL: endpoint}, nil
}

// failureFromResponse 按 §3.9.3 的判定顺序把 HTTP 响应转成 ProviderError。
// 文案只含类别与状态码，绝不包含上游响应体原文。
func failureFromResponse(id string, status int, header http.Header, body string) *ProviderError {
	normalized := strings.ToLower(body)
	retryAfter, rateLimited := parseRateLimitHints(header, normalized)

	class := ClassUnknown
	switch {
	case status == http.StatusPaymentRequired || hasAny(normalized, quotaSignals):
		class = ClassQuota
	case status == http.StatusUnauthorized || status == http.StatusForbidden || hasAny(normalized, authSignals):
		class = ClassAuth
	case hasAny(normalized, botWallSignals):
		class = ClassBotWall
	case status == http.StatusTooManyRequests || hasAny(normalized, rateLimitSignals):
		class = ClassTransient
		rateLimited = true
	case status >= 500:
		class = ClassTransient
	}
	if class == ClassTransient && status < 400 && retryAfter == 0 {
		rateLimited = false
	}

	err := newProviderError(id, class, status, fmt.Sprintf("upstream returned status %d", status))
	err.RetryAfter = retryAfter
	err.RateLimited = rateLimited
	return err
}

var (
	quotaSignals     = []string{"no_more_credits", "insufficient quota", "quota exceeded", "out of quota", "resource exhausted", "billing", "credits", "balance", "欠费", "余额不足"}
	authSignals      = []string{"key invalid", "invalid api key", "unauthorized", "authentication", "permission denied", "apikey"}
	botWallSignals   = []string{"captcha", "unusual traffic", "robot check", "are you a robot", "access denied by site", "请完成安全验证", "验证码", "just a moment", "checking your browser", "anomaly"}
	rateLimitSignals = []string{"rate limit", "too many requests", "overloaded", "slow down", "限流", "rate-limited"}
)

func hasAny(haystack string, needles []string) bool {
	for _, needle := range needles {
		if strings.Contains(haystack, needle) {
			return true
		}
	}
	return false
}

// maxCooldown 是冷却上限（24 小时）：上游给出夸张的 Retry-After 时，
// 不能把一个后端永久钉死。
const maxCooldown = 24 * time.Hour

// parseRateLimitHints 解析 Retry-After（秒数或 HTTP 日期）与 X-RateLimit-Reset
// （Unix 秒，超过 1e11 按毫秒解释）。只接受 1-86400 秒，缺失或非法返回 0；
// 命中限流文案时也返回 true，由编排层套用缺省 60s。
func parseRateLimitHints(header http.Header, bodyLower string) (time.Duration, bool) {
	rateLimited := header.Get("Retry-After") != "" || header.Get("X-RateLimit-Reset") != "" ||
		hasAny(bodyLower, rateLimitSignals)
	if seconds := parseRetryAfter(header.Get("Retry-After")); seconds > 0 {
		return seconds, rateLimited
	}
	if seconds := parseRateLimitReset(header.Get("X-RateLimit-Reset")); seconds > 0 {
		return seconds, rateLimited
	}
	return 0, rateLimited
}

func parseRetryAfter(value string) time.Duration {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	if seconds, err := strconv.Atoi(value); err == nil {
		return clampCooldown(time.Duration(seconds) * time.Second)
	}
	if when, err := http.ParseTime(value); err == nil {
		return clampCooldown(time.Until(when))
	}
	return 0
}

func parseRateLimitReset(value string) time.Duration {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil || parsed <= 0 {
		return 0
	}
	if parsed > int64(1e11) {
		parsed /= 1000
	}
	return clampCooldown(time.Unix(parsed, 0).Sub(time.Now()))
}

func clampCooldown(d time.Duration) time.Duration {
	if d <= 0 {
		return 0
	}
	if d > maxCooldown {
		return maxCooldown
	}
	return d
}

// ---------------------------------------------------------------------------
// 结果卫生（§3.9.2 M17）
// ---------------------------------------------------------------------------

const maxResultURLBytes = 8192

var (
	bidiRanges     = [][2]rune{{0x202A, 0x202E}, {0x2066, 0x2069}}
	lineSeparators = []rune{0x2028, 0x2029}
)

func containsForbiddenControl(text string) bool {
	for _, r := range text {
		if r < 0x20 || (r >= 0x7f && r <= 0x9f) {
			return true
		}
		for _, pair := range lineSeparators {
			if r == pair {
				return true
			}
		}
		for _, pair := range bidiRanges {
			if r >= pair[0] && r <= pair[1] {
				return true
			}
		}
	}
	return false
}

// stripControlChars 清除 C0/C1 与双向控制符，保留正常空白与可见文字。
func stripControlChars(text string) string {
	if text == "" {
		return text
	}
	var builder strings.Builder
	builder.Grow(len(text))
	for _, r := range text {
		if r >= 0x20 && r <= 0x7e {
			builder.WriteRune(r)
			continue
		}
		if r < 0x20 || (r >= 0x7f && r <= 0x9f) {
			continue
		}
		if isForbiddenRange(r) {
			continue
		}
		builder.WriteRune(r)
	}
	return builder.String()
}

func isForbiddenRange(r rune) bool {
	for _, pair := range lineSeparators {
		if r == pair {
			return true
		}
	}
	for _, pair := range bidiRanges {
		if r >= pair[0] && r <= pair[1] {
			return true
		}
	}
	return false
}

// sanitizeResultURL 判定结果 URL 是否可用。只接受绝对 http/https，拒绝内嵌凭据、
// 控制符与超长 URL；不合格条目由调用方丢弃并计数。
func sanitizeResultURL(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > maxResultURLBytes {
		return "", false
	}
	if containsForbiddenControl(trimmed) {
		return "", false
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", false
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", false
	}
	if parsed.Host == "" {
		return "", false
	}
	if parsed.User != nil {
		return "", false
	}
	return parsed.String(), true
}

// sanitizeResultTexts 清除标题/摘要/站点名里的控制符，不改写正常文字。
func sanitizeResultTexts(result Result) Result {
	result.Title = stripControlChars(result.Title)
	result.Snippet = stripControlChars(result.Snippet)
	result.SiteName = stripControlChars(result.SiteName)
	return result
}

// normalizeProviderID 把配置侧的 id 映射到注册表 id（dsh 用连字符，本仓用下划线）。
func normalizeProviderID(id string) string {
	return strings.ReplaceAll(strings.TrimSpace(strings.ToLower(id)), "-", "_")
}

// isExplicitOnly 报告后端是否为模型内置引擎（显式专用）。
func isExplicitOnly(id string) bool {
	return operation_setting.IsModelBuiltinProvider(id)
}
