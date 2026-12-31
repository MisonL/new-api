package service

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"golang.org/x/net/proxy"
)

var (
	httpClient      *http.Client
	proxyClientLock sync.Mutex
	proxyClients    = make(map[string]*http.Client)
)

// DefaultUserAgent is used when an upstream request has no explicit client identity.
// Keep it stable and browser-shaped without exposing the gateway implementation name.
// Chromium uses this compatibility platform token on both Intel and Apple Silicon
// Macs; the actual ARM signal is carried by UA Client Hints.
const (
	DefaultUserAgent        = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/151.0.7922.138 Safari/537.36"
	DefaultUserAgentArch    = `"arm"`
	DefaultUserAgentBitness = `"64"`
)

// ApplyDefaultUserAgent preserves every explicit User-Agent, including an explicitly
// empty header, and only fills the value that net/http would otherwise synthesize.
func ApplyDefaultUserAgent(req *http.Request) {
	if req == nil {
		return
	}
	if req.Header == nil {
		req.Header = make(http.Header)
	}
	ApplyDefaultUserAgentHeader(req.Header)
}

// ApplyDefaultUserAgentHeader applies DefaultUserAgent to protocol handshakes
// that are represented by an http.Header instead of an http.Request.
func ApplyDefaultUserAgentHeader(headers http.Header) {
	if headers == nil {
		return
	}
	if values, exists := headers["User-Agent"]; exists {
		for name := range headers {
			if name != "User-Agent" && strings.EqualFold(name, "User-Agent") {
				delete(headers, name)
			}
		}
		headers["User-Agent"] = values
		return
	}
	for name, values := range headers {
		if !strings.EqualFold(name, "User-Agent") {
			continue
		}
		delete(headers, name)
		headers["User-Agent"] = values
		return
	}
	headers.Set("User-Agent", DefaultUserAgent)
	// On Apple Silicon Chrome, ARM is exposed as the high-entropy UA Client Hint
	// value "arm", not as "arm64" in the traditional User-Agent string.
	headers.Set("Sec-CH-UA-Arch", DefaultUserAgentArch)
	headers.Set("Sec-CH-UA-Bitness", DefaultUserAgentBitness)
}

type defaultUserAgentTransport struct {
	base http.RoundTripper
}

func (t defaultUserAgentTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req == nil {
		return nil, fmt.Errorf("nil HTTP request")
	}
	if _, exists := req.Header["User-Agent"]; exists {
		return t.base.RoundTrip(req)
	}
	requestCopy := req.Clone(req.Context())
	ApplyDefaultUserAgent(requestCopy)
	return t.base.RoundTrip(requestCopy)
}

func (t defaultUserAgentTransport) CloseIdleConnections() {
	if closer, ok := t.base.(interface{ CloseIdleConnections() }); ok {
		closer.CloseIdleConnections()
	}
}

func withDefaultUserAgentTransport(transport http.RoundTripper) http.RoundTripper {
	if transport == nil {
		transport = http.DefaultTransport
	}
	return defaultUserAgentTransport{base: transport}
}

// ssrfGuardedTransport validates only requests that explicitly opt into the
// user-controlled fetch URL boundary. Direct connections and SOCKS requests pin
// to the validated addresses; HTTP proxies receive a validated IP target.
type ssrfGuardedTransport struct {
	base            *http.Transport
	pinValidatedIPs bool
}

