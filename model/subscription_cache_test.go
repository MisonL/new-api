package model

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	miniredis "github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type subscriptionCacheTestEnv struct {
	server  *miniredis.Miniredis
	queries *int64
}

func setupSubscriptionCacheTest(t *testing.T) *subscriptionCacheTestEnv {
	t.Helper()
	db := openTestDB(t, &User{}, &UserSubscription{}, &SubscriptionPlan{})

	previousDB := DB
	previousLogDB := LOG_DB
	previousUsingSQLite := common.UsingSQLite
	previousUsingMySQL := common.UsingMySQL
	previousUsingPostgreSQL := common.UsingPostgreSQL
	DB = db
	LOG_DB = db
	common.UsingSQLite = true
	common.UsingMySQL = false
	common.UsingPostgreSQL = false
	initCol()

	server, err := miniredis.Run()
	require.NoError(t, err)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	previousRDB, previousEnabled := common.RDB, common.RedisEnabled
	common.RDB, common.RedisEnabled = client, true

	// 回源 MAX 查询走 gorm 的 Row 回调（Scan），普通 First/Find 走 Query 回调；
	// 只统计 user_subscriptions 表，两者都必须计入，否则缓存失效时断言真空通过。
	var queries int64
	countSubscriptionQuery := func(tx *gorm.DB) {
		if tx.Statement != nil && strings.Contains(tx.Statement.SQL.String(), "user_subscriptions") {
			atomic.AddInt64(&queries, 1)
		}
	}
	require.NoError(t, db.Callback().Query().After("gorm:query").Register("test:sub_cache_query", countSubscriptionQuery))
	require.NoError(t, db.Callback().Row().After("gorm:row").Register("test:sub_cache_row", countSubscriptionQuery))

	t.Cleanup(func() {
		_ = client.Close()
		server.Close()
		common.RDB, common.RedisEnabled = previousRDB, previousEnabled
		DB = previousDB
		LOG_DB = previousLogDB
		common.UsingSQLite = previousUsingSQLite
		common.UsingMySQL = previousUsingMySQL
		common.UsingPostgreSQL = previousUsingPostgreSQL
		initCol()
		sqlDB, err := db.DB()
		if err == nil {
			_ = sqlDB.Close()
		}
	})
	return &subscriptionCacheTestEnv{server: server, queries: &queries}
}

func (e *subscriptionCacheTestEnv) resetQueryCount() {
	atomic.StoreInt64(e.queries, 0)
}

func (e *subscriptionCacheTestEnv) queryCount() int64 {
	return atomic.LoadInt64(e.queries)
}

func seedCacheTestUser(t *testing.T, userId int) {
	t.Helper()
	require.NoError(t, DB.Create(&User{
		Id:       userId,
		Username: fmt.Sprintf("sub-cache-user-%d", userId),
		AffCode:  fmt.Sprintf("sub-cache-aff-%d", userId),
		Email:    fmt.Sprintf("sub-cache-%d@example.com", userId),
		Group:    "default",
		Status:   common.UserStatusEnabled,
		Role:     common.RoleCommonUser,
	}).Error)
}

func seedActiveSubscription(t *testing.T, id, userId int, endTime int64) {
	t.Helper()
	require.NoError(t, DB.Create(&UserSubscription{
		Id:        id,
		UserId:    userId,
		PlanId:    1,
		Status:    "active",
		StartTime: endTime - 86400,
		EndTime:   endTime,
	}).Error)
}

func TestHasActiveUserSubscriptionCachesAcrossCalls(t *testing.T) {
	env := setupSubscriptionCacheTest(t)
	now := common.GetTimestamp()
	seedCacheTestUser(t, 9401)
	seedActiveSubscription(t, 94011, 9401, now+3600)

	has, err := HasActiveUserSubscription(9401)
	require.NoError(t, err)
	require.True(t, has)
	require.Positive(t, env.queryCount(), "首次调用必须回源")

	env.resetQueryCount()
	has, err = HasActiveUserSubscription(9401)
	require.NoError(t, err)
	require.True(t, has)
	require.Zero(t, env.queryCount(), "第二次调用必须命中缓存（Query+Row 回调合计 0 次 user_subscriptions 查询）")

	// 无订阅用户同样缓存负结果。
	seedCacheTestUser(t, 9402)
	has, err = HasActiveUserSubscription(9402)
	require.NoError(t, err)
	require.False(t, has)
	env.resetQueryCount()
	has, err = HasActiveUserSubscription(9402)
	require.NoError(t, err)
	require.False(t, has)
	require.Zero(t, env.queryCount())
}

