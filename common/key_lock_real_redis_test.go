package common

import (
	"context"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/require"
)

// 键锁的既有探针跑在 miniredis 上。miniredis 与真实例的差异在语义细节
// （SetNX 竞争仲裁、TTL 淘汰时机、Eval 脚本执行路径）。本文件用两个独立
// client 模拟多实例部署共享一个 Redis：跨连接互斥、租约到期放行、持有者
// 崩溃后锁自动释放，都必须在真实实例上成立，注册身份认领（oauth:identity）
// 与密码注册共用这条机制。
// 仅在 NEW_API_REDIS_TEST_ADDR 指向一次性可用实例（使用 DB 15并整库清）时运行。

func useRealRedisForTest(t *testing.T) *redis.Client {
	t.Helper()
	addr := os.Getenv("NEW_API_REDIS_TEST_ADDR")
	pass := os.Getenv("NEW_API_REDIS_TEST_PASSWORD")
	if addr == "" {
		t.Skip("NEW_API_REDIS_TEST_ADDR not set: 真实 Redis 未覆盖")
	}
	client := redis.NewClient(&redis.Options{Addr: addr, Password: pass, DB: 15})
	require.NoError(t, client.FlushDB(context.Background()).Err())

	originalEnabled, originalRDB := RedisEnabled, RDB
	RedisEnabled = true
	RDB = client
	t.Cleanup(func() {
		_ = client.FlushDB(context.Background()).Err()
		_ = client.Close()
		RedisEnabled, RDB = originalEnabled, originalRDB
	})
	return client
}

// 连接 A 持锁期间，代表另一个实例的连接 B 必须拿不到同一 key：
// 跨实例互斥是注册身份认领防双写的关键。miniredis 的 SetNX 由测试进程
// 单线程调度，不能证明真实例的原子性。
func TestWithKeyLockMutuallyExclusiveAcrossRealRedisConnections(t *testing.T) {
	client := useRealRedisForTest(t)
	// WithKeyLock 用 RDB；第二个连接单独持有对方视角的锁。
	heldBy := make(chan struct{})
	var otherAcquired atomic.Bool

	other := redis.NewClient(&redis.Options{Addr: client.Options().Addr, Password: client.Options().Password, DB: 15})
	t.Cleanup(func() { _ = other.Close() })

	errCh := make(chan error, 1)
	go func() {
		errCh <- WithKeyLock(context.Background(), "identity:lock:x", 3*time.Second, 30*time.Second, func() error {
			close(heldBy)
			time.Sleep(1500 * time.Millisecond)
			return nil
		})
	}()
	<-heldBy

	// 独立连接直接 SetNX 必须失败（锁仍在）。
	acquired, err := other.SetNX(context.Background(), keyLockRedisKey("identity:lock:x"), "intruder", 30*time.Second).Result()
	require.NoError(t, err)
	require.False(t, acquired, "真实 Redis 上第二个连接不得在持锁期间拿到同一 key")

	// 第二个 goroutine 走 WithKeyLock 必须在超时后拿到 ErrKeyLockTimeout，
	// 而不是并发进入 fn。
	start := time.Now()
	var entered int32
	err2 := WithKeyLock(context.Background(), "identity:lock:x", 400*time.Millisecond, 30*time.Second, func() error {
		atomic.AddInt32(&entered, 1)
		return nil
	})
	require.ErrorIs(t, err2, ErrKeyLockTimeout, "锁被另一实例持有时必须超时返回")
	require.Zero(t, atomic.LoadInt32(&entered), "超时路径绝不能执行 fn")
	require.GreaterOrEqual(t, time.Since(start), 400*time.Millisecond)

	require.NoError(t, <-errCh)
	otherAcquired.Store(false)

	// 锁释放后独立连接可以拿到（释放脚本只删自己的 token）。
	go func() {
		err := WithKeyLock(context.Background(), "identity:lock:x", 2*time.Second, 30*time.Second, func() error {
			otherAcquired.Store(true)
			return nil
		})
		require.NoError(t, err)
	}()
	require.Eventually(t, otherAcquired.Load, 3*time.Second, 20*time.Millisecond,
		"持锁者释放后下一位必须能进入")
}

// 持有者进程崩溃时不会执行释放脚本；锁只能靠 TTL 到期放行下一个实例。
// 直接注入一个带短 TTL 的锁键模拟崩溃现场，验证不会永久死锁。
func TestWithKeyLockCrashHolderIsReleasedByTTL(t *testing.T) {
	client := useRealRedisForTest(t)
	ctx := context.Background()
	require.NoError(t, client.Set(ctx, keyLockRedisKey("identity:lock:crash"), "dead-holder", 1*time.Second).Err())

	start := time.Now()
	var entered atomic.Bool
	err := WithKeyLock(ctx, "identity:lock:crash", 5*time.Second, 30*time.Second, func() error {
		entered.Store(true)
		return nil
	})
	require.NoError(t, err)
	require.True(t, entered.Load(), "租约到期后等待者必须拿到锁，持有者崩溃不能永久死锁")
	// 至少要等过 TTL；没有超时上限前不能提前进入。
	require.GreaterOrEqual(t, time.Since(start), 900*time.Millisecond)
}
