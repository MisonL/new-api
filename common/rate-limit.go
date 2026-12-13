package common

import (
	"sync"
	"time"
)

type InMemoryRateLimiter struct {
	store              map[string]*[]int64
	mutex              sync.Mutex
	expirationDuration time.Duration
	cleanupStarted     bool
	// reservations 记录 AllowForRecord 占下、尚未落账的名额及其占用时刻。
	reservations *reservationBook
	// reservationsInit 保证预约簿的懒初始化只执行一次：RecordReserved /
	// ReleaseReserved 在 l.mutex 之外调用 reservationBook()，两个 goroutine
	// 同时看到 nil 会各自建一本，后写者覆盖前者，先建的簿连同其中的预约
	// 一起丢失。
	reservationsInit sync.Once
}

// reservationBook tracks permits taken by AllowForRecord before the request
// outcome is known. Entries older than reservationTTL are swept: a request
// that never finished (panic, abandoned goroutine) must not hold a permit
// forever.
type reservationBook struct {
	mutex sync.Mutex
	byKey map[string][]time.Time
}

const reservationTTL = 10 * time.Minute

func (l *InMemoryRateLimiter) Init(expirationDuration time.Duration) {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	if l.store == nil {
		l.store = make(map[string]*[]int64)
		l.expirationDuration = expirationDuration
		if expirationDuration > 0 {
			l.cleanupStarted = true
			go l.clearExpiredItems()
		}
		return
	}
	// 同一 store 被多个限流器共享。清理周期取最长窗口：短窗口先初始化后，
	// 后台可配的长窗口（模型请求限流）的计数会被提前清掉，限额被静默放宽。
	if expirationDuration > l.expirationDuration {
		l.expirationDuration = expirationDuration
		if !l.cleanupStarted {
			l.cleanupStarted = true
			go l.clearExpiredItems()
		}
	}
}

func (l *InMemoryRateLimiter) clearExpiredItems() {
	for {
		time.Sleep(l.expirationWindow())
		l.mutex.Lock()
		expiration := l.expirationDuration
		if expiration <= 0 {
			l.mutex.Unlock()
			return
		}
		now := time.Now().Unix()
		for key := range l.store {
			queue := l.store[key]
			size := len(*queue)
			if size == 0 || now-(*queue)[size-1] > int64(expiration.Seconds()) {
				delete(l.store, key)
			}
		}
		l.mutex.Unlock()
		// 预约账本同样需要独立清扫：countAt 只在同键被再次访问时顺带清理，
		// 不再被访问的过期条目会永久驻留。
		if book := l.reservationBook(); book != nil {
			book.sweep(time.Now())
		}
	}
}

func (l *InMemoryRateLimiter) expirationWindow() time.Duration {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	return l.expirationDuration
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

// AllowForRecord is the atomic form of "check now, record after the request":
// a passing check immediately takes a permit, so concurrent requests cannot all
// see the pre-request count and pass together. The caller must finish the
// permit through RecordReserved (outcome recorded) or ReleaseReserved (failed).
func (l *InMemoryRateLimiter) AllowForRecord(key string, maxRequestNum int, duration int64, now time.Time) bool {
	if maxRequestNum <= 0 {
		return true
	}
	l.mutex.Lock()
	defer l.mutex.Unlock()
	queue := l.storeQueue(key)
	// 有效计数 = 已落账 + 挂起占用。窗口外（已过期）的落账记录不计入。
	recorded := 0
	for _, at := range queue {
		if now.Unix()-at < duration {
			recorded++
		}
	}
	effective := recorded + l.reservationBook().countAt(key, now)
	if effective >= maxRequestNum {
		return false
	}
	l.reservationBook().take(key, now)
	return true
}

// RecordReserved turns a permit taken by AllowForRecord into a recorded entry
// at the request's finish time. It reports false when the permit was already
// released; the caller then takes the permit again instead of recording an
// outcome nobody reserved.
func (l *InMemoryRateLimiter) RecordReserved(key string, maxRequestNum int, duration int64, now time.Time) bool {
	if maxRequestNum <= 0 {
		return true
	}
	if !l.reservationBook().finish(key) {
		return false
	}
	maxRequestNum, duration = normalizeRateLimit(maxRequestNum, duration)
	l.mutex.Lock()
	defer l.mutex.Unlock()
	if l.store == nil {
		l.store = make(map[string]*[]int64)
	}
	nowUnix := now.Unix()
	queue, ok := l.store[key]
	if !ok {
		values := make([]int64, 0, maxRequestNum)
		l.store[key] = &values
		queue = l.store[key]
	}
	if len(*queue) >= maxRequestNum {
		*queue = (*queue)[1:]
	}
	*queue = append(*queue, nowUnix)
	_ = duration
	return true
}

// ReleaseReserved drops a permit taken by AllowForRecord without recording.
func (l *InMemoryRateLimiter) ReleaseReserved(key string) {
	l.reservationBook().finish(key)
}

func (l *InMemoryRateLimiter) storeQueue(key string) []int64 {
	if queue, ok := l.store[key]; ok && queue != nil {
		return *queue
	}
	return nil
}

func (l *InMemoryRateLimiter) reservationBook() *reservationBook {
	l.reservationsInit.Do(func() {
		if l.reservations == nil {
			l.reservations = &reservationBook{byKey: make(map[string][]time.Time)}
		}
	})
	return l.reservations
}

func (b *reservationBook) take(key string, now time.Time) {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	b.byKey[key] = append(b.byKey[key], now)
}

// countAt returns the live reservations for key, dropping expired ones.
// sweep 清掉所有键上过期/清空的预约条目：countAt 只在同键被再次访问时
// 顺带清理，不再被访问的键会永久驻留。
func (b *reservationBook) sweep(now time.Time) {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	for key := range b.byKey {
		if b.retain(key, now) == 0 {
			delete(b.byKey, key)
		}
	}
}

func (b *reservationBook) countAt(key string, now time.Time) int {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	return b.retain(key, now)
}

func (b *reservationBook) finish(key string) bool {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	times := b.byKey[key]
	if len(times) == 0 {
		return false
	}
	if len(times) == 1 {
		delete(b.byKey, key)
	} else {
		b.byKey[key] = times[1:]
	}
	return true
}

func (b *reservationBook) retain(key string, now time.Time) int {
	times := b.byKey[key]
	if len(times) == 0 {
		return 0
	}
	cutoff := now.Add(-reservationTTL)
	kept := times[:0]
	for _, t := range times {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) == 0 {
		delete(b.byKey, key)
		return 0
	}
	b.byKey[key] = kept
	return len(kept)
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

// PendingCount is a test helper: live reservations for key.
func (l *InMemoryRateLimiter) PendingCount(key string, now time.Time) int {
	return l.reservationBook().countAt(key, now)
}