func (t ssrfGuardedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req == nil || req.URL == nil {
		return nil, fmt.Errorf("nil HTTP request or URL")
	}
	fetchSetting := system_setting.GetFetchSettingSnapshot()
	if allowPrivate, isFetch := common.FetchSSRFAllowPrivate(req.Context()); isFetch {
		// 内置搜索 fetch 端点：私网决定来自请求标记（显式传入），不读全局
		// AllowPrivateIp，也不受全局 EnableSSRFProtection 开关的 fail-open
		// 早退影响；开关关闭时的入口拒绝由 search.Fetch 负责 fail-closed，
		// transport 侧对 fetch 标记请求一律逐跳校验并 pin。
		validatedIPs, err := common.ValidateURLForFetch(
			req.Context(),
			req.URL.String(),
			allowPrivate,
			fetchSSRFPolicyFromSetting(),
		)
		if err != nil {
			return nil, fmt.Errorf("SSRF destination validation failed: %w", err)
		}
		return t.roundTripPinned(req, validatedIPs)
	}
	if !common.RequiresSSRFValidation(req.Context()) {
		return t.base.RoundTrip(req)
	}
	if !fetchSetting.EnableSSRFProtection {
		return t.base.RoundTrip(req)
	}
	validatedIPs, err := common.ValidateURLWithFetchSettingAndResolveContextOptions(
		req.Context(),
		req.URL.String(),
		fetchSetting.EnableSSRFProtection,
		fetchSetting.AllowPrivateIp,
		fetchSetting.DomainFilterMode,
		fetchSetting.IpFilterMode,
		fetchSetting.DomainList,
		fetchSetting.IpList,
		fetchSetting.AllowedPorts,
		fetchSetting.ApplyIPFilterForDomain,
		true,
	)
	if err != nil {
		return nil, fmt.Errorf("SSRF destination validation failed: %w", err)
	}
	return t.roundTripPinned(req, validatedIPs)
}

// roundTripPinned 是两条校验路径（全局 fetch 策略与 fetch 端点显式策略）共用
// 的发送尾部：HTTP 代理请求改为连到已校验的目标地址，直连请求用
// WithValidatedURLIPs 把连接 pin 在校验过的 DNS 结果上，避免 DNS 重绑定
// TOCTOU 窗口。
func (t ssrfGuardedTransport) roundTripPinned(req *http.Request, validatedIPs []net.IP) (*http.Response, error) {
	proxyURL, proxyErr := proxyURLForRequest(t.base, req)
	if proxyErr != nil {
		return nil, fmt.Errorf("SSRF proxy selection failed: %w", proxyErr)
	}
	if proxyURL != nil && len(validatedIPs) > 0 {
		return roundTripValidatedHTTPProxyTargets(t.base, proxyURL, req, validatedIPs)
	}
	shouldPin := t.pinValidatedIPs
	if !shouldPin || len(validatedIPs) == 0 || net.ParseIP(req.URL.Hostname()) != nil {
		return t.base.RoundTrip(req)
	}
	requestCopy := req.Clone(common.WithValidatedURLIPs(req.Context(), req.URL.Hostname(), validatedIPs))
	return t.base.RoundTrip(requestCopy)
}

// fetchSSRFPolicyFromSetting 把全局 FetchSetting 快照转成 fetch 校验策略。
// 只取黑白名单与端口白名单；私网决定由请求标记显式传入，EnableSSRFProtection
// 开关与全局 AllowPrivateIp 都不参与 fetch 路径。
func fetchSSRFPolicyFromSetting() common.FetchSSRFPolicy {
	fetchSetting := system_setting.GetFetchSettingSnapshot()
	return common.FetchSSRFPolicy{
		DomainFilterMode:       fetchSetting.DomainFilterMode,
		DomainList:             fetchSetting.DomainList,
		IpFilterMode:           fetchSetting.IpFilterMode,
		IpList:                 fetchSetting.IpList,
		AllowedPorts:           fetchSetting.AllowedPorts,
		ApplyIPFilterForDomain: fetchSetting.ApplyIPFilterForDomain,
	}
}

func proxyURLForRequest(transport *http.Transport, req *http.Request) (*url.URL, error) {
	if transport == nil || transport.Proxy == nil {
		return nil, nil
	}
	return transport.Proxy(req)
}

