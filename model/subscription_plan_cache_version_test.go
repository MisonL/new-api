package model

import (
	"context"
	"testing"

	"github.com/QuantumNous/new-api/common"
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