func TestHasActiveUserSubscriptionExpiresByTimeNotInvalidation(t *testing.T) {
	env := setupSubscriptionCacheTest(t)
	now := common.GetTimestamp()
	seedCacheTestUser(t, 9403)

	// 直接放入一个已过期的 end_time：判定必须由时间比较给出 false，
	// 不依赖任何失效钩子。
	require.NoError(t, setUserSubscriptionActiveUntilCache(9403, now-1))
	env.resetQueryCount()
	has, err := HasActiveUserSubscription(9403)
	require.NoError(t, err)
	require.False(t, has)
	require.Zero(t, env.queryCount(), "缓存命中（值为过去时刻）时不得回源")
}

func TestCreateUserSubscriptionWritesThroughActiveCache(t *testing.T) {
	env := setupSubscriptionCacheTest(t)
	seedCacheTestUser(t, 9404)
	plan := &SubscriptionPlan{Id: 1, Title: "cache-plan", DurationUnit: "day", DurationValue: 1, TotalAmount: 1000, Enabled: true}
	require.NoError(t, DB.Create(plan).Error)

	// 先缓存负结果，再创建订阅：写透必须立即生效，不等 TTL。
	has, err := HasActiveUserSubscription(9404)
	require.NoError(t, err)
	require.False(t, has)

	_, err = CreateUserSubscriptionFromPlanTx(DB, 9404, plan, "test")
	require.NoError(t, err)

	env.resetQueryCount()
	has, err = HasActiveUserSubscription(9404)
	require.NoError(t, err)
	require.True(t, has, "创建写透后必须立即判定为 active")
	require.Zero(t, env.queryCount(), "写透后不得回源")
}

func TestAdminInvalidateUserSubscriptionClearsActiveCache(t *testing.T) {
	setupSubscriptionCacheTest(t)
	now := common.GetTimestamp()
	seedCacheTestUser(t, 9405)
	seedActiveSubscription(t, 94051, 9405, now+3600)

	has, err := HasActiveUserSubscription(9405)
	require.NoError(t, err)
	require.True(t, has)

	_, err = AdminInvalidateUserSubscription(94051)
	require.NoError(t, err)

	requireSubscriptionActiveCacheAbsent(t, 9405, "取消后缓存必须失效")
}

func TestAdminDeleteUserSubscriptionClearsActiveCache(t *testing.T) {
	setupSubscriptionCacheTest(t)
	now := common.GetTimestamp()
	seedCacheTestUser(t, 9406)
	seedActiveSubscription(t, 94061, 9406, now+3600)

	has, err := HasActiveUserSubscription(9406)
	require.NoError(t, err)
	require.True(t, has)

	_, err = AdminDeleteUserSubscription(94061)
	require.NoError(t, err)

	requireSubscriptionActiveCacheAbsent(t, 9406, "硬删后缓存必须失效")
}

func TestExpireDueSubscriptionsClearsActiveCache(t *testing.T) {
	env := setupSubscriptionCacheTest(t)
	now := common.GetTimestamp()
	seedCacheTestUser(t, 9407)
	seedActiveSubscription(t, 94071, 9407, now+3600)

	has, err := HasActiveUserSubscription(9407)
	require.NoError(t, err)
	require.True(t, has, "订阅到期前应判定 active")

	// 把 end_time 推到过去，模拟到期，随后由过期任务处理并失效缓存。
	require.NoError(t, DB.Model(&UserSubscription{}).Where("id = ?", 94071).
		Update("end_time", now-60).Error)
	_, err = ExpireDueSubscriptions(100)
	require.NoError(t, err)

	env.resetQueryCount()
	has, err = HasActiveUserSubscription(9407)
	require.NoError(t, err)
	require.False(t, has, "过期任务处理后必须判定无 active 订阅")
	require.Positive(t, env.queryCount(), "失效后必须回源确认")
}

func TestHasActiveUserSubscriptionFallsBackWhenRedisDisabled(t *testing.T) {
	_ = setupSubscriptionCacheTest(t)
	now := common.GetTimestamp()
	seedCacheTestUser(t, 9408)
	seedActiveSubscription(t, 94081, 9408, now+3600)

	common.RedisEnabled = false

	has, err := HasActiveUserSubscription(9408)
	require.NoError(t, err)
	require.True(t, has)
}