// requestForValidatedHTTPProxyTarget makes an HTTP proxy connect to the
// address that passed SSRF validation instead of resolving the original
// hostname on the proxy host. Host and TLS SNI remain the original hostname
// so virtual hosting and certificate verification continue to work.
func requestForValidatedHTTPProxyTarget(transport *http.Transport, proxyURL *url.URL, req *http.Request, ip net.IP) (*http.Request, *http.Transport, error) {
	if transport == nil || proxyURL == nil || req == nil || req.URL == nil || ip == nil {
		return nil, nil, fmt.Errorf("invalid validated proxy request")
	}
	requestCopy := req.Clone(common.WithValidatedURLIPSPinningDisabled(req.Context()))
	originalHost := req.URL.Host
	originalHostname := req.URL.Hostname()
	port := req.URL.Port()
	if port == "" {
		if req.URL.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	requestCopy.URL.Host = net.JoinHostPort(ip.String(), port)
	// net/http uses Request.Host for both the Host header and the authority in
	// an absolute-form HTTP proxy request. Keep the original Host for virtual
	// host routing, but put the validated address in URL.Opaque so the proxy
	// request line cannot switch back to the unvalidated hostname. HTTPS proxy
	// requests use CONNECT and must retain an empty Opaque value so the request
	// inside the tunnel remains origin-form.
	if req.URL.Scheme == "http" {
		proxyTargetPath := requestCopy.URL.EscapedPath()
		if proxyTargetPath == "" {
			proxyTargetPath = "/"
		}
		if requestCopy.URL.ForceQuery || requestCopy.URL.RawQuery != "" {
			proxyTargetPath += "?" + requestCopy.URL.RawQuery
		}
		requestCopy.URL.Opaque = "//" + requestCopy.URL.Host + proxyTargetPath
	}
	if requestCopy.Host == "" {
		requestCopy.Host = originalHost
	}
	transportCopy := transport.Clone()
	transportCopy.Proxy = http.ProxyURL(proxyURL)
	// This transport is created for one validated target only and is never put
	// in the shared client cache. Disable keep-alives so a response that is not
	// fully consumed cannot leave an idle connection owned by an unreachable
	// transport clone.
	transportCopy.DisableKeepAlives = true
	if req.URL.Scheme == "https" {
		var tlsConfig *tls.Config
		if transportCopy.TLSClientConfig != nil {
			tlsConfig = transportCopy.TLSClientConfig.Clone()
		} else {
			tlsConfig = &tls.Config{}
		}
		tlsConfig.ServerName = originalHostname
		transportCopy.TLSClientConfig = tlsConfig
	}
	return requestCopy, transportCopy, nil
}

func roundTripValidatedHTTPProxyTargets(transport *http.Transport, proxyURL *url.URL, req *http.Request, ips []net.IP) (*http.Response, error) {
	if transport == nil || proxyURL == nil || req == nil || req.URL == nil {
		return nil, fmt.Errorf("invalid validated proxy request")
	}
	replayableBody := req.Body == nil || req.Body == http.NoBody || req.GetBody != nil
	replayableRequest := isIdempotentHTTPMethod(req.Method) && replayableBody
	var lastErr error
	attempts := 0
	for _, ip := range ips {
		if ip == nil {
			continue
		}
		if attempts > 0 && !replayableRequest {
			break
		}
		attemptReq := req
		if attempts > 0 {
			attemptReq = req.Clone(req.Context())
			if req.Body != nil && req.Body != http.NoBody {
				body, err := req.GetBody()
				if err != nil {
					return nil, fmt.Errorf("replay request body for validated proxy fallback: %w", err)
				}
				attemptReq.Body = body
			}
		}
		proxyRequest, proxyTransport, err := requestForValidatedHTTPProxyTarget(transport, proxyURL, attemptReq, ip)
		if err != nil {
			return nil, err
		}
		attempts++
		resp, err := proxyTransport.RoundTrip(proxyRequest)
		if err == nil {
			proxyTransport.CloseIdleConnections()
			return resp, nil
		}
		proxyTransport.CloseIdleConnections()
		lastErr = err
		if req.Context().Err() != nil {
			return nil, req.Context().Err()
		}
	}
	if attempts == 0 {
		return nil, fmt.Errorf("validated proxy request has no usable target address")
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("validated proxy request failed without an error")
}

func isIdempotentHTTPMethod(method string) bool {
	switch strings.ToUpper(strings.TrimSpace(method)) {
	case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodPut, http.MethodDelete, http.MethodTrace:
		return true
	default:
		return false
	}
}

func (t ssrfGuardedTransport) CloseIdleConnections() {
	if t.base != nil {
		t.base.CloseIdleConnections()
	}
}

func withSSRFProtectionTransport(transport *http.Transport, pinValidatedIPs bool) http.RoundTripper {
	if transport == nil {
		transport = http.DefaultTransport.(*http.Transport).Clone()
	}
	originalDialContext := transport.DialContext
	if originalDialContext == nil {
		dialer := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
		originalDialContext = dialer.DialContext
	}
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if !pinValidatedIPs || common.ValidatedURLIPSPinningDisabled(ctx) {
			return originalDialContext(ctx, network, address)
		}
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return originalDialContext(ctx, network, address)
		}
		validatedIPs := common.ValidatedURLIPs(ctx, host)
		if len(validatedIPs) == 0 {
			return originalDialContext(ctx, network, address)
		}
		var lastErr error
		for _, ip := range validatedIPs {
			if ip == nil {
				continue
			}
			conn, dialErr := originalDialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			if dialErr == nil {
				return conn, nil
			}
			lastErr = dialErr
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
		}
		if lastErr != nil {
			return nil, lastErr
		}
		return originalDialContext(ctx, network, address)
	}
	return ssrfGuardedTransport{base: transport, pinValidatedIPs: pinValidatedIPs}
}

