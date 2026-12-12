package model

import (
	"context"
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

func cacheDeleteToken(key string, tokenId int) error {
	if !common.RedisEnabled {
		return nil
	}
	hmacKey := common.GenerateHMAC(key)
	_, err := common.RDB.Eval(context.Background(), tokenCacheInvalidateScript,
		[]string{
			fmt.Sprintf("token:%s", hmacKey),
			tokenIdCacheGenerationKey(tokenId),
			tokenKeyCacheGenerationKey(hmacKey),
		},
		tokenCacheGenerationTTL.Milliseconds()).Int()
	return err
}

const tokenCacheGenerationTTL = 24 * time.Hour

func tokenKeyCacheGenerationKey(hmacKey string) string {
	return fmt.Sprintf("token:gen:key:%s", hmacKey)
}

func tokenIdCacheGenerationKey(tokenId int) string {
	return fmt.Sprintf("token:gen:id:%d", tokenId)
}

const tokenCacheBumpScript = `
local idGen = redis.call('INCR', KEYS[1])
local keyGen = redis.call('INCR', KEYS[2])
if tonumber(ARGV[1]) >0 then
 redis.call('PEXPIRE', KEYS[1], ARGV[1])
 redis.call('PEXPIRE', KEYS[2], ARGV[1])
end
return idGen
`

const tokenCacheInvalidateScript = `
redis.call('INCR', KEYS[2])
redis.call('INCR', KEYS[3])
if tonumber(ARGV[1]) >0 then
 redis.call('PEXPIRE', KEYS[2], ARGV[1])
 redis.call('PEXPIRE', KEYS[3], ARGV[1])
end
redis.call('DEL', KEYS[1])
return(1)
`

const tokenCacheWriteScript = `
local current = tonumber(redis.call('GET', KEYS[2]) or '0')
if current ~= tonumber(ARGV[1]) then
 return(0)
end
if redis.call('EXISTS', KEYS[1]) ==1 and redis.call('HEXISTS', KEYS[1], ARGV[2]) ==0 then
 redis.call('DEL', KEYS[1])
end
local ttl = tonumber(ARGV[3])
local fieldCount = tonumber(ARGV[4])
local i =5
local last =5 + fieldCount *2 -1
while i <= last do
 redis.call('HSET', KEYS[1], ARGV[i], ARGV[i +1])
 i = i +2
end
while i <= #ARGV do
 redis.call('HSETNX', KEYS[1], ARGV[i], ARGV[i +1])
 i = i +2
end
if ttl >0 then
 redis.call('EXPIRE', KEYS[1], ttl)
end
return(1)
`

func tokenCacheGeneration(generationKey string) int64 {
	if !common.RedisEnabled {
		return int64(0)
	}
	generation, err := common.RDB.Get(context.Background(), generationKey).Int64()
	if err != nil {
		return int64(0)
	}
	return generation
}

func tokenKeyCacheGeneration(key string) int64 {
	return tokenCacheGeneration(tokenKeyCacheGenerationKey(common.GenerateHMAC(key)))
}

func bumpTokenCacheGenerations(tokenId int, key string) (int64, error) {
	if !common.RedisEnabled {
		return int64(0), nil
	}
	hmacKey := common.GenerateHMAC(key)
	return common.RDB.Eval(context.Background(), tokenCacheBumpScript,
		[]string{tokenIdCacheGenerationKey(tokenId), tokenKeyCacheGenerationKey(hmacKey)},
		tokenCacheGenerationTTL.Milliseconds()).Int64()
}

// cacheSetTokenAtGeneration 只有在 Redis里的失效世代仍等于 expectedGeneration
// 时才写入。普通写入跳过计费列并用 HSETNX建基数；includeBilling为真时整对象
// 覆盖（管理端显式改额度）。
func cacheSetTokenAtGeneration(token Token, generationKey string, expectedGeneration int64, includeBilling bool) error {
	if !common.RedisEnabled {
		return nil
	}
	redisKey := fmt.Sprintf("token:%s", common.GenerateHMAC(token.Key))
	token.Clean()
	skip := map[string]struct{}{
		constant.TokenFiledRemainQuota: {},
		constant.TokenFieldUsedQuota:   {},
	}
	var seeds map[string]interface{}
	if includeBilling {
		skip = map[string]struct{}{}
	} else {
		seeds = map[string]interface{}{
			constant.TokenFiledRemainQuota: token.RemainQuota,
			constant.TokenFieldUsedQuota:   token.UsedQuota,
		}
	}
	fields := common.ObjectHashData(&token, skip)
	ttl := time.Duration(common.RedisKeyCacheSeconds()) * time.Second
	args := make([]interface{}, 0, 4+len(fields)*2+len(seeds)*2)
	args = append(args, expectedGeneration, "Id", int64(ttl/time.Second), len(fields))
	for field, value := range fields {
		args = append(args, field, value)
	}
	for field, value := range seeds {
		args = append(args, field, value)
	}
	_, err := common.RDB.Eval(context.Background(), tokenCacheWriteScript,
		[]string{redisKey, generationKey}, args...).Int()
	return err
}

// cacheSetTokenGuarded 用于权威写入：调用方先用 bumpTokenCacheGenerations
// 取得新世代，再用它作为栅栏。更晚的变更会再次递增世代，让这次写入失效。
func cacheSetTokenGuarded(token Token, generation int64, includeBilling bool) error {
	if token.Id <= 0 {
		return nil
	}
	return cacheSetTokenAtGeneration(token, tokenIdCacheGenerationKey(token.Id), generation, includeBilling)
}

func cacheSetTokenWithKeyGeneration(token Token, generation int64) error {
	return cacheSetTokenAtGeneration(token, tokenKeyCacheGenerationKey(common.GenerateHMAC(token.Key)), generation, false)
}

func cacheIncrTokenQuota(key string, increment int64) error {
	key = common.GenerateHMAC(key)
	// 字段缺失时跳过增量：HINCRBY 会在空哈希上写出一个只有增量、没有基数的
	// 值（与用户缓存的既有处理一致）；下一次读取回源数据库重建基数。
	_, err := common.RedisHIncrByIfPresent(fmt.Sprintf("token:%s", key), constant.TokenFiledRemainQuota, increment)
	return err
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
