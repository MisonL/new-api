package model

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"

	"github.com/gin-gonic/gin"

	"github.com/bytedance/gopkg/util/gopool"
)

// UserBase struct remains the same as it represents the cached data structure
type UserBase struct {
	Id       int    `json:"id"`
	Group    string `json:"group"`
	Email    string `json:"email"`
	Quota    int    `json:"quota"`
	Role     int    `json:"role"`
	Status   int    `json:"status"`
	Username string `json:"username"`
	Setting  string `json:"setting"`
	// SessionEpoch 参与会话吊销判定，必须随缓存一起回读，否则密码变更后
	// 在缓存 TTL 内仍会用旧的世代放行被吊销的会话。
	SessionEpoch int64 `json:"session_epoch"`
	// SchemaVersion 是建立/重建这份缓存时用户行的版本号，只用于 Redis 侧的
	// 过期快照判定，不参与序列化后比对。
	SchemaVersion int64 `json:"-"`
}

func (user *UserBase) WriteContext(c *gin.Context) {
	common.SetContextKey(c, constant.ContextKeyUserGroup, user.Group)
	common.SetContextKey(c, constant.ContextKeyUserQuota, user.Quota)
	common.SetContextKey(c, constant.ContextKeyUserStatus, user.Status)
	common.SetContextKey(c, constant.ContextKeyUserEmail, user.Email)
	common.SetContextKey(c, constant.ContextKeyUserName, user.Username)
	common.SetContextKey(c, constant.ContextKeyUserSetting, user.GetSetting())
}

func (user *UserBase) GetSetting() dto.UserSetting {
	setting := dto.UserSetting{}
	if user.Setting != "" {
		err := common.Unmarshal([]byte(user.Setting), &setting)
		if err != nil {
			common.SysLog("failed to unmarshal setting: " + err.Error())
		}
	}
	return setting
}

// getUserCacheKey returns the key for user cache
func getUserCacheKey(userId int) string {
	return fmt.Sprintf("user:%d", userId)
}

// userCacheGenerationTTL 只覆盖一次回填可能存活的时间。世代键过期后读回0，
// 任何捕获过更大世代的旧回填都会因不相等被拒绝，方向仍然安全。
const userCacheGenerationTTL = 24 * time.Hour

// userCacheGenerationKey 是用户缓存的失效世代键，与哈希键分开存放在同一
// Redis 实例：DEL哈希本身会连版本号一起丢掉，无法区分「缓存为空」与
// 「刚被失效」，独立世代键才能让回填写入判断自己手里的快照是否早于失效。
func userCacheGenerationKey(userId int) string {
	return fmt.Sprintf("user:gen:%d", userId)
}

// userCacheInvalidateScript 原子地递增失效世代并删除哈希。两条命令必须在
// 一起：分开执行时，旧回填可能落在 DEL之后、INCR之前并重新建立哈希。
const userCacheInvalidateScript = `
redis.call('INCR', KEYS[2])
if tonumber(ARGV[1]) >0 then
 redis.call('PEXPIRE', KEYS[2], ARGV[1])
end
redis.call('DEL', KEYS[1])
return(1)
`

// userCacheBackfillScript 在 Redis侧先校验失效世代再写入。世代不匹配说明
// 调用方读库发生在本轮失效之前，快照必然过期，直接放弃；匹配时才走与权威
// 写入相同的 SchemaVersion判定，并保留 Quota/SessionEpoch的增量语义。
const userCacheBackfillScript = `
local expected = tonumber(ARGV[1])
local currentGen = tonumber(redis.call('GET', KEYS[2]) or '0')
if currentGen ~= expected then
 return(0)
end
local writeVersion = tonumber(ARGV[2])
local version = tonumber(ARGV[3])
local ttl = tonumber(ARGV[4])
local quota = ARGV[5]
local epoch = ARGV[6]
local currentVersion = tonumber(redis.call('HGET', KEYS[1], 'SchemaVersion') or '0')
local i =7
if version >= currentVersion then
 while i <= #ARGV do
 redis.call('HSET', KEYS[1], ARGV[i], ARGV[i +1])
 i = i +2
 end
 if writeVersion ==1 and version > currentVersion then
 redis.call('HSET', KEYS[1], 'SchemaVersion', ARGV[3])
 end
else
 while i <= #ARGV do
 if redis.call('HEXISTS', KEYS[1], ARGV[i]) ==0 then
 redis.call('HSET', KEYS[1], ARGV[i], ARGV[i +1])
 end
 i = i +2
 end
end
redis.call('HSETNX', KEYS[1], 'Quota', quota)
local rawEpoch = redis.call('HGET', KEYS[1], 'SessionEpoch')
if not rawEpoch or tonumber(epoch) > tonumber(rawEpoch) then
 redis.call('HSET', KEYS[1], 'SessionEpoch', epoch)
end
if ttl >0 then
 redis.call('EXPIRE', KEYS[1], ttl)
end
return(1)
`