func checkRedirect(req *http.Request, via []*http.Request) error {
	return checkRedirectWithRemoteDNSMode(req, via, false)
}

// checkRedirectWithRemoteDNS is used by SOCKS clients. Marking the redirect
// request before the client appends it to the redirect chain preserves the
// transport policy for the next hop; each destination is still resolved and
// validated before the connection is pinned.
func checkRedirectWithRemoteDNS(req *http.Request, via []*http.Request) error {
	return checkRedirectWithRemoteDNSMode(req, via, true)
}

// redirectSafeHeaders 是跨源跳转时保留的请求头白名单。其余头（渠道 API key、
// 请求头模板里的自定义凭据、逐跳头）一律丢弃。
var redirectSafeHeaders = map[string]struct{}{
	"Accept":            {},
	"Accept-Encoding":   {},
	"Accept-Language":   {},
	"User-Agent":        {},
	"Range":             {},
	"If-Range":          {},
	"If-None-Match":     {},
	"If-Modified-Since": {},
	"Cache-Control":     {},
	"Pragma":            {},
	"Referer":           {},
}

// stripChannelCredentialsOnCrossOriginRedirect 在跳转目标主机与上一跳不同时
// 只保留安全头。net/http 只按域剥离 Authorization/Cookie/Proxy-Authorization，
// 渠道密钥常用的 x-goog-api-key、api-key、请求头模板里的任意自定义头都会
// 被原样带到重定向目标：上游一个开放重定向就能换走渠道凭证。
func stripChannelCredentialsOnCrossOriginRedirect(req *http.Request, via []*http.Request) {
	if req == nil || req.URL == nil || len(via) == 0 || via[len(via)-1] == nil || via[len(via)-1].URL == nil {
		return
	}
	previousHost := strings.ToLower(via[len(via)-1].URL.Hostname())
	nextHost := strings.ToLower(req.URL.Hostname())
	if previousHost == "" || nextHost == "" || previousHost == nextHost {
		return
	}
	for name := range req.Header {
		if _, ok := redirectSafeHeaders[http.CanonicalHeaderKey(name)]; !ok {
			req.Header.Del(name)
		}
	}
}

