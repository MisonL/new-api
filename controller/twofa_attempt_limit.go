package controller

import (
	"sync"
	"time"
)

const (
	// twoFAAttemptMaxFailures 是窗口内允许的连续失败次数。6 位 TOTP 在 30 秒
	// 周期内的有效空间约 3x10^6，配合恢复窗口时成功率约 10^-4；限制到 5 次
	// 后，同一账号的暴力尝试需要按窗口分流，成本随失败次数线性上升。
	twoFAAttemptMaxFailures = 5
	// twoFAAttemptWindow 是失败计数的保留窗口。
	twoFAAttemptWindow = 15 * time.Minute
)

// twoFAAttemptLimitNow 允许测试注入时钟。
var twoFAAttemptLimitNow = time.Now

// twoFAAttemptTracker 按 pending 用户统计 2FA 登录失败次数。登录接口只有
// IP 级限流，换出口 IP 即可绕过；按用户计数把这个成本从「换 IP」提高到
// 「等待窗口」。进程内实现：多实例部署时各实例独立计数，仍能显著抬高
// 单 IP 池之外的尝试成本。
type twoFAAttemptTracker struct {
	mu       sync.Mutex
	failures map[int]twoFAAttemptRecord
}

type twoFAAttemptRecord struct {
	count    int
	windowAt time.Time
}

var twoFAAttemptLimiter = newTwoFAAttemptTracker()

func newTwoFAAttemptTracker() *twoFAAttemptTracker {
	return &twoFAAttemptTracker{failures: make(map[int]twoFAAttemptRecord)}
}

func (t *twoFAAttemptTracker) record(userID int) (twoFAAttemptRecord, bool) {
	now := twoFAAttemptLimitNow()
	rec, ok := t.failures[userID]
	if !ok || now.Sub(rec.windowAt) >= twoFAAttemptWindow {
		rec = twoFAAttemptRecord{windowAt: now}
	}
	return rec, ok
}

// Allow 在失败次数达到上限后拒绝该用户的 2FA 登录尝试。
func (t *twoFAAttemptTracker) Allow(userID int) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	rec, _ := t.record(userID)
	if rec.count == 0 {
		delete(t.failures, userID)
		return true
	}
	t.failures[userID] = rec
	return rec.count < twoFAAttemptMaxFailures
}

func (t *twoFAAttemptTracker) RecordFailure(userID int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	rec, _ := t.record(userID)
	rec.count++
	t.failures[userID] = rec
}

func (t *twoFAAttemptTracker) RecordSuccess(userID int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.failures, userID)
}