func userCacheGeneration(userId int) int64 {
	if !common.RedisEnabled {
		return int64(0)
	}
	generation, err := common.RDB.Get(context.Background(), userCacheGenerationKey(userId)).Int64()
	if err != nil {
		// 键不存在或 Redis读失败都按0处理：回填写入会在脚本里再次比对，
		// 真正失效过的世代不可能被一条0的快照绕过。
		return int64(0)
	}
	return generation
}

// invalidateUserCache clears user cache and advances its invalidation generation.
func invalidateUserCache(userId int) error {
	if !common.RedisEnabled {
		return nil
	}
	_, err := common.RDB.Eval(context.Background(), userCacheInvalidateScript,
		[]string{getUserCacheKey(userId), userCacheGenerationKey(userId)},
		userCacheGenerationTTL.Milliseconds()).Int()
	return err
}

// InvalidateUserCache is the exported version of invalidateUserCache.
// 供 controller 等上层包在用户状态变更（如禁用、删除、角色变更）后主动清理缓存。
func InvalidateUserCache(userId int) error {
	return invalidateUserCache(userId)
}

// 用户缓存哈希的写入规则。
//
// 读者一旦看到「哈希存在但关键字段缺失」就回源数据库，所以缺失任何字段都是
// 安全方向；危险的是把字段写成过期的值。按字段区分：
//   - Quota 由 HINCRBY 增量维护，只能 HSETNX 建基数，整值覆盖会让已扣额度复活；
//   - SessionEpoch 只在改密时递增，用 Lua 只增不减比较，防止旧快照把世代调低；
//   - 其余字段（含 Status）随整对象写入，但仅当调用方读库时那一行的
//     SchemaVersion 不比缓存里的旧：权威变更在同一事务里递增数据库版本号，
//     缓存里的版本更新就说明手上这份快照已经过期，只能补写缺失字段。
//     这样既不会让旧快照把「禁用」写回「启用」，也不会让旧快照挡住「重新启用」，
//     因为两个方向都靠版本号判定，而不是靠 Status 数值大小。
//
// 数据库版本号与缓存内容必须按顺序推进：先（事务内）提升数据库版本，再读整行
// 写缓存；缓存写入本身不回退缓存里的版本号。
func updateUserCache(user User) error {
	return writeUserCacheSnapshot(user)
}

// backfillUserCacheSnapshot 用于「读库后异步回填」路径。与权威写入共用同一套
// 版本判定：回填期间发生过权威写入时，缓存版本更新，快照只补缺失字段。
func backfillUserCacheSnapshot(user User) error {
	return backfillUserCacheSnapshotAtGeneration(user, userCacheGeneration(user.Id))
}

// backfillUserCacheSnapshotAtGeneration 只有在缓存失效世代仍等于 generation
// 时才写入。generation必须在读数据库之前捕获：若读库之后、写入之前发生了
// InvalidateUserCache，旧快照不允许把已删除/禁用用户重新写回缓存。
func backfillUserCacheSnapshotAtGeneration(user User, generation int64) error {
	if !common.RedisEnabled {
		return nil
	}
	ttl := time.Duration(common.RedisKeyCacheSeconds()) * time.Second
	base := user.ToBaseUser()
	skip := map[string]struct{}{"Quota": {}, "SessionEpoch": {}, "SchemaVersion": {}}
	fields := common.ObjectHashData(base, skip)
	args := make([]interface{}, 0, 6+len(fields)*2)
	args = append(args, generation, "1", base.SchemaVersion, int64(ttl/time.Second), base.Quota, base.SessionEpoch)
	for field, value := range fields {
		args = append(args, field, value)
	}
	_, err := common.RDB.Eval(context.Background(), userCacheBackfillScript,
		[]string{getUserCacheKey(user.Id), userCacheGenerationKey(user.Id)}, args...).Int()
	return err
}