func checkRedirectWithRemoteDNSMode(req *http.Request, via []*http.Request, remoteDNS bool) error {
	stripChannelCredentialsOnCrossOriginRedirect(req, via)
	if !common.RequiresSSRFValidation(req.Context()) {
		if len(via) >= 10 {
			return fmt.Errorf("stopped after 10 redirects")
		}
		return nil
	}
	fetchSetting := system_setting.GetFetchSettingSnapshot()
	if remoteDNS && !common.UsesSSRFRemoteDNS(req.Context()) {
		// Client.Do keeps this request pointer and copies its context into the
		// next redirect request after CheckRedirect returns. Mutating the request
		// value here therefore carries the remote-DNS decision across the whole
		// redirect chain without weakening the unmarked relay path.
		*req = *req.WithContext(common.WithSSRFRemoteDNS(req.Context()))
	}
	urlStr := req.URL.String()
	if _, err := common.ValidateURLWithFetchSettingAndResolveContextOptions(req.Context(), urlStr, fetchSetting.EnableSSRFProtection, fetchSetting.AllowPrivateIp, fetchSetting.DomainFilterMode, fetchSetting.IpFilterMode, fetchSetting.DomainList, fetchSetting.IpList, fetchSetting.AllowedPorts, fetchSetting.ApplyIPFilterForDomain, true); err != nil {
		return fmt.Errorf("redirect to %s blocked: %v", urlStr, err)
	}
	if len(via) >= 10 {
		return fmt.Errorf("stopped after 10 redirects")
	}
	return nil
}

// fetchRedirectKeepHeaders 是 fetch 重定向跨 origin（或 https 降级 http）时
// 保留的请求头白名单：只有抓取语义需要的 UA 与内容协商头。Cookie、
// Authorization、Referer 与其余自定义头一律剥离。
var fetchRedirectKeepHeaders = map[string]struct{}{
	"User-Agent":      {},
	"Accept":          {},
	"Accept-Language": {},
}

// stripFetchSensitiveHeaders 按白名单剥离请求头。由 checkRedirectForFetch 在
// 每一跳调用：net/http 每跳都会从初始请求重新复制 header，因此 sticky 语义
// 必须靠逐跳重剥实现，剥一次拦不住后续跳把凭据带回来。
func stripFetchSensitiveHeaders(header http.Header) {
	if header == nil {
		return
	}
	for name := range header {
		if _, keep := fetchRedirectKeepHeaders[http.CanonicalHeaderKey(name)]; !keep {
			header.Del(name)
		}
	}
}

// effectivePort 返回 URL 的有效端口（显式端口或 scheme 默认端口）。
func effectivePort(u *url.URL) string {
	if u == nil {
		return ""
	}
	if port := u.Port(); port != "" {
		return port
	}
	if strings.EqualFold(u.Scheme, "https") {
		return "443"
	}
	return "80"
}

// sameFetchOrigin 按 scheme、小写 host 与有效端口比较 origin。scheme 参与
// 比较，https 降级 http 天然视为跨源。
func sameFetchOrigin(a, b *url.URL) bool {
	if a == nil || b == nil {
		return false
	}
	return strings.EqualFold(a.Scheme, b.Scheme) &&
		strings.EqualFold(a.Hostname(), b.Hostname()) &&
		effectivePort(a) == effectivePort(b)
}

// fetchChainCrossedOrigin 判断"当前跳为止"的重定向链是否发生过跨 origin 或
// https 降级。sticky 语义：一旦跨越，后续所有跳都剥离敏感头，回到原 host 也
// 不恢复。via 保存的是各跳实际发出的请求（CheckRedirect 的原地修改会保留在
// 请求值里），因此从 via 逐段推导不需要在请求对象之间传递额外状态；最后一段
// 用 via 末项与当前跳 URL 比较，当前跳正是跨界跳时同样立即剥离。
func fetchChainCrossedOrigin(via []*http.Request, next *url.URL) bool {
	crossed := func(from, to *url.URL) bool {
		return from != nil && to != nil && !sameFetchOrigin(from, to)
	}
	for i := 1; i < len(via); i++ {
		if via[i] == nil || via[i].URL == nil || via[i-1] == nil {
			continue
		}
		if crossed(via[i-1].URL, via[i].URL) {
			return true
		}
	}
	if len(via) > 0 && via[len(via)-1] != nil {
		return crossed(via[len(via)-1].URL, next)
	}
	return false
}

