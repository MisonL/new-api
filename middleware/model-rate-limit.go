package middleware

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/common/limiter"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/setting"

	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
)

const (
	ModelRequestRateLimitCountMark        = "MRRL"
	ModelRequestRateLimitSuccessCountMark = "MRRLS"
)

// redisSuccessQuotaScript 把"数窗口内条目 + 数挂起占用 + 判定 + 预占"合并为
// 一次 EVAL：分条执行时并发请求会在任何一方落账前都看到未满并一起放行。
//
//	KEYS[1] 成功记录列表（最旧在尾）
//	KEYS[2] 挂起占用哈希
//	ARGV[1] 阈值，ARGV[2] 窗口毫秒（保留参数位，判定已改为字符串比较），
//	ARGV[3] 窗口起点时间（UTC，含毫秒的定宽 RFC3339），ARGV[4] 占用事件时间，
//	ARGV[5] 占用键 TTL 秒，ARGV[6] 占用成员
//
// 返回 1 表示已预占，0 表示达到限制。
//
// 窗口判定用字典序比较而不是 os.time 解析：条目与窗口起点都由本服务以
// 同一 UTC 定宽格式写入，定宽 RFC3339（UTC）的字典序即时间序。os.time 在
// miniredis 的 Lua 沙箱里不存在（只有 clock），此前该解析分支在测试环境
// 必然报错——改成字符串比较后该分支第一次可以被 miniredis 覆盖。
// 滚动升级期间旧版本写入的本地时区条目会短暂混排：本地时间通常超前
// UTC，旧条目按「更晚」计入窗口，方向偏保守（多拒不少放），随窗口自然过期。
var redisSuccessQuotaScript = redis.NewScript(`
local key = KEYS[1]
local reserveKey = KEYS[2]
local maxCount = tonumber(ARGV[1])
local cutoff = ARGV[3]
local count = 0
local length = redis.call('LLEN', key)
if length > 0 then
  local entries = redis.call('LRANGE', key, 0, length - 1)
  for _, entry in ipairs(entries) do
    if entry > cutoff then
      count = count + 1
    end
  end
end
local pending = tonumber(redis.call('HLEN', reserveKey))
if length == 0 and pending == 0 then
  -- 空结算：与旧的 LLen 预检一致，直接放行并占位。
elseif count + pending >= maxCount then
  return 0
end
redis.call('HSET', reserveKey, ARGV[6], ARGV[4])
redis.call('EXPIRE', reserveKey, ARGV[5])
return 1
`)

// reserveSuccessPermit 为成功请求预占一个名额：窗口内落账条目与挂起占用
// 合计达到阈值即拒绝，否则写入挂起占用。挂起占用解决"预检与落账分离"的
// 并发超发，与内存版的 AllowForRecord 对应。
func reserveSuccessPermit(ctx context.Context, rdb *redis.Client, key string, reserveKey string, maxCount int, duration int64) (token string, allowed bool, err error) {
	if maxCount == 0 {
		return "", true, nil
	}
	token = newSuccessPermitToken()
	expireSeconds := duration
	if ttl := int64(common.RateLimitKeyExpirationDuration / time.Second); ttl > expireSeconds {
		expireSeconds = ttl
	}
	now := time.Now().UTC()
	cutoff := now.Add(-time.Duration(duration) * time.Second).Format(timeFormat)
	result, err := redisSuccessQuotaScript.Run(ctx, rdb, []string{key, reserveKey},
		maxCount, duration*1000, cutoff, now.UnixMilli(), expireSeconds, token).Int()
	if err != nil {
		return "", false, err
	}
	return token, result == 1, nil
}

// newSuccessPermitToken returns a unique member for the pending hash: two
// requests finishing in the same nanosecond must not overwrite each other.
func newSuccessPermitToken() string {
	return strconv.FormatInt(time.Now().UnixNano(), 10) + "-" + strconv.FormatUint(successPermitCounter.Add(1), 10)
}

var successPermitCounter atomic.Uint64