func TestUserSubscriptionActiveCacheFillIsMonotonic(t *testing.T) {
	setupSubscriptionCacheTest(t)
	seedCacheTestUser(t, 9409)
	now := common.GetTimestamp()

	require.NoError(t, setUserSubscriptionActiveUntilCache(9409, now+3600))
	// 模拟「读侧回源读到旧快照（0）」的迟到回填：不得把较新的值盖掉。
	require.NoError(t, setUserSubscriptionActiveUntilCache(9409, 0))

	endTime, ok, err := getUserSubscriptionActiveUntilCache(9409)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, now+3600, endTime, "回填必须单调，较旧快照不得覆盖较新值")
}

func TestHasActiveUserSubscriptionFillErrorDoesNotAffectResult(t *testing.T) {
	env := setupSubscriptionCacheTest(t)
	now := common.GetTimestamp()
	seedCacheTestUser(t, 9410)
	seedActiveSubscription(t, 94101, 9410, now+3600)

	// Redis 不可用：读失败回源、回填失败仅记日志，判定不受影响。
	env.server.Close()

	has, err := HasActiveUserSubscription(9410)
	require.NoError(t, err)
	require.True(t, has)
}

// requireSubscriptionActiveCacheAbsent 断言缓存键已被删除（失效方向）。
func requireSubscriptionActiveCacheAbsent(t *testing.T, userId int, message string) {
	t.Helper()
	_, ok, err := getUserSubscriptionActiveUntilCache(userId)
	require.NoError(t, err)
	require.False(t, ok, message)
}

// failSubscriptionCacheEvalHook 让下一条涉及 user:sub_active 键的 EVAL 在
// 客户端侧失败（服务端不执行），用于模拟写透瞬时失败而后续命令恢复。
type failSubscriptionCacheEvalHook struct {
	fired atomic.Bool
}

func (h *failSubscriptionCacheEvalHook) BeforeProcess(ctx context.Context, cmd redis.Cmder) (context.Context, error) {
	if cmd.Name() != "eval" {
		return ctx, nil
	}
	args := cmd.Args()
	for _, arg := range args {
		if value, ok := arg.(string); ok && strings.Contains(value, "user:sub_active") && h.fired.CompareAndSwap(false, true) {
			return ctx, errors.New("injected write-through failure")
		}
	}
	return ctx, nil
}

func (h *failSubscriptionCacheEvalHook) AfterProcess(ctx context.Context, cmd redis.Cmder) error {
	return nil
}

func (h *failSubscriptionCacheEvalHook) BeforeProcessPipeline(ctx context.Context, cmds []redis.Cmder) (context.Context, error) {
	return ctx, nil
}

func (h *failSubscriptionCacheEvalHook) AfterProcessPipeline(ctx context.Context, cmds []redis.Cmder) error {
	return nil
}

// 写透失败时缓存里可能残留旧的负值（无订阅用户首次计费回填的 0，带 TTL）。
// 只记日志不清理时，购买成功后 ≤TTL 内仍会被判定无订阅（stale-false），
// subscription_first 回落钱包 → 同一请求被钱包与已购订阅双重扣费。
// 回归点：创建路径写透失败后必须删掉缓存，让下一次读取回源 DB。
func TestCreateUserSubscriptionInvalidatesNegativeCacheWhenWriteThroughFails(t *testing.T) {
	env := setupSubscriptionCacheTest(t)
	seedCacheTestUser(t, 9411)
	plan := &SubscriptionPlan{Id: 2, Title: "write-through-fail-plan", DurationUnit: "day", DurationValue: 1, TotalAmount: 1000, Enabled: true}
	require.NoError(t, DB.Create(plan).Error)

	// 预置读侧回填的负缓存（0 = 无订阅）。
	require.NoError(t, setUserSubscriptionActiveUntilCache(9411, 0))
	has, err := HasActiveUserSubscription(9411)
	require.NoError(t, err)
	require.False(t, has)

	// 注入写透失败；随后的 DEL 兜底正常执行。
	hook := &failSubscriptionCacheEvalHook{}
	common.RDB.AddHook(hook)
	_, err = CreateUserSubscriptionFromPlanTx(DB, 9411, plan, "test")
	require.NoError(t, err, "缓存写透失败不得让购买失败")
	require.True(t, hook.fired.Load(), "注入的写透失败必须真实触发")

	// 负缓存必须已被删除：判定回源 DB 并立即看到新订阅。
	env.resetQueryCount()
	has, err = HasActiveUserSubscription(9411)
	require.NoError(t, err)
	require.True(t, has, "写透失败后不得沿用旧负值（stale-false ≤TTL）")
	require.Positive(t, env.queryCount(), "缓存被删除后必须回源 DB")
}
