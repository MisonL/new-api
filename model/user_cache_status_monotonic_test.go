package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

// GetUserCache 读到旧快照后才异步回填缓存；若回填期间管理员禁用了用户，
// 整对象回写会把 Status 改回启用，鉴权在缓存 TTL 内继续放行。Status 必须
// 与 SessionEpoch 一样由 Redis 侧做单调比较，而不是整值覆盖。
func TestUserCacheStatusNeverRevertsFromDisabled(t *testing.T) {
	setupUserCacheRedisProbe(t)

	require.NoError(t, backfillUserCacheSnapshot(User{
		Id:       301,
		Username: "mono",
		Role:     common.RoleCommonUser,
		Status:   common.UserStatusDisabled,
		Group:    "default",
	}))

	// 一个早于禁用读到的快照随后回填（读库后异步回填走 backfillUserCacheSnapshot）。
	require.NoError(t, backfillUserCacheSnapshot(User{
		Id:       301,
		Username: "mono",
		Role:     common.RoleCommonUser,
		Status:   common.UserStatusEnabled,
		Group:    "default",
	}))

	cached, err := cacheGetUserBase(301)
	require.NoError(t, err)
	require.Equal(t, common.UserStatusDisabled, cached.Status, "stale enabled snapshot must not overwrite disabled status")

	// 启用 -> 禁用 的更新必须生效。
	require.NoError(t, backfillUserCacheSnapshot(User{
		Id:       302,
		Username: "mono2",
		Role:     common.RoleCommonUser,
		Status:   common.UserStatusEnabled,
		Group:    "default",
	}))
	require.NoError(t, backfillUserCacheSnapshot(User{
		Id:       302,
		Username: "mono2",
		Role:     common.RoleCommonUser,
		Status:   common.UserStatusDisabled,
		Group:    "default",
	}))
	enabledCached, err := cacheGetUserBase(302)
	require.NoError(t, err)
	require.Equal(t, common.UserStatusDisabled, enabledCached.Status)
}

// 管理端重新启用用户必须立即可见：权威写入（updateUserCache）不能受
// 「只增不减」保护影响，否则被重新启用的账号在缓存 TTL 内仍被当作禁用。
func TestUserCacheAuthoritativeEnableTakesEffectImmediately(t *testing.T) {
	setupUserCacheRedisProbe(t)

	require.NoError(t, backfillUserCacheSnapshot(User{
		Id:       303,
		Username: "reenable",
		Role:     common.RoleCommonUser,
		Status:   common.UserStatusDisabled,
		Group:    "default",
	}))
	require.NoError(t, updateUserCache(User{
		Id:       303,
		Username: "reenable",
		Role:     common.RoleCommonUser,
		Status:   common.UserStatusEnabled,
		Group:    "default",
	}))

	cached, err := cacheGetUserBase(303)
	require.NoError(t, err)
	require.Equal(t, common.UserStatusEnabled, cached.Status)
}