// redisSettleScript 原子地结束一个挂起占用：释放占用键，成功时同期落账。
// 分两条命令时，HDEL 与 LPUSH 之间的窗口会让其他并发请求看到"占用已减、
// 记录未加"而多放行。
//
//	KEYS[1] 成功记录列表，KEYS[2] 挂起占用哈希
//	ARGV[1] 占用成员，ARGV[2] 是否成功（"1"/"0"），ARGV[3] 记录时间，
//	ARGV[4] 列表上限，ARGV[5] 列表 TTL 秒
var redisSettleScript = redis.NewScript(`
redis.call('HDEL', KEYS[2], ARGV[1])
if ARGV[2] == '1' then
  redis.call('LPUSH', KEYS[1], ARGV[3])
  redis.call('LTRIM', KEYS[1], 0, tonumber(ARGV[4]) - 1)
  redis.call('EXPIRE', KEYS[1], ARGV[5])
end
return 1
`)

// finishSuccessPermit 结束一个挂起占用：请求失败只释放，请求成功同时落账。
func finishSuccessPermit(ctx context.Context, rdb *redis.Client, key string, reserveKey string, token string, maxCount int, succeeded bool) {
	if maxCount == 0 {
		return
	}
	ttlSeconds := int64(setting.ModelRequestRateLimitDurationMinutes * 60)
	if ttl := int64(common.RateLimitKeyExpirationDuration / time.Second); ttl > ttlSeconds {
		ttlSeconds = ttl
	}
	succeededFlag := "0"
	if succeeded {
		succeededFlag = "1"
	}
	if token == "" {
		token = "unknown"
	}
	if err := redisSettleScript.Run(ctx, rdb, []string{key, reserveKey},
		token, succeededFlag, time.Now().UTC().Format(timeFormat), maxCount, ttlSeconds).Err(); err != nil {
		fmt.Println("结算成功请求名额失败:", err.Error())
	}
}

// Redis限流处理器
func redisRateLimitHandler(subject string, duration int64, totalMaxCount, successMaxCount int) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := context.Background()
		rdb := common.RDB

		// 1. 检查成功请求数限制并预占名额。预检与落账分离时，一批并发请求会在
		// 任何一个成功请求落账前都看到未满并一起放行；预占占用让它们立刻看到
		// 彼此，与内存版 AllowForRecord 语义一致。
		successKey := fmt.Sprintf("rateLimit:%s:%s", ModelRequestRateLimitSuccessCountMark, subject)
		successReserveKey := successKey + ":pending"
		successPermitToken, allowed, err := reserveSuccessPermit(ctx, rdb, successKey, successReserveKey, successMaxCount, duration)
		if err != nil {
			fmt.Println("检查成功请求数限制失败:", err.Error())
			abortWithOpenAiMessage(c, http.StatusInternalServerError, "rate_limit_check_failed")
			return
		}
		if !allowed {
			abortWithOpenAiMessage(c, http.StatusTooManyRequests, fmt.Sprintf("您已达到请求数限制：%d分钟内最多请求%d次", setting.ModelRequestRateLimitDurationMinutes, successMaxCount))
			return
		}
		// 从这里开始持有一个挂起占用；无论中间哪个检查失败、是否进入处理，
		// 结束时都必须释放或落账，否则名额会被永久占住（直到 TTL 到期）。
		successPermitHeld := successMaxCount > 0
		successPermitSettled := false
		settle := func(succeeded bool) {
			if !successPermitHeld || successPermitSettled {
				return
			}
			successPermitSettled = true
			finishSuccessPermit(ctx, rdb, successKey, successReserveKey, successPermitToken, successMaxCount, succeeded)
		}
		defer func() { settle(false) }()

		//2.检查总请求数限制并记录总请求（当totalMaxCount为0时会自动跳过，使用令牌桶限流器
		if totalMaxCount > 0 {
			totalKey := fmt.Sprintf("rateLimit:%s", subject)
			// 初始化
			tb := limiter.New(ctx, rdb)
			allowed, err = tb.Allow(
				ctx,
				totalKey,
				limiter.WithCapacity(int64(totalMaxCount)*duration),
				limiter.WithRate(int64(totalMaxCount)),
				limiter.WithRequested(duration),
			)

			if err != nil {
				fmt.Println("检查总请求数限制失败:", err.Error())
				abortWithOpenAiMessage(c, http.StatusInternalServerError, "rate_limit_check_failed")
				return
			}

			if !allowed {
				abortWithOpenAiMessage(c, http.StatusTooManyRequests, fmt.Sprintf("您已达到总请求数限制：%d分钟内最多请求%d次，包括失败次数，请检查您的请求是否正确", setting.ModelRequestRateLimitDurationMinutes, totalMaxCount))
			}
		}

		// 5. 处理请求
		c.Next()

		// 6. 请求成功才把预占名额转为成功记录；失败只释放，不占"仅成功请求"配额。
		settle(c.Writer.Status() < 400)
	}
}