func writeUserCacheSnapshot(user User) error {
	if !common.RedisEnabled {
		return nil
	}
	ttl := time.Duration(common.RedisKeyCacheSeconds()) * time.Second
	base := user.ToBaseUser()
	// Quota 与 SessionEpoch 由下面的增量写入负责，整对象写入必须跳过它们：
	// 否则旧快照会直接覆盖这两列，Lua 比较根本轮不到。
	skip := map[string]struct{}{"Quota": {}, "SessionEpoch": {}}
	if err := common.RedisHSetObjV2(getUserCacheKey(user.Id), base, ttl, skip, true, true, userCacheGenerationKey(user.Id)); err != nil {
		if errors.Is(err, common.ErrRedisHSetSkipped) {
			// 哈希不存在 = 缓存槽已被失效删除或过期。更新路径不得重建它：
			// 失效方先删哈希再推进世代，若这里把手上这份可能过期的快照写
			// 回去，已删除/禁用用户会在 TTL 内复活。跳过之后读者回源数据
			// 库，由带世代校验的回填路径重建。Quota 的增量写入同样跳过，
			// 避免留下只含 Quota 的残缺哈希。
			return nil
		}
		return err
	}
	return writeUserCacheVolatileFields(user, ttl)
}

// writeUserCacheVolatileFields 写入并发敏感的字段：调用方必须保证不晚于对应的
// 状态变更读取数据库；字段缺失时的行为由 Lua 脚本决定（Quota 只建基数、
// SessionEpoch 只增不减）。
func writeUserCacheVolatileFields(user User, ttl time.Duration) error {
	base := user.ToBaseUser()
	if _, err := common.RedisHSetFieldIfAbsent(getUserCacheKey(user.Id), "Quota", base.Quota, ttl); err != nil {
		return err
	}
	if _, err := common.RedisHSetFieldIfGreater(getUserCacheKey(user.Id), "SessionEpoch", base.SessionEpoch, ttl); err != nil {
		return err
	}
	return nil
}

// GetUserCache gets complete user cache from hash
func GetUserCache(userId int) (userCache *UserBase, err error) {
	var user *User
	var fromDB bool
	var generation int64
	defer func() {
		// Update Redis cache asynchronously on successful DB read
		if shouldUpdateRedis(fromDB, err) && user != nil {
			gopool.Go(func() {
				if err := backfillUserCacheSnapshotAtGeneration(*user, generation); err != nil {
					common.SysLog("failed to update user status cache: " + err.Error())
				}
			})
		}
	}()

	// Try getting from Redis first
	userCache, err = cacheGetUserBase(userId)
	if err == nil {
		return userCache, nil
	}

	// If Redis fails, get from DB
	fromDB = true
	// 世代必须在读库之前捕获：读库之后若发生失效，旧快照不得再写回。
	generation = userCacheGeneration(userId)
	user, err = GetUserById(userId, false)
	if err != nil {
		return nil, err // Return nil and error if DB lookup fails
	}

	// Create cache object from user data
	userCache = &UserBase{
		Id:           user.Id,
		Group:        user.Group,
		Quota:        user.Quota,
		Role:         user.Role,
		Status:       user.Status,
		Username:     user.Username,
		Setting:      user.Setting,
		Email:        user.Email,
		SessionEpoch: user.SessionEpoch,
	}

	return userCache, nil
}

