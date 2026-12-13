package common

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strconv"
	"time"

	"github.com/go-redis/redis/v8"
	"gorm.io/gorm"
)

var RDB *redis.Client
var RedisEnabled = true

// ErrRedisHSetSkipped 表示整对象写入因「哈希键不存在」被原子跳过（由调用方
// 要求 requireExists 时产生）。调用方据此区分「写失败」与「有意不重建」：
// 缓存槽已被失效删除时，更新路径不能把它重建出来。
var ErrRedisHSetSkipped = errors.New("redis hash write skipped: key does not exist")

func RedisKeyCacheSeconds() int {
	return SyncFrequency
}

// InitRedisClient This function is called after init()
func InitRedisClient() (err error) {
	if os.Getenv("REDIS_CONN_STRING") == "" {
		RedisEnabled = false
		SysLog("REDIS_CONN_STRING not set, Redis is not enabled")
		return nil
	}
	if os.Getenv("SYNC_FREQUENCY") == "" {
		SysLog("SYNC_FREQUENCY not set, use default value 60")
		SyncFrequency = 60
	}
	SysLog("Redis is enabled")
	opt, err := redis.ParseURL(os.Getenv("REDIS_CONN_STRING"))
	if err != nil {
		FatalLog("failed to parse Redis connection string: " + err.Error())
	}
	opt.PoolSize = GetEnvOrDefault("REDIS_POOL_SIZE", 10)
	RDB = redis.NewClient(opt)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, err = RDB.Ping(ctx).Result()
	if err != nil {
		FatalLog("Redis ping test failed: " + err.Error())
	}
	if DebugEnabled {
		SysLog(fmt.Sprintf("Redis connected to %s", opt.Addr))
		SysLog(fmt.Sprintf("Redis database: %d", opt.DB))
	}
	return err
}

func ParseRedisOption() *redis.Options {
	opt, err := redis.ParseURL(os.Getenv("REDIS_CONN_STRING"))
	if err != nil {
		FatalLog("failed to parse Redis connection string: " + err.Error())
	}
	return opt
}

func RedisDelKey(key string) error {
	if DebugEnabled {
		SysLog(fmt.Sprintf("Redis DEL Key: key=%s", key))
	}
	ctx := context.Background()
	return RDB.Del(ctx, key).Err()
}

func RedisHSetObj(key string, obj interface{}, expiration time.Duration) error {
	return RedisHSetObjSkippingFields(key, obj, expiration, nil)
}

// RedisHSetObjSkippingFields 与 RedisHSetObj 相同，但跳过 skip 中的字段。
// 用于把“只能增量维护”的字段（例如用户额度）从整对象回写里排除，
// 避免旧快照覆盖并发 HINCRBY 的结果。
func RedisHSetObjSkippingFields(key string, obj interface{}, expiration time.Duration, skip map[string]struct{}) error {
	return redisHSetObj(key, obj, expiration, skip, false, false, false, "")
}

// RedisHSetObjUpdateOnly 与 RedisHSetObjSkippingFields 相同，但只在哈希已存在时
// 写入。用于「读库后回填」路径：哈希已被权威写入（管理员禁用/重新启用、吊销
// 会话）建立时，回填携带的是可能更早的数据库快照，不能把任何字段改回去。
func RedisHSetObjUpdateOnly(key string, obj interface{}, expiration time.Duration, skip map[string]struct{}) error {
	return redisHSetObj(key, obj, expiration, skip, true, false, false, "")
}

