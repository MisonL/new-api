package model

import (
	"context"
	"fmt"
	"testing"

	"github.com/QuantumNous/new-api/common"
	miniredis "github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/require"
)

func useUserCacheRedis(t *testing.T) *miniredis.Miniredis {
	t.Helper()
	server, err := miniredis.Run()
	require.NoError(t, err)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	previousRDB, previousEnabled := common.RDB, common.RedisEnabled
	common.RDB, common.RedisEnabled = client, true
	t.Cleanup(func() {
		_ = client.Close()
		server.Close()
		common.RDB, common.RedisEnabled = previousRDB, previousEnabled
	})
	return server
}

func completeUserBase(userId int) UserBase {
	return UserBase{
		Id:           userId,
		Group:        "default",
		Email:        "cache-test@example.com",
		Quota:        123456,
		Role:         common.RoleCommonUser,
		Status:       common.UserStatusEnabled,
		Username:     fmt.Sprintf("cache-user-%d", userId),
		Setting:      "",
		SessionEpoch: 0,
	}
}

// cacheGetUserBase 命中路径必须只用一次 HGETALL 完成「完整性校验 + 字段回填」。
// 旧实现先 HGetAll 校验、再 RedisHGetObj 二次 HGETALL，每请求多一次往返。
func TestCacheGetUserBaseUsesSingleHGetAll(t *testing.T) {
	server := useUserCacheRedis(t)
	userId := 9101
	expected := completeUserBase(userId)
	require.NoError(t, common.RedisHSetObj(getUserCacheKey(userId), &expected, 0))

	before := server.CommandCount()
	got, err := cacheGetUserBase(userId)
	require.NoError(t, err)
	require.Equal(t, 1, server.CommandCount()-before, "命中路径只允许 1 条 Redis 命令（单次 HGETALL）")

	require.Equal(t, expected.Id, got.Id)
	require.Equal(t, expected.Quota, got.Quota)
	require.Equal(t, expected.Username, got.Username)
	require.Equal(t, expected.Role, got.Role)
	require.Equal(t, expected.Email, got.Email)
	require.Equal(t, expected.Group, got.Group)
}

// 完整性校验必须保留：任一关键字段缺失都按未命中处理，交给调用方回源 DB。
func TestCacheGetUserBaseRejectsIncompleteHash(t *testing.T) {
	useUserCacheRedis(t)
	userId := 9102

	cases := []struct {
		name   string
		remove string
	}{
		{"missing role", "Role"},
		{"missing quota", "Quota"},
		{"missing session epoch", "SessionEpoch"},
		{"missing status", "Status"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base := completeUserBase(userId)
			require.NoError(t, common.RedisHSetObj(getUserCacheKey(userId), &base, 0))
			require.NoError(t, common.RDB.HDel(context.Background(), getUserCacheKey(userId), tc.remove).Err())

			_, err := cacheGetUserBase(userId)
			require.Error(t, err, "残缺哈希必须按未命中处理")
		})
	}

	t.Run("empty hash", func(t *testing.T) {
		require.NoError(t, common.RDB.Del(context.Background(), getUserCacheKey(userId)).Err())
		_, err := cacheGetUserBase(userId)
		require.Error(t, err)
	})
}

// getUserQuotaCache 定向读取 Quota 字段：存在则返回，缺失/非法一律回源语义。
func TestGetUserQuotaCacheDirectedRead(t *testing.T) {
	server := useUserCacheRedis(t)
	userId := 9103

	require.NoError(t, common.RedisHSetField(getUserCacheKey(userId), "Quota", "4321"))
	before := server.CommandCount()
	quota, err := getUserQuotaCache(userId)
	require.NoError(t, err)
	require.Equal(t, 4321, quota)
	require.Equal(t, 1, server.CommandCount()-before, "定向读只允许 1 条 HGET")

	// 字段缺失：不得视为 0 放行。
	require.NoError(t, common.RedisHSetField(getUserCacheKey(userId), "Role", "1"))
	require.NoError(t, common.RDB.HDel(context.Background(), getUserCacheKey(userId), "Quota").Err())
	_, err = getUserQuotaCache(userId)
	require.Error(t, err)

	// 键整体缺失。
	require.NoError(t, common.RDB.Del(context.Background(), getUserCacheKey(userId)).Err())
	_, err = getUserQuotaCache(userId)
	require.Error(t, err)

	// 值非法。
	require.NoError(t, common.RedisHSetField(getUserCacheKey(userId), "Quota", "not-a-number"))
	_, err = getUserQuotaCache(userId)
	require.Error(t, err)
}
