package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

// 权威变更必须在同一事务里递增 schema_version，回填才能区分「快照早于这次
// 变更」与「快照就是这次变更」。Update 改资料（非改密）同样要走权威写入。
func TestUserUpdateBumpsSchemaVersionAndRefreshesCache(t *testing.T) {
	setupUserCacheRedisProbe(t)
	previousDB := DB
	DB = openTestDB(t, &User{})
	t.Cleanup(func() { DB = previousDB })

	user := &User{Id: 401, Username: "bump", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default"}
	require.NoError(t, DB.Create(user).Error)

	// 先回填一个旧版本快照。
	require.NoError(t, backfillUserCacheSnapshot(*user))
	stale, err := cacheGetUserBase(401)
	require.NoError(t, err)
	require.Equal(t, int64(0), stale.SchemaVersion)

	loaded := &User{Id: 401}
	require.NoError(t, DB.First(loaded, 401).Error)
	loaded.Username = "bumped"
	require.NoError(t, loaded.Update(false))

	var stored User
	require.NoError(t, DB.First(&stored, 401).Error)
	require.Equal(t, int64(1), stored.SchemaVersion, "authoritative Update must bump schema_version in the same transaction")

	cached, err := cacheGetUserBase(401)
	require.NoError(t, err)
	require.Equal(t, "bumped", cached.Username)
	require.Equal(t, common.UserStatusEnabled, cached.Status, "Status 不再随整对象回写")

	// 管理员的启用/禁用走目标写入，同样必须刷新缓存。
	require.NoError(t, UpdateUserStatus(401, common.UserStatusDisabled))
	cached, err = cacheGetUserBase(401)
	require.NoError(t, err)
	require.Equal(t, common.UserStatusDisabled, cached.Status)
	require.Equal(t, int64(2), cached.SchemaVersion)
}