// RedisHSetObjSkippingFieldsSeedingAbsent 整对象写入（跳过 skip），seeds 中的
// 字段只在哈希里缺失时建立基数（HSETNX）。整段写入包含残缺哈希清理，在一个
// MULTI/EXEC 里完成，读者看不到中间态。
//
// 用于「读库后回填」同时带有增量维护字段的对象（例如令牌的剩余/已用额度由
// 结算链路用 HINCRBY 维护）：整值覆盖会把两次写入之间已经扣减的额度复活，
// 而完全跳过又会让缓存缺失该字段。缺失时用读库快照建基数即可，已存在时
// 增量值更可信。
func RedisHSetObjSkippingFieldsSeedingAbsent(key string, obj interface{}, expiration time.Duration, skip map[string]struct{}, identityField string, seeds map[string]interface{}) error {
	if DebugEnabled {
		SysLog(fmt.Sprintf("Redis HSET seeding absent: key=%s, obj=%s, expiration=%v", key, MaskSensitiveInfo(fmt.Sprintf("%+v", obj)), expiration))
	}
	ctx := context.Background()
	data := objectHashData(obj, skip)
	txn := RDB.TxPipeline()
	txn.Eval(ctx, resetIncompleteHashScriptSource, []string{key}, identityField)
	if len(data) > 0 {
		txn.HSet(ctx, key, data)
	}
	for field, value := range seeds {
		txn.HSetNX(ctx, key, field, fmt.Sprintf("%v", value))
	}
	if expiration > 0 {
		txn.Expire(ctx, key, expiration)
	}
	if _, err := txn.Exec(ctx); err != nil {
		return fmt.Errorf("failed to execute transaction: %w", err)
	}
	return nil
}

// RedisHSetObjV2 写入整对象哈希，并按调用方角色控制两个并发保护字段：
//   - writeSchemaVersion：与带有 schemaVersion 字段的权威写入同一条命令，
//     原子地把哈希的 SchemaVersion 提升到该值；
//   - requireGreaterSchemaVersion：只有哈希不存在，或哈希里的 SchemaVersion
//     严格小于写入值时，才整体写入；否则只补写缺失字段。
//   - invalidationGateKey：失效门禁键（用户缓存传世代键）。哈希不存在但
//     门禁键存在时，原子跳过写入并返回 ErrRedisHSetSkipped——失效（删除/
//     禁用）会先删哈希并写入门禁键，此时旧快照若把哈希重建出来，已删除/
//     禁用用户会在 TTL 内复活。门禁键不存在（从未失效，只是自然过期）时
//     允许重建，避免每次状态变更后更新路径都被跳过。
//
// 需要保护时，对象必须携带 int64 类型的 SchemaVersion 字段；两条命令都会把
// 它从整对象写入里排除，统一由脚本更新。
func RedisHSetObjV2(key string, obj interface{}, expiration time.Duration, skip map[string]struct{}, writeSchemaVersion bool, requireGreaterSchemaVersion bool, invalidationGateKey string) error {
	if !writeSchemaVersion && !requireGreaterSchemaVersion {
		return redisHSetObj(key, obj, expiration, skip, false, false, false, "")
	}
	return redisHSetObj(key, obj, expiration, skip, true, writeSchemaVersion, requireGreaterSchemaVersion, invalidationGateKey)
}

// objectHashData 把结构体展开成哈希字段。字段名使用 Go 字段名，与
// RedisHGetObj 的回读约定一致；skip 中的字段不写入。
// ObjectHashData 暴露 RedisHSetObj使用的字段展开逻辑，供需要在 Lua
// 脚本里做「校验后再写入」的调用方构造命令参数。写入语义仍由调用方的
// 脚本负责，这里只做序列化。
func ObjectHashData(obj interface{}, skip map[string]struct{}) map[string]interface{} {
	return objectHashData(obj, skip)
}

func objectHashData(obj interface{}, skip map[string]struct{}) map[string]interface{} {
	data := make(map[string]interface{})
	v := reflect.ValueOf(obj).Elem()
	t := v.Type()
	for i := 0; i < v.NumField(); i++ {
		field := t.Field(i)
		value := v.Field(i)
		if _, skipped := skip[field.Name]; skipped {
			continue
		}

		// Skip DeletedAt field
		if field.Type.String() == "gorm.DeletedAt" {
			continue
		}

		// 处理指针类型
		if value.Kind() == reflect.Ptr {
			if value.IsNil() {
				data[field.Name] = ""
				continue
			}
			value = value.Elem()
		}

		// 处理布尔类型
		if value.Kind() == reflect.Bool {
			data[field.Name] = strconv.FormatBool(value.Bool())
			continue
		}

		// 其他类型直接转换为字符串
		data[field.Name] = fmt.Sprintf("%v", value.Interface())
	}
	return data
}

