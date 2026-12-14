package model

import (
	"fmt"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"

	miniredis "github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/require"
)

func setupTokenCacheRedis(t *testing.T) {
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

// RedisHIncrBy 在 key 过期后会重建一个只含 RemainQuota 的哈希。令牌缓存读取
// 没有完整性校验（用户缓存有），命中这个残缺哈希时拿到 Id=0、Status=0 的
// Token，ValidateUserToken 判为无效，该令牌在残缺哈希过期前（最长 60 秒）的
// 请求全部 401。这里断言残缺哈希必须被识别为缓存缺失并回源数据库。
func TestTokenCacheRejectsPartialHash(t *testing.T) {
	setupTokenCacheRedis(t)

	key := "sk-partial-hash-probe"
	hmacKey := common.GenerateHMAC(key)
	redisKey := fmt.Sprintf("token:%s", hmacKey)

	// 模拟：完整缓存过期后，结算时 HINCRBY 重建出只含 RemainQuota 的哈希。
	require.NoError(t, common.RedisHIncrBy(redisKey, "RemainQuota", -500))

	cached, err := cacheGetTokenByKey(key)
	require.Error(t, err, "a partial hash must not be served as a valid token: %+v", cached)
	require.Nil(t, cached)
}

// 完整缓存必须照常命中，完整性校验不能把正常路径挡掉。
func TestTokenCacheStillServesCompleteHash(t *testing.T) {
	setupTokenCacheRedis(t)

	token := Token{
		Id:             42,
		UserId:         7,
		Key:            "sk-complete-hash-probe",
		Status:         common.TokenStatusEnabled,
		Name:           "probe",
		ExpiredTime:    -1,
		RemainQuota:    1000,
		UnlimitedQuota: false,
		Group:          "default",
	}
	require.NoError(t, cacheSetToken(token))

	cached, err := cacheGetTokenByKey(token.Key)
	require.NoError(t, err)
	require.NotNil(t, cached)
	require.Equal(t, token.Id, cached.Id)
	require.Equal(t, common.TokenStatusEnabled, cached.Status)
	require.Equal(t, 1000, cached.RemainQuota)
}

// 读库回填携带的是读取那一刻的余额快照，与结算链路的缓存 HINCRBY 之间
// 存在时间差：整对象回写若覆盖 RemainQuota/UsedQuota，会把已经结算的额度
// 复活，缓存在 TTL 内放行超额消费。回填必须保留缓存里的增量计费列。
func TestTokenCacheBackfillKeepsSettledQuota(t *testing.T) {
	setupTokenCacheRedis(t)

	token := Token{
		Id:          43,
		UserId:      7,
		Key:         "sk-backfill-quota-race",
		Status:      common.TokenStatusEnabled,
		Name:        "probe",
		ExpiredTime: -1,
		RemainQuota: 1000,
	}
	require.NoError(t, cacheSetToken(token))

	// 结算扣减 300：数据库相对更新，缓存 HINCRBY。
	require.NoError(t, cacheIncrTokenQuota(token.Key, -300))

	// 读库回填携带更早的快照（读取发生在扣减提交之前），随后异步写回。
	stale := token
	stale.RemainQuota = 1000
	require.NoError(t, cacheSetToken(stale))

	cached, err := cacheGetTokenByKey(token.Key)
	require.NoError(t, err)
	require.Equal(t, 700, cached.RemainQuota, "回填不得让已扣额度复活")
}

// 增量命令在键过期后重建的残缺哈希只含单个字段（如已被扣减的 RemainQuota）。
// 回填必须整体重建，不能保留残缺值；否则该令牌在残缺哈希存续期内被当成
// 余额为负而拒绝服务。
func TestTokenCacheBackfillRebuildsPartialHash(t *testing.T) {
	setupTokenCacheRedis(t)

	key := "sk-partial-rebuild-probe"
	redisKey := fmt.Sprintf("token:%s", common.GenerateHMAC(key))
	require.NoError(t, common.RedisHIncrBy(redisKey, constant.TokenFiledRemainQuota, -500))

	require.NoError(t, cacheSetToken(Token{
		Id:          44,
		UserId:      7,
		Key:         key,
		Status:      common.TokenStatusEnabled,
		Name:        "probe",
		ExpiredTime: -1,
		RemainQuota: 800,
	}))

	cached, err := cacheGetTokenByKey(key)
	require.NoError(t, err)
	require.Equal(t, 800, cached.RemainQuota, "残缺哈希必须被整体重建，陈旧扣减值不能保留")
}

// 管理端显式修改剩余额度后，缓存必须同步成刚提交的绝对值：回填的增量
// 保护不能挡住这条权威路径，否则令牌在 TTL 内按旧额度放行或误拒。
func TestTokenCacheExplicitQuotaOverwrite(t *testing.T) {
	setupTokenCacheRedis(t)

	token := Token{
		Id:          45,
		UserId:      7,
		Key:         "sk-explicit-quota-probe",
		Status:      common.TokenStatusEnabled,
		Name:        "probe",
		ExpiredTime: -1,
		RemainQuota: 1000,
	}
	require.NoError(t, cacheSetToken(token))

	token.RemainQuota = 500
	require.NoError(t, cacheOverwriteToken(token))

	cached, err := cacheGetTokenByKey(token.Key)
	require.NoError(t, err)
	require.Equal(t, 500, cached.RemainQuota, "显式额度变更必须覆盖缓存里的旧值")
}
