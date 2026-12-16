package controller

import (
	"net"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	// loginFailureMax 是冷却触发前允许的连续失败次数。按用户名计数，换
	// 出口 IP 不再能绕过（登录路由的 CriticalRateLimit只按 IP）。
	loginFailureMax = 5
	// loginFailureWindow 是失败计数窗与触发上限后的冷却时长：账号级锁定
	// 抬高尝试成本，但到点自动解锁，正常用户敲错密码不会被永久封号。
	loginFailureWindow = 15 * time.Minute
	// loginFailureMaxEntries 是 tracker 的容量上限。每次失败都会写入一个
	// 以用户名为键的条目，且只会在这个用户名再次出现时清理；不设上限时，
	// 持续更换用户名的撞库请求会让 map 无限增长直到进程内存耗尽。超过
	// 上限时先按窗口清理过期条目，仍然超限就丢弃最旧的计数（代价是那批
	// 用户名暂时重新允许尝试，比内存耗尽更可取）。
	loginFailureMaxEntries = 10000
	// loginFailureSweepSlack 是触发清理前允许的溢出量。达到上限后每次写入
	// 都做全量清理会让持续攻击变成锁内 O(n log n) 的 CPU 消耗；留一段余量
	// 让清理摊薄到多次写入上，代价只是短暂超出上限。
	loginFailureSweepSlack = loginFailureMaxEntries / 4
	// loginFailureHardCap 是条目数的实际上界。
	loginFailureHardCap = loginFailureMaxEntries + loginFailureSweepSlack
)

type loginAttemptRecord struct {
	count        int
	windowAt     time.Time
	blockedUntil time.Time
}

// loginAttemptTracker 按用户名统计连续登录失败并施加冷却。进程内实现：
// 多实例部署时各实例独立计数，仍能显著抬高单 IP 池之外的凭证填充成本
// （与 twofa_attempt_limit 同一权衡）。冷却按用户名共享意味着知道用户名
// 的一方可以通过连错 5 次把账号锁 15 分钟：这是账号级限速的固有代价，
// 15 分钟自动解锁把利用面限制在可用性骚扰，撞库成本则从「换 IP」提高到
// 「等待窗口」。
type loginAttemptTracker struct {
	mu       sync.Mutex
	now      func() time.Time
	failures map[string]loginAttemptRecord
	lastGC   time.Time
}

var loginAttempts = newLoginAttemptTracker()

func newLoginAttemptTracker() *loginAttemptTracker {
	return &loginAttemptTracker{
		now:      time.Now,
		failures: make(map[string]loginAttemptRecord),
	}
}

// Allow 报告该用户名当前是否允许继续尝试。冷却过期后顺手清掉记录：
// 冷却结束后从 0 重新计，而不是解锁瞬间继续触发。
func (t *loginAttemptTracker) Allow(key string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	rec, ok := t.failures[key]
	if !ok {
		return true
	}
	now := t.now()
	if now.Before(rec.blockedUntil) {
		return false
	}
	if now.Sub(rec.windowAt) >= loginFailureWindow {
		delete(t.failures, key)
		return true
	}
	if !rec.blockedUntil.IsZero() {
		// 冷却结束但仍在计数窗内：清零重新累计。
		rec.count = 0
		rec.blockedUntil = time.Time{}
		t.failures[key] = rec
	}
	return true
}

// RecordFailure 累加失败计数；达到上限时进入冷却。距上次失败超过一个
// 窗口则从 0 重新计，避免长期零星输错累积成锁定。
func (t *loginAttemptTracker) RecordFailure(key string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	rec, ok := t.failures[key]
	if !ok || now.Sub(rec.windowAt) >= loginFailureWindow {
		rec = loginAttemptRecord{windowAt: now}
	}
	rec.count++
	if rec.count >= loginFailureMax {
		rec.count = loginFailureMax
		rec.blockedUntil = now.Add(loginFailureWindow)
	}
	t.failures[key] = rec
	if len(t.failures) > loginFailureHardCap || now.Sub(t.lastGC) >= loginFailureWindow {
		t.sweepLocked(now)
	}
}