// checkRedirectForFetch 是 fetch 端点客户端的逐跳重定向校验：最多跟随 5 跳
// （via 含初始请求，长度超过 5 即第 6 跳）；每跳用 ValidateURLForFetch 复检
// 目标（私网决定来自请求标记，不读全局策略）；跨界或已跨界后按白名单剥离
// 请求头。校验与剥离独立于全局 WithSSRFValidation 重定向路径
// （checkRedirectWithRemoteDNSMode），后者读全局私网策略且白名单含 Referer，
// 不满足 fetch 的更严策略。
func checkRedirectForFetch(req *http.Request, via []*http.Request) error {
	if req == nil || req.URL == nil {
		return fmt.Errorf("invalid fetch redirect request")
	}
	if len(via) > 5 {
		return fmt.Errorf("stopped after 5 fetch redirects")
	}
	allowPrivate, marked := common.FetchSSRFAllowPrivate(req.Context())
	if !marked {
		return fmt.Errorf("fetch redirect request is missing the fetch SSRF policy marker")
	}
	if _, err := common.ValidateURLForFetch(req.Context(), req.URL.String(), allowPrivate, fetchSSRFPolicyFromSetting()); err != nil {
		return fmt.Errorf("redirect to %s blocked: %v", req.URL.String(), err)
	}
	if fetchChainCrossedOrigin(via, req.URL) {
		stripFetchSensitiveHeaders(req.Header)
	}
	return nil
}

// newRelayTransport 构造共享中继 Transport。
// ResponseHeaderTimeout 只限制等待响应头的时间，不会切断已经开始的流；
// RELAY_TIMEOUT=0（默认）时 client 没有整体超时，没有这个上限的话，上游
// 接受连接后迟迟不发响应头会让请求一直挂住。
func newRelayTransport() *http.Transport {
	transport := &http.Transport{
		ForceAttemptHTTP2: true,
		Proxy:             http.ProxyFromEnvironment, // Support HTTP_PROXY, HTTPS_PROXY, NO_PROXY env vars
	}
	applyRelayTransportPoolSettings(transport)
	if common.TLSInsecureSkipVerify {
		transport.TLSClientConfig = common.InsecureTLSConfig
	}
	return transport
}

// applyRelayTransportPoolSettings 把连接池与超时口径一次性应用到中继 Transport：
// 空闲连接数、每主机空闲上限、每主机在途上限与等待响应头的期限。直连与显式代理
// （http/https、socks5）必须走同一个入口：改之前三处各自复制一份字面量，且三处都
// 没有设 IdleConnTimeout，Go 的语义是空闲连接永不过期，上游 keep-alive 连接会一直
// 占着 fd 与读写缓冲，直到进程重启或人工 ResetProxyClientCache。
// IdleConnTimeout 取 0 表示「不设」，与 RELAY_RESPONSE_HEADER_TIMEOUT 的 0 同义。
func applyRelayTransportPoolSettings(transport *http.Transport) {
	if transport == nil {
		return
	}
	transport.MaxIdleConns = common.RelayMaxIdleConns
	transport.MaxIdleConnsPerHost = common.RelayMaxIdleConnsPerHost
	transport.MaxConnsPerHost = constant.RelayMaxConnsPerHost
	if constant.RelayIdleConnTimeout > 0 {
		transport.IdleConnTimeout = time.Duration(constant.RelayIdleConnTimeout) * time.Second
	} else {
		transport.IdleConnTimeout = 0
	}
	applyRelayResponseHeaderTimeout(transport)
}

func applyRelayResponseHeaderTimeout(transport *http.Transport) {
	if transport == nil || constant.RelayResponseHeaderTimeout <= 0 {
		return
	}
	transport.ResponseHeaderTimeout = time.Duration(constant.RelayResponseHeaderTimeout) * time.Second
}

