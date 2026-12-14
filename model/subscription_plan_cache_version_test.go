package model

import (
	"context"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	miniredis "github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/require"
)

// 计划缓存是 L1（进程内）+ L2（Redis）：失效只清本进程时，其它实例的 L1
// 要等各自 TTL（最长 300s）才更新，多实例下计划改价/配额周期在窗口内陈旧。
// 修复：失效 INCR 全局版本，读取按版本前缀键名，旧键在其它实例上自然 miss。
//
// 回归点：旧实现只有 DeleteMany+Purge 本进程缓存，跨实例无任何传播机制。
func TestSubscriptionPlanCacheInvalidationBumpsCrossInstanceVersion(t *testing.T) {
	db := openTestDB(t, &SubscriptionPlan{})
	previousDB := DB
	DB = db
	t.Cleanup(func() { DB = previousDB })

	client := useSubscriptionRedisForTest(t)
	plan := &SubscriptionPlan{
		Id:            91011,
		Title:         "Versioned Cache",
		PriceAmount:   1,
		Currency:      "USD",
		DurationUnit:  SubscriptionDurationMonth,
		DurationValue: 1,
		Enabled:       true,
	}
	require.NoError(t, db.Create(plan).Error)

	// 初始版本为 0：读取落在不带版本后缀的键上。
	_, err := getSubscriptionPlanByIdTx(nil, plan.Id)
	require.NoError(t, err)
	rawFullKey := getSubscriptionPlanCache().FullKey(subscriptionPlanCacheKey(plan.Id))
	require.NotEmpty(t, rawFullKey)

	InvalidateSubscriptionPlanCache(plan.Id)
	version, err := client.Get(context.Background(), subscriptionPlanCacheVersionRedisKey).Int64()
	require.NoError(t, err)
	require.EqualValues(t, 1, version, "失效必须推进跨实例版本")

	// 版本化键必须与旧键不同：其它实例持有的旧 L1 条目将不再命中。
	versionedKey := versionedSubscriptionPlanCacheKey(plan.Id)
	require.Contains(t, versionedKey, ":v1")
	versionedFullKey := getSubscriptionPlanCache().FullKey(versionedKey)
	require.NotEqual(t, rawFullKey, versionedFullKey)

	// 再次读取必须以新版本键写回 L2。
	_, err = getSubscriptionPlanByIdTx(nil, plan.Id)
	require.NoError(t, err)
	exists, err := client.Exists(context.Background(), versionedFullKey).Result()
	require.NoError(t, err)
	require.EqualValues(t, 1, exists, "新版本键必须已写入 Redis L2")

	// Redis 未启用时代际版本恒为 0（旧的纯 TTL 语义）。
	common.RedisEnabled = false
	require.Zero(t, subscriptionPlanCacheVersion())
}

// 版本号在进程内缓存 1 秒：订阅扣费的每次预扣都读版本，直查 Redis 会多一次
// 往返。窗口内重复读取不得再打 Redis；本实例的失效（bump）必须立即可见。
func TestSubscriptionPlanCacheVersionCachesLocallyForOneSecond(t *testing.T) {
	server, err := miniredis.Run()
	require.NoError(t, err)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	previousEnabled, previousRDB := common.RedisEnabled, common.RDB
	common.RedisEnabled, common.RDB = true, client
	t.Cleanup(func() {
		common.RedisEnabled, common.RDB = previousEnabled, previousRDB
		_ = client.Close()
		server.Close()
	})

	InvalidateSubscriptionPlanCache(91012) // 推进版本并写入本地缓存
	require.EqualValues(t, 1, subscriptionPlanCacheVersion())

	before := server.CommandCount()
	require.EqualValues(t, 1, subscriptionPlanCacheVersion())
	require.EqualValues(t, 1, subscriptionPlanCacheVersion())
	require.EqualValues(t, before, server.CommandCount(), "1 秒窗口内的重复读取不得再查 Redis")

	// 模拟本地缓存过期（其它实例不共享本缓存）。
	subscriptionPlanVersionCache.mu.Lock()
	subscriptionPlanVersionCache.expires = time.Time{}
	subscriptionPlanVersionCache.mu.Unlock()
	require.EqualValues(t, 1, subscriptionPlanCacheVersion())
	require.Greater(t, server.CommandCount(), before, "窗口过期后必须重新查 Redis")
}
