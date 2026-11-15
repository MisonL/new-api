package common

import (
	"sync"
	"time"
)

type InMemoryRateLimiter struct {
	store              map[string]*[]int64
	mutex              sync.Mutex
	expirationDuration time.Duration
}

func (l *InMemoryRateLimiter) Init(expirationDuration time.Duration) {
	if l.store == nil {
		l.mutex.Lock()
		if l.store == nil {
			l.store = make(map[string]*[]int64)
			l.expirationDuration = expirationDuration
			if expirationDuration > 0 {
				go l.clearExpiredItems()
			}
		}
		l.mutex.Unlock()
	}
}

func (l *InMemoryRateLimiter) clearExpiredItems() {
	for {
		time.Sleep(l.expirationDuration)
		l.mutex.Lock()
		now := time.Now().Unix()
		for key := range l.store {
			queue := l.store[key]
			size := len(*queue)
			if size == 0 || now-(*queue)[size-1] > int64(l.expirationDuration.Seconds()) {
				delete(l.store, key)
			}
		}
		l.mutex.Unlock()
	}
}

// Allow 只读地判断一次请求是否会被放行，不写入计数。用于"配额只统计成功
// 请求"的场景：预检时不能把当前请求记进去，否则失败请求也会消耗配额，
// 与 Redis 版只按成功计数列表判定的语义不一致。
// Request parameter duration's unit is seconds
func (l *InMemoryRateLimiter) Allow(key string, maxRequestNum int, duration int64) bool {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	if maxRequestNum <= 0 {
		// 0 表示不限制，与 Request 在中间件层的解释保持一致。
		return true
	}
	queue, ok := l.store[key]
	if !ok {
		return true
	}
	now := time.Now().Unix()
	if len(*queue) < maxRequestNum {
		return true
	}
	return now-(*queue)[0] >= duration
}

// normalizeRateLimit 把后台配置的限流参数钳到安全区间：负数上限会��� make
// 拿到负容量而 panic，0 或负窗口会让每次请求都通过（限流被静默关闭）。
func normalizeRateLimit(maxRequestNum int, duration int64) (int, int64) {
	if maxRequestNum < 1 {
		maxRequestNum = 1
	}
	if duration < 1 {
		duration = 1
	}
	return maxRequestNum, duration
}

// Request parameter duration's unit is seconds
func (l *InMemoryRateLimiter) Request(key string, maxRequestNum int, duration int64) bool {
	maxRequestNum, duration = normalizeRateLimit(maxRequestNum, duration)
	l.mutex.Lock()
	defer l.mutex.Unlock()
	if l.store == nil {
		// Init 尚未调用（或测试直接构造零值）时按空存储处理，不能写 nil map。
		l.store = make(map[string]*[]int64)
	}
	// [old <-- new]
	queue, ok := l.store[key]
	now := time.Now().Unix()
	if ok {
		if len(*queue) < maxRequestNum {
			*queue = append(*queue, now)
			return true
		} else {
			if now-(*queue)[0] >= duration {
				*queue = (*queue)[1:]
				*queue = append(*queue, now)
				return true
			} else {
				return false
			}
		}
	} else {
		s := make([]int64, 0, maxRequestNum)
		l.store[key] = &s
		*(l.store[key]) = append(*(l.store[key]), now)
	}
	return true
}