func redisHSetObj(key string, obj interface{}, expiration time.Duration, skip map[string]struct{}, updateOnly bool, writeSchemaVersion bool, requireGreaterSchemaVersion bool, invalidationGateKey string) error {
	if DebugEnabled {
		// 缓存对象里可能有凭据（UserBase.Setting 的 webhook_secret/gotify_token
		// 等），DEBUG 日志不能原样落盘。
		SysLog(fmt.Sprintf("Redis HSET: key=%s, obj=%s, expiration=%v", key, MaskSensitiveInfo(fmt.Sprintf("%+v", obj)), expiration))
	}
	ctx := context.Background()

	data := objectHashData(obj, skip)

	v := reflect.ValueOf(obj).Elem()
	var schemaVersion int64
	if writeSchemaVersion || requireGreaterSchemaVersion {
		fv := v.FieldByName("SchemaVersion")
		if fv.Kind() != reflect.Int64 {
			return fmt.Errorf("RedisHSetObjV2 requires an int64 SchemaVersion field on %T", obj)
		}
		schemaVersion = fv.Int()
		delete(data, "SchemaVersion")
	}

	txn := RDB.TxPipeline()
	var gateCmd *redis.Cmd
	requireExists := invalidationGateKey != ""
	if requireGreaterSchemaVersion {
		gateKey := invalidationGateKey
		if gateKey == "" {
			gateKey = key // 未启用门禁时占位，脚本不会读取 KEYS[2]
		}
		args := []interface{}{"EVAL", hSetObjIfNotOlderSchemaVersionScriptSource, 2, key, gateKey, writeBoolFlag(requireExists), writeBoolFlag(writeSchemaVersion), strconv.FormatInt(schemaVersion, 10)}
		args = append(args, hSetObjArgs(data, expiration)...)
		gateCmd = txn.Do(ctx, args...)
	} else if writeSchemaVersion {
		args := []interface{}{"EVAL", hSetObjWithSchemaVersionScriptSource, 1, key, strconv.FormatInt(schemaVersion, 10)}
		args = append(args, hSetObjArgs(data, expiration)...)
		txn.Do(ctx, args...)
	} else if updateOnly {
		// 整对象 HSET 必须与「哈希键存在」判定原子完成，否则在判定之后键被
		// 删除会重建出一个只含回填值的半对象；EXPIRE 也只在键存在时才做，
		// 不能把已删除的键重新带出来。
		args := []interface{}{"EVAL", hSetObjIfExistsScriptSource, 1, key}
		args = append(args, hSetObjArgs(data, expiration)...)
		txn.Do(ctx, args...)
	} else {
		txn.HSet(ctx, key, data)

		// 只有在 expiration 大于 0 时才设置过期时间
		if expiration > 0 {
			txn.Expire(ctx, key, expiration)
		}
	}

	_, err := txn.Exec(ctx)
	if err != nil {
		return fmt.Errorf("failed to execute transaction: %w", err)
	}
	if gateCmd != nil && requireExists {
		if skipped, err := gateCmd.Int(); err == nil && skipped == 0 {
			return ErrRedisHSetSkipped
		}
	}
	return nil
}

// 权威写入：整对象 HSET，随后把 SchemaVersion 提升到写值（只升不降）。
const hSetObjWithSchemaVersionScriptSource = `
local raw = redis.call('HGET', KEYS[1], 'SchemaVersion')
local current = 0
if raw then current = tonumber(raw) end
local version = tonumber(ARGV[1])
local ttl = tonumber(ARGV[#ARGV])
for i = 2, #ARGV - 1, 2 do
  redis.call('HSET', KEYS[1], ARGV[i], ARGV[i + 1])
end
if version > current then
  redis.call('HSET', KEYS[1], 'SchemaVersion', ARGV[1])
end
if ttl > 0 then
  redis.call('EXPIRE', KEYS[1], ttl)
end
return 1
`

