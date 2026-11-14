package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"

	miniredis "github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/require"
)

func setupUserCacheRedisProbe(t *testing.T) {
	t.Helper()
	srv, err := miniredis.Run()
	require.NoError(t, err)
	client := redis.NewClient(&redis.Options{Addr: srv.Addr()})
	previousRDB := common.RDB
	previousEnabled := common.RedisEnabled
	common.RDB = client
	common.RedisEnabled = true
	t.Cleanup(func() {
		common.RDB = previousRDB
		common.RedisEnabled = previousEnabled
		_ = client.Close()
		srv.Close()
	})
}

// updateUserCache 先整对象 HSET（跳过 Quota）再 HSETNX Quota。读者落在两条
// 命令之间会看到「字段齐全但 Quota 缺失」的哈希，反序列化后 Quota=0，与
// 真实零额度无法区分，鉴权/预扣会按 0 额度判定。该中间态必须按缓存未命中
// 处理。
func TestUserCacheRejectsHashWithoutQuota(t *testing.T) {
	setupUserCacheRedisProbe(t)

	previousDB := DB
	DB = openTestDB(t, &User{})
	t.Cleanup(func() { DB = previousDB })
	require.NoError(t, DB.Create(&User{
		Id:       77,
		Username: "partial-quota",
		Role:     common.RoleCommonUser,
		Status:   common.UserStatusEnabled,
		Group:    "default",
		Quota:    250,
	}).Error)

	// 模拟 HSET 已完成、HSETNX 尚未执行：除 Quota 外的字段都在。
	base := &UserBase{
		Id:       77,
		Username: "partial-quota",
		Role:     common.RoleCommonUser,
		Status:   common.UserStatusEnabled,
		Group:    "default",
		Quota:    1000,
	}
	require.NoError(t, common.RedisHSetObjSkippingFields(
		getUserCacheKey(77), base, 3600, map[string]struct{}{"Quota": {}, "SessionEpoch": {}},
	))
	_, err := common.RDB.HExists(common.RDB.Context(), getUserCacheKey(77), "Quota").Result()
	require.NoError(t, err)

	quota, err := GetUserQuota(77, false)
	require.NoError(t, err)
	require.Equal(t, 250, quota, "Quota 字段缺失的缓存在重建中间态，必须回源数据库而不是按 0 计")

	// 对照：字段齐全的真实缓存照常命中。
	require.NoError(t, common.RedisHSetObj(getUserCacheKey(77), &UserBase{
		Id: 77, Username: "partial-quota", Role: common.RoleCommonUser,
		Status: common.UserStatusEnabled, Group: "default", Quota: 321,
	}, 3600))
	quota, err = GetUserQuota(77, false)
	require.NoError(t, err)
	require.Equal(t, 321, quota)
}

// updateUserCache 在整对象回写之后才补写 SessionEpoch（只增不减）。读者
// 落在中间态时世代字段缺失，反序列化后是 0，而 0 恰好是「从未改过密码」
// 的会话世代：密码变更后旧 Cookie 的世代 0 会被判为未过期。缺该字段必须
// 按未命中回源数据库。
//
// 这里直接断言 cacheGetUserBase：GetUserCache 命中失败后会异步回填缓存，
// 在 -race 下测试收尾还原全局 Redis 配置会与那个协程竞争。
func TestUserCacheRejectsHashWithoutSessionEpoch(t *testing.T) {
	setupUserCacheRedisProbe(t)

	base := &UserBase{
		Id: 78, Username: "partial-epoch", Role: common.RoleCommonUser,
		Status: common.UserStatusEnabled, Group: "default", Quota: 100, SessionEpoch: 0,
	}
	require.NoError(t, common.RedisHSetObjSkippingFields(
		getUserCacheKey(78), base, 3600, map[string]struct{}{"SessionEpoch": {}},
	))
	present, err := common.RDB.HExists(common.RDB.Context(), getUserCacheKey(78), "SessionEpoch").Result()
	require.NoError(t, err)
	require.False(t, present)

	_, err = cacheGetUserBase(78)
	require.Error(t, err, "世代字段缺失时必须按未命中处理，不能按 0 放行旧会话")

	// 对照：字段齐全的缓存照常返回，世代值可读。
	require.NoError(t, common.RedisHSetObj(getUserCacheKey(78), &UserBase{
		Id: 78, Username: "partial-epoch", Role: common.RoleCommonUser,
		Status: common.UserStatusEnabled, Group: "default", Quota: 100, SessionEpoch: 3,
	}, 3600))
	cache, err := cacheGetUserBase(78)
	require.NoError(t, err)
	require.Equal(t, int64(3), cache.SessionEpoch)
}