// sweepLocked 清理过期条目，并在仍然超限时丢弃窗口最早的条目。调用方持锁。
func (t *loginAttemptTracker) sweepLocked(now time.Time) {
	t.lastGC = now
	for key, rec := range t.failures {
		// 仍在冷却中的条目不能因过期清理而删：提前解锁会削弱账号级限速。
		if now.Before(rec.blockedUntil) {
			continue
		}
		if now.Sub(rec.windowAt) >= loginFailureWindow {
			delete(t.failures, key)
		}
	}
	if len(t.failures) <= loginFailureMaxEntries {
		return
	}
	// 仍然超限：优先按 windowAt 从旧到新丢弃未冷却的条目；连未冷却的都
	// 不够时才动冷却中的条目，否则持续更换用户名（每个都凑满失败次数进入
	// 冷却）仍能把 map 撑到无界。被删的用户名会重新允许尝试，内存有界优先。
	type entry struct {
		key     string
		at      time.Time
		blocked bool
	}
	candidates := make([]entry, 0, len(t.failures))
	for key, rec := range t.failures {
		candidates = append(candidates, entry{key: key, at: rec.windowAt, blocked: now.Before(rec.blockedUntil)})
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].blocked != candidates[j].blocked {
			return !candidates[i].blocked
		}
		return candidates[i].at.Before(candidates[j].at)
	})
	excess := len(t.failures) - loginFailureMaxEntries
	for i := 0; i < len(candidates) && excess > 0; i++ {
		delete(t.failures, candidates[i].key)
		excess--
	}
}

// Clear 在密码校验通过后复位该用户名的计数。
func (t *loginAttemptTracker) Clear(key string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.failures, key)
}

// loginAttemptKey 归一化限流键：用户名与邮箱写法（大小写）不产生两个
// 独立计数桶。
func loginAttemptKey(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

// loginOriginAllowed 判定登录请求的来源。selfOrigin 是网关自己按本次
// 请求推导出的来源（协议 + 主机）。非浏览器客户端不带 Origin，继续放行；
// 浏览器请求要求完整来源相等，唯一的例外是双方主机都属于 loopback 家族
// （localhost、*.localhost、127.0.0.0/8、::1）：端口与协议差异不算跨站，
// 与浏览器 SameSite 对 localhost 的口径一致；旧桌面端 WebView
// （tauri.localhost）与本机多端口部署依赖这一条。
func loginOriginAllowed(origin string, selfOrigin string) bool {
	origin = strings.TrimSpace(origin)
	if origin == "" {
		return true
	}
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Host == "" || parsed.Scheme == "" {
		// "null"（sandboxed iframe）与畸形来源一律拒绝。
		return false
	}
	self, err := url.Parse(selfOrigin)
	if err != nil || self.Host == "" {
		return false
	}
	if strings.EqualFold(parsed.Scheme, self.Scheme) && strings.EqualFold(parsed.Host, self.Host) {
		return true
	}
	return isLoopbackHost(stripHostPort(parsed.Host)) && isLoopbackHost(stripHostPort(self.Host))
}

func stripHostPort(hostport string) string {
	if host, _, err := net.SplitHostPort(hostport); err == nil {
		return host
	}
	return strings.Trim(hostport, "[]")
}

func isLoopbackHost(host string) bool {
	lower := strings.ToLower(host)
	if lower == "localhost" || strings.HasSuffix(lower, ".localhost") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

// loginRequestBlockedByOrigin 汇总 Origin 与 Sec-Fetch-Site 两个来源信号。
// 浏览器 POST 必带 Origin，缺 Origin 时仍校验 Sec-Fetch-Site，防止把
// Origin 剥掉冒充非浏览器客户端。
func loginRequestBlockedByOrigin(c *gin.Context) bool {
	scheme := "http"
	if c.Request.TLS != nil {
		scheme = "https"
	}
	if forwarded := strings.TrimSpace(c.GetHeader("X-Forwarded-Proto")); forwarded != "" {
		if idx := strings.Index(forwarded, ","); idx >= 0 {
			forwarded = forwarded[:idx]
		}
		scheme = strings.TrimSpace(forwarded)
	}
	if !loginOriginAllowed(c.GetHeader("Origin"), scheme+"://"+c.Request.Host) {
		return true
	}
	if site := strings.TrimSpace(c.GetHeader("Sec-Fetch-Site")); site == "cross-site" {
		return true
	}
	return false
}