// 重建写入（回填、权威写入的缓存内容）：写值来自刚读到的行。
//   - 哈希里的版本号严格小于写值：整对象重建；
//   - 相等：整对象重建（回填读库与建缓存之间没有权威写入，两者版本一致；
//     权威写入在事务里提升数据库版本后读的是同一版本的行）；
//   - 写值严格更小：并发权威写入已把缓存提升到更新的版本，快照必然过期，
//     只补缺失字段（缺失时读者回源，是安全方向）。
//
// 所有路径都不回退版本号：能否重建由读库时那一行的版本决定。
const hSetObjIfNotOlderSchemaVersionScriptSource = `
local requireExists = tonumber(ARGV[1])
local writeVersion = tonumber(ARGV[2])
local version = tonumber(ARGV[3])
local ttl = tonumber(ARGV[#ARGV])
local lastFieldIndex = #ARGV - 2
if requireExists == 1 and redis.call('EXISTS', KEYS[1]) == 0 and redis.call('EXISTS', KEYS[2]) == 1 then
  return 0
end
local raw = redis.call('HGET', KEYS[1], 'SchemaVersion')
local current = 0
if raw then current = tonumber(raw) end
if version >= current then
  for i = 4, lastFieldIndex, 2 do
    redis.call('HSET', KEYS[1], ARGV[i], ARGV[i + 1])
  end
  if writeVersion == 1 and version > current then
    redis.call('HSET', KEYS[1], 'SchemaVersion', ARGV[3])
  end
else
  for i = 4, lastFieldIndex, 2 do
    if redis.call('HEXISTS', KEYS[1], ARGV[i]) == 0 then
      redis.call('HSET', KEYS[1], ARGV[i], ARGV[i + 1])
    end
  end
end
if ttl > 0 then
  redis.call('EXPIRE', KEYS[1], ttl)
end
return 1
`

func writeBoolFlag(value bool) interface{} {
	if value {
		return "1"
	}
	return "0"
}

// 回填写入：整对象 HSET 之前，若哈希存在却缺少 identityField，说明它是
// 增量命令在键过期后重建的残缺哈希（例如只含被扣减的 RemainQuota），
// 先整体删除，由本次写入重建完整对象。
const resetIncompleteHashScriptSource = `
if redis.call('EXISTS', KEYS[1]) == 1 and redis.call('HEXISTS', KEYS[1], ARGV[1]) == 0 then
  redis.call('DEL', KEYS[1])
end
return 1
`

const hSetObjIfExistsScriptSource = `
if redis.call('EXISTS', KEYS[1]) == 0 then
  return 0
end
redis.call('HSET', KEYS[1], unpack(ARGV, 1, #ARGV - 1))
if tonumber(ARGV[#ARGV]) > 0 then
  redis.call('EXPIRE', KEYS[1], ARGV[#ARGV])
end
return 1
`

func hSetObjArgs(data map[string]interface{}, expiration time.Duration) []interface{} {
	args := make([]interface{}, 0, len(data)*2+1)
	for field, value := range data {
		args = append(args, field, value)
	}
	ttlSeconds := int64(0)
	if expiration > 0 {
		ttlSeconds = int64(expiration / time.Second)
	}
	args = append(args, ttlSeconds)
	return args
}

var hSetFieldIfAbsentScript = redis.NewScript(`
if redis.call('HEXISTS', KEYS[1], ARGV[1]) == 1 then
  return 0
end
redis.call('HSET', KEYS[1], ARGV[1], ARGV[2])
if tonumber(ARGV[3]) > 0 then
  redis.call('EXPIRE', KEYS[1], ARGV[3])
end
return 1
`)

var hIncrByIfPresentScript = redis.NewScript(`
if redis.call('HEXISTS', KEYS[1], ARGV[1]) == 0 then
  return 0
end
redis.call('HINCRBY', KEYS[1], ARGV[1], ARGV[2])
return 1
`)

var hSetFieldIfGreaterScript = redis.NewScript(`
if redis.call('HEXISTS', KEYS[1], ARGV[1]) == 1 then
  local current = tonumber(redis.call('HGET', KEYS[1], ARGV[1]))
  if current ~= nil and tonumber(ARGV[2]) <= current then
    return 0
  end
end
redis.call('HSET', KEYS[1], ARGV[1], ARGV[2])
if tonumber(ARGV[3]) > 0 then
  redis.call('EXPIRE', KEYS[1], ARGV[3])
end
return 1
`)