// 内存限流处理器
func memoryRateLimitHandler(subject string, duration int64, totalMaxCount, successMaxCount int) gin.HandlerFunc {
	inMemoryRateLimiter.Init(time.Duration(setting.ModelRequestRateLimitDurationMinutes) * time.Minute)

	return func(c *gin.Context) {
		totalKey := ModelRequestRateLimitCountMark + subject
		successKey := ModelRequestRateLimitSuccessCountMark + subject

		// 1. 检查总请求数限制（当totalMaxCount为0时跳过）
		if totalMaxCount > 0 && !inMemoryRateLimiter.Request(totalKey, totalMaxCount, duration) {
			c.Status(http.StatusTooManyRequests)
			c.Abort()
			return
		}

		// 2. 检查成功请求数限制并预占名额。只读预检（Allow）在"结果落账"之前
		// 看不见任何并发成功请求，一批并发会一起放行；AllowForRecord 把预检与
		// 占位合并成一次加锁。失败请求在结束时只释放占用，不计入"仅成功请求"
		// 配额，与 Redis 版语义一致。
		if !inMemoryRateLimiter.AllowForRecord(successKey, successMaxCount, duration, time.Now()) {
			c.Status(http.StatusTooManyRequests)
			c.Abort()
			return
		}
		successPermitHeld := successMaxCount > 0
		successPermitSettled := false
		defer func() {
			if successPermitHeld && !successPermitSettled {
				inMemoryRateLimiter.ReleaseReserved(successKey)
			}
		}()

		// 3. 处理请求
		c.Next()

		// 4. 请求成功才把预占名额转为成功记录；阈值为 0 时与
		// Redis 版落账语义一致，不写入无意义的遗留条目。
		if successPermitHeld {
			successPermitSettled = true
			if c.Writer.Status() < 400 {
				if !inMemoryRateLimiter.RecordReserved(successKey, successMaxCount, duration, time.Now()) {
					// 占用已被超时回收：按语义不该计入本次成功，下次请求重新预检。
					common.SysLog("model rate limit: success permit for " + successKey + " expired before the request finished; outcome not recorded")
				}
			} else {
				inMemoryRateLimiter.ReleaseReserved(successKey)
			}
		}
	}
}

// ModelRequestRateLimit 模型请求限流中间件
func ModelRequestRateLimit() func(c *gin.Context) {
	return func(c *gin.Context) {
		// 在每个请求时检查是否启用限流
		if !setting.ModelRequestRateLimitEnabled {
			c.Next()
			return
		}

		// 计算限流参数
		duration := int64(setting.ModelRequestRateLimitDurationMinutes * 60)
		totalMaxCount := setting.ModelRequestRateLimitCount
		successMaxCount := setting.ModelRequestRateLimitSuccessCount

		// 获取分组
		group := common.GetContextKeyString(c, constant.ContextKeyTokenGroup)
		if group == "" {
			group = common.GetContextKeyString(c, constant.ContextKeyUserGroup)
		}

		// 获取分组的限流配置。配置了独立限流的分组由 rateLimitSubject 单独
		// 计数，这里只覆盖阈值
		subject := rateLimitSubject(c)
		groupTotalCount, groupSuccessCount, found := setting.GetGroupRateLimit(group)
		if found {
			totalMaxCount = groupTotalCount
			successMaxCount = groupSuccessCount
		}

		// 根据存储类型选择并执行限流处理器
		if common.RedisEnabled {
			redisRateLimitHandler(subject, duration, totalMaxCount, successMaxCount)(c)
		} else {
			memoryRateLimitHandler(subject, duration, totalMaxCount, successMaxCount)(c)
		}
	}
}

// rateLimitSubject 返回限流计数 key 的主体：有独立限流配置的分组按
// "userId:group" 单独计数，避免不同分组的预算互相挤占；未配置的分组
// 共用该用户的全局计数。
func rateLimitSubject(c *gin.Context) string {
	subject := strconv.Itoa(c.GetInt("id"))
	group := common.GetContextKeyString(c, constant.ContextKeyTokenGroup)
	if group == "" {
		group = common.GetContextKeyString(c, constant.ContextKeyUserGroup)
	}
	if _, _, found := setting.GetGroupRateLimit(group); found {
		subject += ":" + group
	}
	return subject
}
