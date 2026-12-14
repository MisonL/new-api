package common

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// AllowForRecord 占下的名额在请求结束前必须计入有效计数，否则一批并发请求
// 会在任何一个成功请求落账前同时通过预检。
func TestAllowForRecordCountsPendingPermits(t *testing.T) {
	limiter := &InMemoryRateLimiter{}
	now := time.Now()
	require.True(t, limiter.AllowForRecord("k", 2, 60, now))
	require.True(t, limiter.AllowForRecord("k", 2, 60, now))
	require.False(t, limiter.AllowForRecord("k", 2, 60, now),
		"未落账的占用也必须占用名额")
	require.Equal(t, 2, limiter.PendingCount("k", now))
}

// 请求失败（未记录结果）时释放占用，不消耗"仅成功"配额。
func TestReleaseReservedFreesPermit(t *testing.T) {
	limiter := &InMemoryRateLimiter{}
	now := time.Now()
	require.True(t, limiter.AllowForRecord("k", 1, 60, now))
	limiter.ReleaseReserved("k")
	require.True(t, limiter.AllowForRecord("k", 1, 60, now))
}

// 成功落账后占用结束、名额转为记录；窗口内后续请求仍被限制。
func TestRecordReservedConvertsPermitToEntry(t *testing.T) {
	limiter := &InMemoryRateLimiter{}
	now := time.Now()
	require.True(t, limiter.AllowForRecord("k", 1, 60, now))
	require.True(t, limiter.RecordReserved("k", 1, 60, now))
	require.Equal(t, 0, limiter.PendingCount("k", now))
	require.False(t, limiter.AllowForRecord("k", 1, 60, now),
		"已落账的记录仍占名额")
	// 窗口滑过之后重新放行。
	require.True(t, limiter.AllowForRecord("k", 1, 60, now.Add(61*time.Second)))
}

// 请求异常结束（占用未归还）留下的名额必须按 TTL 回收：否则一次 panic 会让
// 该用户永久被 429。
func TestExpiredReservationsAreSwept(t *testing.T) {
	limiter := &InMemoryRateLimiter{}
	now := time.Now()
	require.True(t, limiter.AllowForRecord("k", 1, 60, now))
	require.False(t, limiter.AllowForRecord("k", 1, 60, now))
	require.True(t, limiter.AllowForRecord("k", 1, 60, now.Add(reservationTTL+time.Second)),
		"超过占用 TTL 的悬挂名额必须被回收")
}

// 占用已被回收后落账：RecordReserved 返回 false，调用方据此不把本次当成
// 已记录的成功（宁可下次重新预检，也不写一条没人占过的记录）。
func TestRecordReservedAfterSweepReportsMiss(t *testing.T) {
	limiter := &InMemoryRateLimiter{}
	now := time.Now()
	require.True(t, limiter.AllowForRecord("k", 1, 60, now))
	later := now.Add(reservationTTL + time.Second)
	limiter.PendingCount("k", later) // 触发回收
	require.False(t, limiter.RecordReserved("k", 1, 60, later))
}
