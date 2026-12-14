package limiter

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func useLimiterMiniRedis(t *testing.T) (*miniredis.Miniredis, *redis.Client) {
	t.Helper()

	previousInstance := instance

	redisServer := miniredis.RunT(t)
	redisClient := redis.NewClient(&redis.Options{Addr: redisServer.Addr()})
	require.NoError(t, redisClient.Ping(context.Background()).Err())

	instance = nil
	once = sync.Once{}

	t.Cleanup(func() {
		_ = redisClient.Close()
		instance = previousInstance
		once = sync.Once{}
		if previousInstance != nil {
			once.Do(func() {})
		}
	})

	return redisServer, redisClient
}

// Redis 重启、主从切换或 SCRIPT FLUSH 之后，进程内缓存的脚本 SHA 失效；
// 若只 EVALSHA，此后所有模型限流请求都会以 rate_limit_check_failed 失败，
// 直到进程重启。修复要求 EVALSHA 收到 NOSCRIPT 时回退到 EVAL。
func TestAllowFallsBackToEvalAfterScriptFlush(t *testing.T) {
	ctx := context.Background()
	_, redisClient := useLimiterMiniRedis(t)

	redisLimiter := New(ctx, redisClient)

	allowed, err := redisLimiter.Allow(
		ctx,
		"rateLimit:test-before-flush",
		WithCapacity(60),
		WithRate(60),
		WithRequested(60),
	)
	require.NoError(t, err)
	assert.True(t, allowed)

	exists, err := redisClient.ScriptExists(ctx, redisLimiter.limitScriptSHA).Result()
	require.NoError(t, err)
	require.Len(t, exists, 1)
	assert.True(t, exists[0])

	require.NoError(t, redisClient.ScriptFlush(ctx).Err())

	exists, err = redisClient.ScriptExists(ctx, redisLimiter.limitScriptSHA).Result()
	require.NoError(t, err)
	require.Len(t, exists, 1)
	assert.False(t, exists[0])

	allowed, err = redisLimiter.Allow(
		ctx,
		"rateLimit:test-after-flush",
		WithCapacity(60),
		WithRate(60),
		WithRequested(60),
	)
	require.NoError(t, err)
	assert.True(t, allowed)

	exists, err = redisClient.ScriptExists(ctx, redisLimiter.limitScriptSHA).Result()
	require.NoError(t, err)
	require.Len(t, exists, 1)
	assert.True(t, exists[0])
}

// 令牌桶的 key 只由用户与分组组成，按用户增长；没有 TTL 时每个用户都会在
// Redis 里留下一个永久的 hash，内存随注册用户数线性增长。
func TestAllowSetsBucketExpiry(t *testing.T) {
	ctx := context.Background()
	redisServer, redisClient := useLimiterMiniRedis(t)

	redisLimiter := New(ctx, redisClient)
	allowed, err := redisLimiter.Allow(ctx, "rateLimit:ttl-probe", WithCapacity(10), WithRate(1), WithRequested(1))
	require.NoError(t, err)
	require.True(t, allowed)

	ttl := redisServer.TTL("rateLimit:ttl-probe")
	require.Greater(t, ttl, time.Duration(0), "token bucket keys must expire")
	// 填满一个空桶需要 capacity/rate 秒；TTL 必须覆盖这段时间。
	require.GreaterOrEqual(t, ttl, 10*time.Second)
}
