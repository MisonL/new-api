package model

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	miniredis "github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupTokenQuotaCacheProbe(t *testing.T, tokenId int) {
	t.Helper()
	server, err := miniredis.Run()
	require.NoError(t, err)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	previousRDB, previousEnabled := common.RDB, common.RedisEnabled
	previousBatch := common.BatchUpdateEnabled
	common.RDB, common.RedisEnabled = client, true
	common.BatchUpdateEnabled = false
	t.Cleanup(func() {
		_ = client.Close()
		server.Close()
		common.RDB, common.RedisEnabled = previousRDB, previousEnabled
		common.BatchUpdateEnabled = previousBatch
	})

	require.NoError(t, DB.AutoMigrate(&Token{}))
	t.Cleanup(func() { DB.Exec("DELETE FROM tokens") })

	user := User{Id: tokenId, Username: fmt.Sprintf("token-quota-order-%d", tokenId), Password: "Password123!", AffCode: fmt.Sprintf("tqo-%d", tokenId), Quota: 0, Status: common.UserStatusEnabled}
	require.NoError(t, DB.Create(&user).Error)
	token := Token{
		Id:          tokenId,
		UserId:      tokenId,
		Key:         fmt.Sprintf("token-quota-order-key-%d", tokenId),
		Name:        fmt.Sprintf("token-quota-order-%d", tokenId),
		Status:      common.TokenStatusEnabled,
		ExpiredTime: -1,
		RemainQuota: 1000,
		Group:       "default",
	}
	require.NoError(t, DB.Create(&token).Error)
	require.NoError(t, common.RedisHSetField(fmt.Sprintf("token:%s", common.GenerateHMAC(token.Key)), constant.TokenFiledRemainQuota, "1000"))
}

func failTokenTableUpdates(t *testing.T, name string) {
	t.Helper()
	require.NoError(t, DB.Callback().Update().Before("gorm:update").Register(name, func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "tokens" {
			tx.AddError(errors.New("injected tokens update failure"))
		}
	}))
	t.Cleanup(func() { _ = DB.Callback().Update().Remove(name) })
}

func readTokenQuotaCache(t *testing.T, key string) string {
	t.Helper()
	value, err := common.RDB.HGet(context.Background(), fmt.Sprintf("token:%s", common.GenerateHMAC(key)), constant.TokenFiledRemainQuota).Result()
	require.NoError(t, err)
	return value
}

// pollTokenQuotaCache is the polling form for require.Eventually. The condition
// runs on its own goroutine, and testify can dispatch one more tick after the
// deadline expires, by which time the test's t.Cleanup has already restored
// common.RDB to the package default (nil, because TestMain runs with Redis
// disabled). So this form must neither require nor dereference common.RDB: a nil
// dereference there panics the whole test binary and turns a locatable timeout
// into a crash with no failing test named.
func pollTokenQuotaCache(key string) (string, bool) {
	if common.RDB == nil {
		return "", false
	}
	value, err := common.RDB.HGet(context.Background(), fmt.Sprintf("token:%s", common.GenerateHMAC(key)), constant.TokenFiledRemainQuota).Result()
	if err != nil {
		return "", false
	}
	return value, true
}

// IncreaseTokenQuota/DecreaseTokenQuota 与已修复的 IncreaseUserQuota/
// DecreaseUserQuota 是同构缺陷：先异步改缓存、再写数据库。写库失败时缓存
// 已动过且不回滚——增加路径多出一笔永不落库的额度，用户可据此超额消费；
// 扣减路径反向让令牌被误判额度不足。
func TestIncreaseTokenQuotaDoesNotTouchCacheWhenDBWriteFails(t *testing.T) {
	const tokenId = 9301
	setupTokenQuotaCacheProbe(t, tokenId)
	failTokenTableUpdates(t, "test:fail_token_quota_increase")

	err := IncreaseTokenQuota(tokenId, fmt.Sprintf("token-quota-order-key-%d", tokenId), 100)
	require.Error(t, err, "数据库写入失败必须向上返回")

	// 给异步缓存写入留出执行窗口：修复后它根本不该发生。
	time.Sleep(300 * time.Millisecond)
	require.Equal(t, "1000", readTokenQuotaCache(t, fmt.Sprintf("token-quota-order-key-%d", tokenId)),
		"DB 失败时令牌缓存不能先加额度，否则用户可超额消费")
}

func TestDecreaseTokenQuotaDoesNotTouchCacheWhenDBWriteFails(t *testing.T) {
	const tokenId = 9302
	setupTokenQuotaCacheProbe(t, tokenId)
	failTokenTableUpdates(t, "test:fail_token_quota_decrease")

	err := DecreaseTokenQuota(tokenId, fmt.Sprintf("token-quota-order-key-%d", tokenId), 100)
	require.Error(t, err, "数据库写入失败必须向上返回")

	time.Sleep(300 * time.Millisecond)
	require.Equal(t, "1000", readTokenQuotaCache(t, fmt.Sprintf("token-quota-order-key-%d", tokenId)),
		"DB 失败时令牌缓存不能先扣额度")
}

// DB 成功时缓存仍必须同步增量，否则缓存过期前用户看到的是旧余额。
func TestIncreaseTokenQuotaUpdatesCacheAfterDBWrite(t *testing.T) {
	const tokenId = 9303
	setupTokenQuotaCacheProbe(t, tokenId)

	require.NoError(t, IncreaseTokenQuota(tokenId, fmt.Sprintf("token-quota-order-key-%d", tokenId), 100))

	// 3 秒而不是 1 秒：`go test ./...` 并发跑满 70 个包时，缓存写入的 goroutine
	// 会被挤到 1 秒之外（实测在满载机器上出现过 "Condition never satisfied"）。
	// 这里等的是调度，不是被测逻辑变慢。
	require.Eventually(t, func() bool {
		value, ok := pollTokenQuotaCache(fmt.Sprintf("token-quota-order-key-%d", tokenId))
		return ok && value == "1100"
	}, 3*time.Second, 20*time.Millisecond, "DB 成功后缓存必须加上增量")
}