// RedisHSetFieldIfGreater 只在字段缺失或新值严格大于旧值时写入，返回是否真的写入。
// 用于单调递增的计数/世代类字段（如用户会话世代的 SessionEpoch）：读库得到的
// 快照可能已经落后于并发发生过的递增，整值回写会把世代调低，等于让刚被吊销的
// 会话在缓存 TTL 内重新放行。用 Lua 在 Redis 侧做比较，避免读改写竞态。
func RedisHSetFieldIfGreater(key, field string, value int64, expiration time.Duration) (bool, error) {
	ttlSeconds := int64(0)
	if expiration > 0 {
		ttlSeconds = int64(expiration / time.Second)
	}
	res, err := hSetFieldIfGreaterScript.Run(context.Background(), RDB,
		[]string{key}, field, value, ttlSeconds).Int()
	if err != nil {
		return false, err
	}
	return res == 1, nil
}

// RedisHSetFieldIfAbsent 只在字段不存在时写入，返回是否真的写入。
// 用户额度这类字段由增量扣减维护：用读库得到的旧快照整值回写会覆盖
// 并发 HINCRBY 的结果，把已扣掉的额度在缓存里复活。
func RedisHSetFieldIfAbsent(key, field string, value interface{}, expiration time.Duration) (bool, error) {
	ttlSeconds := int64(0)
	if expiration > 0 {
		ttlSeconds = int64(expiration / time.Second)
	}
	res, err := hSetFieldIfAbsentScript.Run(context.Background(), RDB,
		[]string{key}, field, fmt.Sprintf("%v", value), ttlSeconds).Int()
	if err != nil {
		return false, err
	}
	return res == 1, nil
}

// RedisHIncrByIfPresent 只在字段已存在时增量更新，返回是否更新。
// HINCRBY 在空哈希上会写出一个只有增量、没有基数的值（例如 -100），
// 那与真实余额无关；宁可跳过，让下一次读取回源数据库重新建立基数。
func RedisHIncrByIfPresent(key, field string, delta int64) (bool, error) {
	res, err := hIncrByIfPresentScript.Run(context.Background(), RDB,
		[]string{key}, field, delta).Int()
	if err != nil {
		return false, err
	}
	return res == 1, nil
}

func RedisHGetObj(key string, obj interface{}) error {
	if DebugEnabled {
		SysLog(fmt.Sprintf("Redis HGETALL: key=%s", key))
	}
	ctx := context.Background()

	result, err := RDB.HGetAll(ctx, key).Result()
	if err != nil {
		return fmt.Errorf("failed to load hash from Redis: %w", err)
	}

	if len(result) == 0 {
		return fmt.Errorf("key %s not found in Redis", key)
	}

	return ApplyRedisHashToStruct(result, obj)
}