func InitHttpClient() {
	transport := newRelayTransport()

	if common.RelayTimeout == 0 {
		httpClient = &http.Client{
			Transport:     withDefaultUserAgentTransport(withSSRFProtectionTransport(transport, true)),
			CheckRedirect: checkRedirect,
		}
	} else {
		httpClient = &http.Client{
			Transport:     withDefaultUserAgentTransport(withSSRFProtectionTransport(transport, true)),
			Timeout:       time.Duration(common.RelayTimeout) * time.Second,
			CheckRedirect: checkRedirect,
		}
	}
}

func GetHttpClient() *http.Client {
	return httpClient
}

// NewSearchBackendHTTPClient 返回用于搜索后端请求的客户端。浅拷贝共享 client
// 以复用代理配置、Transport 与连接池，但必须做两处覆盖：
//   - Timeout 置 0：InitHttpClient 在 RELAY_TIMEOUT>0 时给共享 client 设了整体
//     超时，不置 0 会与 context.WithTimeout 的单次/总预算冲突并静默截断；
//   - CheckRedirect 返回 http.ErrUseLastResponse：搜索端点由管理员固定配置，
//     不允许一次搜索把查询或凭据带到未配置的重定向目标；3xx 由调用方按
//     transient 分类处理，不重试、直接回退。
//
// InitHttpClient 之前返回错误，不隐式另建一套客户端。
func NewSearchBackendHTTPClient() (*http.Client, error) {
	if httpClient == nil {
		return nil, errors.New("http client is not initialized")
	}
	cloned := *httpClient
	cloned.Timeout = 0
	cloned.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &cloned, nil
}

// NewFetchEndpointHTTPClient 返回内置搜索 fetch 端点使用的客户端。浅拷贝共享
// client 以复用代理配置、Transport（含逐跳 SSRF 校验与 IP pin）与连接池，但
// 必须做两处覆盖：
//   - Timeout 置 0：fetch 的时长只由调用方 context（fetch_timeout_ms）控制，
//     不继承 RELAY_TIMEOUT，避免更短的整体超时静默截断；
//   - CheckRedirect 换成 fetch 专用逐跳校验：最多 5 跳，每跳用
//     ValidateURLForFetch（私网决定来自请求标记）复检目标，跨 origin 或
//     https 降级 http 后只保留 UA/Accept/Accept-Language，回到原 host 也不
//     恢复 Cookie/Authorization/Referer。
//
// 私网决定由调用方放在初始请求 context 的 WithFetchSSRFValidation 标记里，
// 本函数不接收 allowPrivate 参数。InitHttpClient 之前返回错误，不隐式另建
// 一套客户端。
func NewFetchEndpointHTTPClient() (*http.Client, error) {
	if httpClient == nil {
		return nil, errors.New("http client is not initialized")
	}
	cloned := *httpClient
	cloned.Timeout = 0
	cloned.CheckRedirect = checkRedirectForFetch
	return &cloned, nil
}

// GetHttpClientWithProxy returns the default client or a proxy-enabled one when proxyURL is provided.
func GetHttpClientWithProxy(proxyURL string) (*http.Client, error) {
	if proxyURL == "" {
		return GetHttpClient(), nil
	}
	return NewProxyHttpClient(proxyURL)
}

// ResetProxyClientCache 清空代理客户端缓存，确保下次使用时重新初始化
func ResetProxyClientCache() {
	proxyClientLock.Lock()
	defer proxyClientLock.Unlock()
	for _, client := range proxyClients {
		if closer, ok := client.Transport.(interface{ CloseIdleConnections() }); ok {
			closer.CloseIdleConnections()
		}
	}
	proxyClients = make(map[string]*http.Client)
}

