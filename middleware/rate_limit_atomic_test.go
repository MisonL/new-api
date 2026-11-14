package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"

	miniredis "github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/require"
)

func setupRateLimitRedis(t *testing.T) (*miniredis.Miniredis, *redis.Client) {
	t.Helper()
	server, err := miniredis.Run()
	require.NoError(t, err)
	// 脚本只由 EVAL / EVALSHA 执行，钩子把它也算作一次写，才能放大
	// 「判定」与「写入」之间的窗口。
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	previousRDB := common.RDB
	previousEnabled := common.RedisEnabled
	common.RDB = client
	common.RedisEnabled = true
	t.Cleanup(func() {
		common.RDB = previousRDB
		common.RedisEnabled = previousEnabled
		_ = client.Close()
		server.Close()
	})
	return server, client
}

// slowPushHook 放大「读长度」和「写入」之间的窗口，模拟真实网络下两条命令
// 之间的延迟。原子实现只有一条 EVAL，不会被这个钩子拖慢。
type slowPushHook struct{ delay time.Duration }

func (h slowPushHook) BeforeProcess(ctx context.Context, cmd redis.Cmder) (context.Context, error) {
	if isRateLimitWriteCommand(cmd.Name()) {
		time.Sleep(h.delay)
	}
	return ctx, nil
}

func (h slowPushHook) AfterProcess(ctx context.Context, cmd redis.Cmder) error { return nil }

func (h slowPushHook) BeforeProcessPipeline(ctx context.Context, cmds []redis.Cmder) (context.Context, error) {
	for _, cmd := range cmds {
		if isRateLimitWriteCommand(cmd.Name()) {
			time.Sleep(h.delay)
			break
		}
	}
	return ctx, nil
}

func (h slowPushHook) AfterProcessPipeline(ctx context.Context, cmds []redis.Cmder) error { return nil }

func isRateLimitWriteCommand(name string) bool {
	switch strings.ToLower(name) {
	case "lpush", "eval", "evalsha":
		return true
	}
	return false
}

// 限流的读取与写入必须是原子的：先读长度再写入时，并发请求会同时看到
// 未满的计数并一起放行，实际放行数超过阈值。
func TestRedisRateLimiterIsAtomicUnderConcurrency(t *testing.T) {
	_, client := setupRateLimitRedis(t)
	client.AddHook(slowPushHook{delay: 100 * time.Millisecond})
	gin.SetMode(gin.TestMode)

	const (
		maxRequests = 3
		duration    = 60
		key         = "rateLimit:atomic:test"
	)

	var allowed int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			<-start
			redisRateLimiterWithKey(c, maxRequests, duration, key)
			if recorder.Code == http.StatusOK {
				atomic.AddInt32(&allowed, 1)
			}
		}()
	}
	close(start)
	wg.Wait()

	require.Equal(t, int32(maxRequests), atomic.LoadInt32(&allowed),
		"并发请求必须严格放行 maxRequestNum 个，不能超发")
}

// 窗口内拒回后，最早一条记录滑出窗口时应当重新放行；TTL 必须覆盖整个窗口，
// 且列表长度封顶在阈值，不会无限增长。
func TestRedisRateLimiterReleasesAfterWindowAndKeepsTTL(t *testing.T) {
	server, client := setupRateLimitRedis(t)
	gin.SetMode(gin.TestMode)
	ctx := context.Background()

	const (
		maxRequests = 2
		duration    = 30
		key         = "rateLimit:window:test"
	)
	listKey := key + ":v2"

	allowed := func() bool {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		redisRateLimiterWithKey(c, maxRequests, duration, key)
		return recorder.Code == http.StatusOK
	}

	require.True(t, allowed())
	require.True(t, allowed())
	rejected := httptest.NewRecorder()
	rejectedCtx, _ := gin.CreateTestContext(rejected)
	redisRateLimiterWithKey(rejectedCtx, maxRequests, duration, key)
	require.Equal(t, http.StatusTooManyRequests, rejected.Code, "窗口内超过阈值必须拒绝")
	retryAfter := rejected.Header().Get("Retry-After")
	require.NotEmpty(t, retryAfter, "拒绝时必须给出 Retry-After")
	seconds, err := strconv.Atoi(retryAfter)
	require.NoError(t, err)
	require.GreaterOrEqual(t, seconds, 1)
	require.LessOrEqual(t, seconds, duration, "Retry-After 不得超过整个窗口")

	ttl := server.TTL(listKey)
	require.Greater(t, ttl, time.Duration(0), "限流键必须带过期时间")
	require.LessOrEqual(t, ttl, common.RateLimitKeyExpirationDuration)
	length, err := client.LLen(ctx, listKey).Result()
	require.NoError(t, err)
	require.EqualValues(t, maxRequests, length, "被拒绝的请求不得写入列表")

	// 把最旧一条记录改到窗口之外（Go 传的是本机时钟的 Unix 秒，miniredis 的
	// FastForward 不会改变它），下一次请求应当重新放行。
	require.NoError(t, client.LSet(ctx, listKey, -1, time.Now().UnixMilli()-int64(duration)*1000-1).Err())
	require.True(t, allowed(), "最旧记录滑出窗口后必须重新放行")
	length, err = client.LLen(ctx, listKey).Result()
	require.NoError(t, err)
	require.EqualValues(t, maxRequests, length, "放行后列表长度仍须封顶")
}