// ApplyRedisHashToStruct 把一次 HGETALL 得到的哈希字段回填到结构体。
// 字段名按 Go 字段名映射；供「校验 + 回填必须基于同一份快照」的调用方
// （如用户缓存）复用已取回的哈希，避免二次 HGETALL。
func ApplyRedisHashToStruct(result map[string]string, obj interface{}) error {
	// Handle both pointer and non-pointer values
	val := reflect.ValueOf(obj)
	if val.Kind() != reflect.Ptr {
		return fmt.Errorf("obj must be a pointer to a struct, got %T", obj)
	}

	v := val.Elem()
	if v.Kind() != reflect.Struct {
		return fmt.Errorf("obj must be a pointer to a struct, got pointer to %T", v.Interface())
	}

	t := v.Type()
	for i := 0; i < v.NumField(); i++ {
		field := t.Field(i)
		fieldName := field.Name
		if value, ok := result[fieldName]; ok {
			fieldValue := v.Field(i)

			// Handle pointer types
			if fieldValue.Kind() == reflect.Ptr {
				if value == "" {
					continue
				}
				if fieldValue.IsNil() {
					fieldValue.Set(reflect.New(fieldValue.Type().Elem()))
				}
				fieldValue = fieldValue.Elem()
			}

			// Enhanced type handling for Token struct
			switch fieldValue.Kind() {
			case reflect.String:
				fieldValue.SetString(value)
			case reflect.Int, reflect.Int64:
				intValue, err := strconv.ParseInt(value, 10, 64)
				if err != nil {
					return fmt.Errorf("failed to parse int field %s: %w", fieldName, err)
				}
				fieldValue.SetInt(intValue)
			case reflect.Bool:
				boolValue, err := strconv.ParseBool(value)
				if err != nil {
					return fmt.Errorf("failed to parse bool field %s: %w", fieldName, err)
				}
				fieldValue.SetBool(boolValue)
			case reflect.Struct:
				// Special handling for gorm.DeletedAt
				if fieldValue.Type().String() == "gorm.DeletedAt" {
					if value != "" {
						timeValue, err := time.Parse(time.RFC3339, value)
						if err != nil {
							return fmt.Errorf("failed to parse DeletedAt field %s: %w", fieldName, err)
						}
						fieldValue.Set(reflect.ValueOf(gorm.DeletedAt{Time: timeValue, Valid: true}))
					}
				}
			default:
				return fmt.Errorf("unsupported field type: %s for field %s", fieldValue.Kind(), fieldName)
			}
		}
	}

	return nil
}

func RedisHIncrBy(key, field string, delta int64) error {
	if DebugEnabled {
		SysLog(fmt.Sprintf("Redis HINCRBY: key=%s, field=%s, delta=%d", key, field, delta))
	}
	ttlCmd := RDB.TTL(context.Background(), key)
	ttl, err := ttlCmd.Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return fmt.Errorf("failed to get TTL: %w", err)
	}

	ctx := context.Background()
	if ttl > 0 {
		txn := RDB.TxPipeline()

		incrCmd := txn.HIncrBy(ctx, key, field, delta)
		if err := incrCmd.Err(); err != nil {
			return err
		}

		txn.Expire(ctx, key, ttl)

		_, err = txn.Exec(ctx)
		return err
	}

	// key 不存在（ttl == -2）或没有过期时间（-1）。此前这里直接 return nil，
	// 调用方据此认为扣减成功，实际什么都没写：缓存额度会长期高于真实值。
	// 重建这个字段，并补上默认 TTL，避免留下永不过期的 key。
	defaultTTL := time.Duration(RedisKeyCacheSeconds()) * time.Second
	if defaultTTL <= 0 {
		defaultTTL = time.Minute
	}
	txn := RDB.TxPipeline()
	txn.HIncrBy(ctx, key, field, delta)
	txn.Expire(ctx, key, defaultTTL)
	_, err = txn.Exec(ctx)
	return err
}

func RedisHSetField(key, field string, value interface{}) error {
	if DebugEnabled {
		// 字段值可能是整段用户设置（含 webhook_secret/gotify_token），先脱敏。
		SysLog(fmt.Sprintf("Redis HSET field: key=%s, field=%s, value=%s", key, field, MaskSensitiveInfo(fmt.Sprintf("%v", value))))
	}
	ttlCmd := RDB.TTL(context.Background(), key)
	ttl, err := ttlCmd.Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return fmt.Errorf("failed to get TTL: %w", err)
	}

	ctx := context.Background()
	if ttl > 0 {
		txn := RDB.TxPipeline()

		hsetCmd := txn.HSet(ctx, key, field, value)
		if err := hsetCmd.Err(); err != nil {
			return err
		}

		txn.Expire(ctx, key, ttl)

		_, err = txn.Exec(ctx)
		return err
	}

	// 与 RedisHIncrBy 同理：key 缺失时静默丢弃会让回写"成功"却没生效。
	defaultTTL := time.Duration(RedisKeyCacheSeconds()) * time.Second
	if defaultTTL <= 0 {
		defaultTTL = time.Minute
	}
	txn := RDB.TxPipeline()
	txn.HSet(ctx, key, field, value)
	txn.Expire(ctx, key, defaultTTL)
	_, err = txn.Exec(ctx)
	return err
}
