package model

import (
	"context"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

// GetUserCache 读到旧快照后才异步回填缓存；若回填期间管理员禁用了用户，
// 整对象回写会把 Status 改回启用，鉴权在缓存 TTL 内继续放行。只要哈希已经
// 存在，回填就不得覆盖 Status。
func TestUserCacheStatusNeverRevertsFromDisabled(t *testing.T) {
	setupUserCacheRedisProbe(t)
	setupUserCacheStatusDB(t)

	require.NoError(t, updateUserCache(User{
		Id:            301,
		Username:      "mono",
		Role:          common.RoleCommonUser,
		Status:        common.UserStatusDisabled,
		Group:         "default",
		SchemaVersion: 2,
	}))

	// 一个早于禁用读到的快照随后回填（读库后异步回填走 backfillUserCacheSnapshot）。
	require.NoError(t, backfillUserCacheSnapshot(User{
		Id:            301,
		Username:      "mono",
		Role:          common.RoleCommonUser,
		Status:        common.UserStatusEnabled,
		Group:         "default",
		SchemaVersion: 1,
	}))

	cached, err := cacheGetUserBase(301)
	require.NoError(t, err)
	require.Equal(t, common.UserStatusDisabled, cached.Status, "stale enabled snapshot must not overwrite disabled status")

	// 启用 -> 禁用 的更新必须生效。
	require.NoError(t, updateUserCache(User{
		Id:            302,
		Username:      "mono2",
		Role:          common.RoleCommonUser,
		Status:        common.UserStatusEnabled,
		Group:         "default",
		SchemaVersion: 1,
	}))
	require.NoError(t, updateUserCache(User{
		Id:            302,
		Username:      "mono2",
		Role:          common.RoleCommonUser,
		Status:        common.UserStatusDisabled,
		Group:         "default",
		SchemaVersion: 2,
	}))
	enabledCached, err := cacheGetUserBase(302)
	require.NoError(t, err)
	require.Equal(t, common.UserStatusDisabled, enabledCached.Status)
}

// 管理端重新启用用户必须立即可见：禁用状态下缓存哈希已在（鉴权先命中缓存，
// 管理端之后才改库），重新启用的权威写入必须能把 Status 改回启用。
func TestUserCacheAuthoritativeEnableTakesEffectImmediately(t *testing.T) {
	setupUserCacheRedisProbe(t)
	setupUserCacheStatusDB(t)

	// 已存在的哈希（可能由读库回填建立）里是禁用状态。
	require.NoError(t, common.RDB.HSet(context.Background(), getUserCacheKey(303), map[string]interface{}{
		"Id": 303, "Username": "reenable", "Role": common.RoleCommonUser,
		"Status": common.UserStatusDisabled, "Group": "default",
		"Quota": 0, "SessionEpoch": 0, "SchemaVersion": 1,
	}).Err())
	require.NoError(t, updateUserCache(User{
		Id:            303,
		Username:      "reenable",
		Role:          common.RoleCommonUser,
		Status:        common.UserStatusEnabled,
		Group:         "default",
		SchemaVersion: 2,
	}))

	cached, err := cacheGetUserBase(303)
	require.NoError(t, err)
	require.Equal(t, common.UserStatusEnabled, cached.Status)
}

// 回填时 Status 必须在允许原子写整对象的时机一起写入，不能留到后续独立
// 命令补写：读者（或回填自身在该步失败）会看到「哈希完整但缺 Status」，
// 反序列化成 0，而鉴权只拒绝 Status=2，被禁用用户会借此通过 Cookie 鉴权。
func TestUserCacheRejectsHashWithoutStatus(t *testing.T) {
	setupUserCacheRedisProbe(t)
	setupUserCacheStatusDB(t)

	require.NoError(t, backfillUserCacheSnapshot(User{
		Id:            304,
		Username:      "no-status",
		Role:          common.RoleCommonUser,
		Status:        common.UserStatusDisabled,
		Group:         "default",
		SchemaVersion: 1,
	}))
	require.NoError(t, common.RDB.HDel(context.Background(), getUserCacheKey(304), "Status").Err())

	_, err := cacheGetUserBase(304)
	require.Error(t, err, "hash without Status must be treated as a cache miss")
}

// 权威的重新启用必须压过更早读取的禁用快照，即使快照稍后才回填。
// 「禁用=2 更大」的单调规则在这里方向是反的。
func TestUserCacheStaleDisabledSnapshotDoesNotUndoReenable(t *testing.T) {
	setupUserCacheRedisProbe(t)
	setupUserCacheStatusDB(t)

	// 管理员重新启用：权威写入 Status=启用。
	require.NoError(t, updateUserCache(User{
		Id:            305,
		Username:      "reenabled",
		Role:          common.RoleCommonUser,
		Status:        common.UserStatusEnabled,
		Group:         "default",
		SchemaVersion: 2,
	}))
	// 一个早于启用读到的禁用快照（版本号 1）随后回填。
	require.NoError(t, backfillUserCacheSnapshot(User{
		Id:            305,
		Username:      "reenabled",
		Role:          common.RoleCommonUser,
		Status:        common.UserStatusDisabled,
		Group:         "default",
		SchemaVersion: 1,
	}))

	cached, err := cacheGetUserBase(305)
	require.NoError(t, err)
	require.Equal(t, common.UserStatusEnabled, cached.Status, "stale disabled snapshot must not undo an authoritative re-enable")
}

// 回填失败时 GetUserCache 会重新读库，以便断言随后的缓存状态；这里给一个
// 空库，让读库阶段返回 not found 而不是触发 DB=nil 的 panic。
func setupUserCacheStatusDB(t *testing.T) {
	t.Helper()
	previousDB := DB
	DB = openTestDB(t, &User{})
	t.Cleanup(func() { DB = previousDB })
}
