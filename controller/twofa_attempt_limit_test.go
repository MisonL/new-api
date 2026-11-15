package controller

import (
	"testing"
	"time"
)

// 2FA 登录码只有 IP 级限流，攻击者换出口 IP 就能无限重试 6 位 TOTP。
// 按 pending 用户计数，失败次数超过窗口上限后必须拒绝，成功路径清零。
func TestTwoFAAttemptLimiterLocksAfterRepeatedFailures(t *testing.T) {
	previous := twoFAAttemptLimiter
	twoFAAttemptLimiter = newTwoFAAttemptTracker()
	t.Cleanup(func() { twoFAAttemptLimiter = previous })

	const userID = 990001
	for i := 0; i < twoFAAttemptMaxFailures; i++ {
		if !twoFAAttemptLimiter.Allow(userID) {
			t.Fatalf("attempt %d must be allowed before the limit is reached", i+1)
		}
		twoFAAttemptLimiter.RecordFailure(userID)
	}
	if twoFAAttemptLimiter.Allow(userID) {
		t.Fatal("attempts past the limit must be rejected")
	}
	// 其他用户不受影响。
	if !twoFAAttemptLimiter.Allow(userID + 1) {
		t.Fatal("one user's failures must not lock another user")
	}
}

func TestTwoFAAttemptLimiterResetOnSuccess(t *testing.T) {
	previous := twoFAAttemptLimiter
	twoFAAttemptLimiter = newTwoFAAttemptTracker()
	t.Cleanup(func() { twoFAAttemptLimiter = previous })

	const userID = 990002
	for i := 0; i < twoFAAttemptMaxFailures-1; i++ {
		twoFAAttemptLimiter.RecordFailure(userID)
	}
	twoFAAttemptLimiter.RecordSuccess(userID)
	for i := 0; i < twoFAAttemptMaxFailures; i++ {
		twoFAAttemptLimiter.RecordFailure(userID)
	}
	if twoFAAttemptLimiter.Allow(userID) {
		t.Fatal("a successful login must clear the failure count")
	}
}

func TestTwoFAAttemptLimiterWindowExpires(t *testing.T) {
	previous := twoFAAttemptLimiter
	previousNow := twoFAAttemptLimitNow
	twoFAAttemptLimiter = newTwoFAAttemptTracker()
	base := time.Unix(1_800_000_000, 0)
	twoFAAttemptLimitNow = func() time.Time { return base }
	t.Cleanup(func() {
		twoFAAttemptLimiter = previous
		twoFAAttemptLimitNow = previousNow
	})

	const userID = 990003
	for i := 0; i < twoFAAttemptMaxFailures; i++ {
		twoFAAttemptLimiter.RecordFailure(userID)
	}
	if twoFAAttemptLimiter.Allow(userID) {
		t.Fatal("attempts inside the window must be rejected")
	}
	twoFAAttemptLimitNow = func() time.Time { return base.Add(twoFAAttemptWindow + time.Second) }
	if !twoFAAttemptLimiter.Allow(userID) {
		t.Fatal("the failure count must expire after the window")
	}
}