// NewProxyHttpClient 创建支持代理的 HTTP 客户端
func NewProxyHttpClient(proxyURL string) (*http.Client, error) {
	if proxyURL == "" {
		if client := GetHttpClient(); client != nil {
			return client, nil
		}
		// 不回落 http.DefaultClient：它没有连接池口径、没有响应头超时、没有 SSRF
		// 防护与统一 UA，等于把一次中继换成完全不受控的出站请求。与
		// NewSearchBackendHTTPClient 同口径——未初始化就显式失败，让调用方看到原因。
		return nil, errors.New("relay HTTP client is not initialized")
	}

	proxyClientLock.Lock()
	if client, ok := proxyClients[proxyURL]; ok {
		proxyClientLock.Unlock()
		return client, nil
	}
	proxyClientLock.Unlock()

	parsedURL, err := url.Parse(proxyURL)
	if err != nil {
		return nil, err
	}

	switch parsedURL.Scheme {
	case "http", "https":
		transport := &http.Transport{
			ForceAttemptHTTP2: true,
			Proxy:             http.ProxyURL(parsedURL),
		}
		applyRelayTransportPoolSettings(transport)
		if common.TLSInsecureSkipVerify {
			transport.TLSClientConfig = common.InsecureTLSConfig
		}
		client := &http.Client{
			Transport:     withDefaultUserAgentTransport(withSSRFProtectionTransport(transport, false)),
			CheckRedirect: checkRedirect,
		}
		client.Timeout = time.Duration(common.RelayTimeout) * time.Second
		proxyClientLock.Lock()
		proxyClients[proxyURL] = client
		proxyClientLock.Unlock()
		return client, nil

	case "socks5", "socks5h":
		// 获取认证信息
		var auth *proxy.Auth
		if parsedURL.User != nil {
			auth = &proxy.Auth{
				User:     parsedURL.User.Username(),
				Password: "",
			}
			if password, ok := parsedURL.User.Password(); ok {
				auth.Password = password
			}
		}

		// 创建 SOCKS5 代理拨号器
		// proxy.SOCKS5 使用 tcp 参数，所有 TCP 连接包括 DNS 查询都将通过代理进行。行为与 socks5h 相同
		dialer, err := proxy.SOCKS5("tcp", parsedURL.Host, auth, proxy.Direct)
		if err != nil {
			return nil, err
		}

		transport := &http.Transport{
			ForceAttemptHTTP2: true,
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				if contextDialer, ok := dialer.(proxy.ContextDialer); ok {
					return contextDialer.DialContext(ctx, network, addr)
				}
				// x/net/proxy dialers supplied by extensions may not implement
				// ContextDialer. Keep cancellation observable in that case and
				// close a late connection instead of handing it to net/http.
				type dialResult struct {
					conn net.Conn
					err  error
				}
				resultCh := make(chan dialResult, 1)
				go func() {
					conn, err := dialer.Dial(network, addr)
					resultCh <- dialResult{conn: conn, err: err}
				}()
				select {
				case result := <-resultCh:
					return result.conn, result.err
				case <-ctx.Done():
					go func() {
						result := <-resultCh
						if result.conn != nil {
							_ = result.conn.Close()
						}
					}()
					return nil, ctx.Err()
				}
			},
		}
		applyRelayTransportPoolSettings(transport)
		if common.TLSInsecureSkipVerify {
			transport.TLSClientConfig = common.InsecureTLSConfig
		}

		// Keep the hostname intact for the remote-DNS case; protected requests
		// with domain IP filtering enabled are pinned to their validated IP.
		client := &http.Client{Transport: withDefaultUserAgentTransport(withSSRFProtectionTransport(transport, true)), CheckRedirect: checkRedirectWithRemoteDNS}
		client.Timeout = time.Duration(common.RelayTimeout) * time.Second
		proxyClientLock.Lock()
		proxyClients[proxyURL] = client
		proxyClientLock.Unlock()
		return client, nil

	default:
		return nil, fmt.Errorf("unsupported proxy scheme: %s, must be http, https, socks5 or socks5h", parsedURL.Scheme)
	}
}
