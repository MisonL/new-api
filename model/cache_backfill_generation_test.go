package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"

	"github.com/stretchr/testify/require"
)

// 用户缓存失效会删除哈希。若一次读库回填在删除之前读到了旧行、却在删除之后
// 才写入，旧哈希就会被整体重建，被删除/禁用的用户在 TTL内重新通过鉴权。
// 回填必须携带读库前捕获的失效世代，世代已推进就放弃写入。
func TestUserCacheBackfillAfterInvalidationDoesNotResurrect(t *testing.T) {
	setupUserCacheRedisProbe(t)

	user := User{
		Id:       4711,
		Username: "generation-user",
		Role:     common.RoleCommonUser,
		Status:   common.UserStatusEnabled,
		Group:    "default",
		Quota:    100,
	}
	staleGeneration := userCacheGeneration(user.Id)

	require.NoError(t, invalidateUserCache(user.Id))
	require.NoError(t, backfillUserCacheSnapshotAtGeneration(user, staleGeneration))
	_, err := cacheGetUserBase(user.Id)
	require.Error(t, err, "失效之前的旧回填不得重建用户缓存")

	// 失效之后重新读库的回填（捕获到新世代）必须能正常建立缓存。
	require.NoError(t, backfillUserCacheSnapshotAtGeneration(user, userCacheGeneration(user.Id)))
	cached, err := cacheGetUserBase(user.Id)
	require.NoError(t, err)
	require.Equal(t, common.UserStatusEnabled, cached.Status)
	require.Equal(t, 100, cached.Quota)
}

// 令牌删除同样会删除哈希；按 key回填的旧快照不得把已删除令牌写回缓存。
func TestTokenCacheKeyBackfillAfterDeleteDoesNotResurrect(t *testing.T) {
	setupTokenCacheRedis(t)

	token := Token{
		Id:          4712,
		UserId:      7,
		Key:         "sk-generation-delete-probe",
		Status:      common.TokenStatusEnabled,
		Name:        "generation",
		ExpiredTime: -1,
		RemainQuota: 1000,
		Group:       "default",
	}
	staleGeneration := tokenKeyCacheGeneration(token.Key)

	require.NoError(t, cacheDeleteToken(token.Key, token.Id))
	require.NoError(t, cacheSetTokenAtGeneration(
		token, tokenKeyCacheGenerationKey(common.GenerateHMAC(token.Key)), staleGeneration, false))
	_, err := cacheGetTokenByKey(token.Key)
	require.Error(t, err, "删除之前的旧回填不得重建令牌缓存")

	require.NoError(t, cacheSetTokenWithKeyGeneration(token, tokenKeyCacheGeneration(token.Key)))
	cached, err := cacheGetTokenByKey(token.Key)
	require.NoError(t, err)
	require.Equal(t, token.Id, cached.Id)
}

// GetTokenById 用按 id的世代栅栏；删除同样递增该世代。
func TestTokenCacheIdBackfillAfterDeleteDoesNotResurrect(t *testing.T) {
	setupTokenCacheRedis(t)

	token := Token{
		Id:          4713,
		UserId:      7,
		Key:         "sk-generation-id-probe",
		Status:      common.TokenStatusEnabled,
		Name:        "generation",
		ExpiredTime: -1,
		RemainQuota: 1000,
		Group:       "default",
	}
	staleGeneration := tokenCacheGeneration(tokenIdCacheGenerationKey(token.Id))

	require.NoError(t, cacheDeleteToken(token.Key, token.Id))
	require.NoError(t, cacheSetTokenAtGeneration(
		token, tokenIdCacheGenerationKey(token.Id), staleGeneration, false))
	_, err := cacheGetTokenByKey(token.Key)
	require.Error(t, err, "按 id的旧回填同样不得重建令牌缓存")
}

// 权威变更（禁用令牌）会递增世代；变更前读库的旧快照即使更晚写入，也必须
// 被拒绝，不能把禁用状态改回启用。
func TestTokenCacheStaleBackfillAfterUpdateKeepsDisabledStatus(t *testing.T) {
	setupTokenCacheRedis(t)

	token := Token{
		Id:          4714,
		UserId:      7,
		Key:         "sk-generation-update-probe",
		Status:      common.TokenStatusEnabled,
		Name:        "generation",
		ExpiredTime: -1,
		RemainQuota: 1000,
		Group:       "default",
	}
	staleGeneration := tokenKeyCacheGeneration(token.Key)

	newGeneration, err := bumpTokenCacheGenerations(token.Id, token.Key)
	require.NoError(t, err)
	disabled := token
	disabled.Status = common.TokenStatusDisabled
	require.NoError(t, cacheSetTokenGuarded(disabled, newGeneration, false))

	// 变更前读到的旧快照（enabled）在权威写入之后才回填。
	require.NoError(t, cacheSetTokenAtGeneration(
		token, tokenKeyCacheGenerationKey(common.GenerateHMAC(token.Key)), staleGeneration, false))

	cached, err := cacheGetTokenByKey(token.Key)
	require.NoError(t, err)
	require.Equal(t, common.TokenStatusDisabled, cached.Status, "旧回填不得把禁用令牌改回启用")
}
