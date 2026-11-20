package model

import (
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
)

func cacheSetToken(token Token) error {
	key := common.GenerateHMAC(token.Key)
	token.Clean()
	// 计费列由结算链路用 HINCRBY 增量维护（对应数据库里的相对更新）。读库后
	// 的整对象回写若覆盖这两列，会把回源读取与写入之间已经结算的额度复活，
	// 缓存据此在 TTL 内放行超额消费。整对象写入跳过它们，缺失时用本快照建立
	// 基数；哈希残缺（增量命令在键过期后重建）时整体重建。
	skip := map[string]struct{}{
		constant.TokenFiledRemainQuota: {},
		constant.TokenFieldUsedQuota:   {},
	}
	seeds := map[string]interface{}{
		constant.TokenFiledRemainQuota: token.RemainQuota,
		constant.TokenFieldUsedQuota:   token.UsedQuota,
	}
	err := common.RedisHSetObjSkippingFieldsSeedingAbsent(
		fmt.Sprintf("token:%s", key), &token, time.Duration(common.RedisKeyCacheSeconds())*time.Second,
		skip, "Id", seeds,
	)
	if err != nil {
		return err
	}
	return nil
}

// cacheOverwriteToken 整对象覆盖写入，包含计费列。仅用于管理端显式修改
// 剩余额度后的缓存同步：此时手里就是刚提交的绝对值，其余路径（读库回填、
// 结算）必须走增量语义，不能用整值覆盖。
func cacheOverwriteToken(token Token) error {
	key := common.GenerateHMAC(token.Key)
	token.Clean()
	return common.RedisHSetObj(fmt.Sprintf("token:%s", key), &token, time.Duration(common.RedisKeyCacheSeconds())*time.Second)
}

func cacheDeleteToken(key string) error {
	key = common.GenerateHMAC(key)
	err := common.RedisDelKey(fmt.Sprintf("token:%s", key))
	if err != nil {
		return err
	}
	return nil
}

func cacheIncrTokenQuota(key string, increment int64) error {
	key = common.GenerateHMAC(key)
	err := common.RedisHIncrBy(fmt.Sprintf("token:%s", key), constant.TokenFiledRemainQuota, increment)
	if err != nil {
		return err
	}
	return nil
}

func cacheDecrTokenQuota(key string, decrement int64) error {
	return cacheIncrTokenQuota(key, -decrement)
}

func cacheSetTokenField(key string, field string, value string) error {
	key = common.GenerateHMAC(key)
	err := common.RedisHSetField(fmt.Sprintf("token:%s", key), field, value)
	if err != nil {
		return err
	}
	return nil
}

// CacheGetTokenByKey 从缓存中获取 token，如果缓存中不存在，则从数据库中获取
func cacheGetTokenByKey(key string) (*Token, error) {
	hmacKey := common.GenerateHMAC(key)
	if !common.RedisEnabled {
		return nil, fmt.Errorf("redis is not enabled")
	}
	var token Token
	err := common.RedisHGetObj(fmt.Sprintf("token:%s", hmacKey), &token)
	if err != nil {
		return nil, err
	}
	// RedisHIncrBy 在 key 过期后会重建一个只含 RemainQuota 的哈希；命中这种
	// 残缺哈希会得到 Id=0、Status=0 的 Token，ValidateUserToken 判为无效，
	// 该令牌在残缺哈希过期前（最长 60 秒）的请求全部 401。与用户缓存的完整性
	// 校验保持一致：字段不全即视为缓存缺失，由调用方回源数据库。
	if token.Id <= 0 || token.Status == 0 {
		return nil, fmt.Errorf("token cache entry is incomplete")
	}
	token.Key = key
	return &token, nil
}