func cacheGetUserBase(userId int) (*UserBase, error) {
	if !common.RedisEnabled {
		return nil, fmt.Errorf("redis is not enabled")
	}
	cacheFields, err := common.RDB.HGetAll(context.Background(), getUserCacheKey(userId)).Result()
	if err != nil {
		return nil, err
	}
	if len(cacheFields) == 0 {
		return nil, fmt.Errorf("user cache is empty")
	}
	if _, ok := cacheFields["Role"]; !ok {
		return nil, fmt.Errorf("user cache is missing role")
	}
	// updateUserCache 先整对象 HSET（跳过 Quota/SessionEpoch）再 HSETNX Quota，
	// 读者落在两条命令之间时会看到「字段齐了但 Quota 缺失」。Quota 字段是零值
	// 反序列化出来的，与「真实额度就是 0」无法区分；若不拦这一态，鉴权与预扣
	// 会按 0 额度判定。这里按未命中处理，让读路径回源数据库拿真实值。
	if _, ok := cacheFields["Quota"]; !ok {
		return nil, fmt.Errorf("user cache is missing quota")
	}
	// SessionEpoch 由 HSET-if-greater 在整对象回写之后补写，同样存在
	// 「字段齐了但世代缺失」的中间态。缺失时反序列化得到 0，而 0 恰好是
	// 「从未改过密码」的会话世代：密码变更后旧 Cookie（世代 0）会被判为
	// 未过期而放行。这里按未命中处理，回源数据库拿真实世代。
	if _, ok := cacheFields["SessionEpoch"]; !ok {
		return nil, fmt.Errorf("user cache is missing session epoch")
	}
	// Status 缺失时反序列化成 0，而鉴权只拒绝 Status=2：被禁用用户的旧 Cookie
	// 会借此通过鉴权。与 Quota 一样把缺字段当作未命中。
	if _, ok := cacheFields["Status"]; !ok {
		return nil, fmt.Errorf("user cache is missing status")
	}
	var userCache UserBase
	// 复用上面同一次 HGETALL 的结果回填：完整性校验与字段回填必须基于同一份
	// 快照，二次 HGETALL 既多一次往返，也可能读到两次之间被改写的状态。
	err = common.ApplyRedisHashToStruct(cacheFields, &userCache)
	if err != nil {
		return nil, err
	}
	if userCache.Id <= 0 || userCache.Username == "" || !common.IsValidateRole(userCache.Role) {
		return nil, fmt.Errorf("user cache is incomplete")
	}
	return &userCache, nil
}

// Add atomic quota operations using hash fields.
//
// 字段缺失时跳过而不是 HINCRBY：空哈希上的 HINCRBY 会创建只有增量的值
// （例如 -100），与真实余额无关。跳过之后下一次 GetUserQuota 回源数据库，
// 由 updateUserQuotaCache 用 HSETNX 建立正确基数。
func cacheIncrUserQuota(userId int, delta int64) error {
	if !common.RedisEnabled {
		return nil
	}
	_, err := common.RedisHIncrByIfPresent(getUserCacheKey(userId), "Quota", delta)
	return err
}

func cacheDecrUserQuota(userId int, delta int64) error {
	return cacheIncrUserQuota(userId, -delta)
}

// Helper functions to get individual fields if needed
func getUserGroupCache(userId int) (string, error) {
	cache, err := GetUserCache(userId)
	if err != nil {
		return "", err
	}
	return cache.Group, nil
}

func getUserQuotaCache(userId int) (int, error) {
	if !common.RedisEnabled {
		return 0, fmt.Errorf("redis is not enabled")
	}
	// 定向读取单字段，不整对象回填。不变量：字段或键缺失（redis.Nil）与值
	// 解析失败一律返回错误，由 GetUserQuota 回源数据库——禁止把缺失当 0 放行。
	// 已知窗口（有界，≤ TTL）：读库回填曾用无世代校验的 HSETNX，若在失效
	// （充值 DEL）之后迟到执行，会重建只含 Quota 的陈旧哈希并按本函数被
	// 采信，直到 TTL 到期或下一次失效。现在回填走带世代校验的
	// updateUserQuotaCacheAtGeneration：迟到快照会被拒绝，窗口只剩「Redis
	// 读世代失败按 0 处理」与「回填本身失败」两种降级，前者由「真正失效过
	// 的世代必然>0」兜住。
	value, err := common.RDB.HGet(context.Background(), getUserCacheKey(userId), "Quota").Result()
	if err != nil {
		return 0, err
	}
	quota, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("user cache quota is invalid: %w", err)
	}
	return quota, nil
}

func getUserStatusCache(userId int) (int, error) {
	cache, err := GetUserCache(userId)
	if err != nil {
		return 0, err
	}
	return cache.Status, nil
}

func getUserNameCache(userId int) (string, error) {
	cache, err := GetUserCache(userId)
	if err != nil {
		return "", err
	}
	return cache.Username, nil
}

func getUserSettingCache(userId int) (dto.UserSetting, error) {
	cache, err := GetUserCache(userId)
	if err != nil {
		return dto.UserSetting{}, err
	}
	return cache.GetSetting(), nil
}

// New functions for individual field updates
func updateUserStatusCache(userId int, status bool) error {
	if !common.RedisEnabled {
		return nil
	}
	statusInt := common.UserStatusEnabled
	if !status {
		statusInt = common.UserStatusDisabled
	}
	return common.RedisHSetField(getUserCacheKey(userId), "Status", fmt.Sprintf("%d", statusInt))
}

// userQuotaCacheFillScript 在 Redis 侧先校验失效世代再建立 Quota 基数：
// 世代不匹配说明读库与写入之间发生过失效（充值/兑换 DEL 整条哈希），
// 旧快照不允许把陈旧额度重建回缓存；字段已存在时保持 HSETNX 语义，不覆盖
// 并发 HINCRBY 调整过的值。
const userQuotaCacheFillScript = `
local expected = tonumber(ARGV[1])
local currentGen = tonumber(redis.call('GET', KEYS[2]) or '0')
if currentGen ~= expected then
 return(0)
end
if redis.call('HEXISTS', KEYS[1], 'Quota') == 1 then
 return(0)
end
redis.call('HSET', KEYS[1], 'Quota', ARGV[2])
if tonumber(ARGV[3]) > 0 then
 redis.call('EXPIRE', KEYS[1], ARGV[3])
end
return(1)
`

// updateUserQuotaCacheAtGeneration 用读库快照建立额度基数，但只在世代未变
// 且字段缺失时写：世代由调用方在读库之前捕获（见 GetUserQuota），迟到快照
// 在失效之后到达会被脚本拒绝，不会重建陈旧基数。
func updateUserQuotaCacheAtGeneration(userId int, quota int, generation int64) error {
	if !common.RedisEnabled {
		return nil
	}
	ttl := time.Duration(common.RedisKeyCacheSeconds()) * time.Second
	_, err := common.RDB.Eval(context.Background(), userQuotaCacheFillScript,
		[]string{getUserCacheKey(userId), userCacheGenerationKey(userId)},
		generation, strconv.Itoa(quota), int64(ttl/time.Second)).Int()
	return err
}

func updateUserGroupCache(userId int, group string) error {
	if !common.RedisEnabled {
		return nil
	}
	return common.RedisHSetField(getUserCacheKey(userId), "Group", group)
}

func UpdateUserGroupCache(userId int, group string) error {
	return updateUserGroupCache(userId, group)
}

func updateUserNameCache(userId int, username string) error {
	if !common.RedisEnabled {
		return nil
	}
	return common.RedisHSetField(getUserCacheKey(userId), "Username", username)
}

func updateUserSettingCache(userId int, setting string) error {
	if !common.RedisEnabled {
		return nil
	}
	return common.RedisHSetField(getUserCacheKey(userId), "Setting", setting)
}

// GetUserLanguage returns the user's language preference from cache
// Uses the existing GetUserCache mechanism for efficiency
func GetUserLanguage(userId int) string {
	userCache, err := GetUserCache(userId)
	if err != nil {
		return ""
	}
	return userCache.GetSetting().Language
}

// InvalidateUserQuotaAfterRecharge 在充值/兑换直接写库后清掉用户缓存。
//
// 这些路径在事务里执行 `quota + ?`，不经过 IncreaseUserQuota 的缓存增量，
// 缓存里最长 60 秒（SyncFrequency）仍是充值前的值：用户付款成功后立刻发请求
// 会被 PreConsumeQuota 判为"额度不足"。这里在事务提交后失效整条哈希，
// 下一次读取回源到已提交的新值。
func InvalidateUserQuotaAfterRecharge(userId int) {
	if userId <= 0 {
		return
	}
	if err := InvalidateUserCache(userId); err != nil {
		common.SysLog("failed to invalidate user cache after recharge: " + err.Error())
	}
}
