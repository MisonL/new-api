package model

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	miniredis "github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// IncreaseUserQuota / DecreaseUserQuota 此前先异步改缓存、再写数据库。数据库
// 相对更新失败时缓存已经动过且不会回滚：增加路径会在缓存里多出一笔永不落库
// 的额度，用户据此继续消费，DB 余额被扣成负数；扣减路径则反向误判额度不足。
// DecreaseUserQuotaGuarded 已经是「DB 成功后再动缓存」，这两个函数没跟上。
func TestIncreaseUserQuotaDoesNotTouchCacheWhenDBWriteFails(t *testing.T) {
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
	require.NoError(t, DB.AutoMigrate(&User{}))
	t.Cleanup(func() { DB.Exec("DELETE FROM users") })

	user := User{Id: 9101, Username: "quota-order-user", Password: "Password123!", AffCode: "qou-aff", Quota: 1000, Status: common.UserStatusEnabled}
	require.NoError(t, DB.Create(&user).Error)
	require.NoError(t, common.RedisHSetField("user:9101", "Quota", "1000"))

	callbackName := "test:fail_user_quota_update"
	require.NoError(t, DB.Callback().Update().Before("gorm:update").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "users" {
			tx.AddError(errors.New("injected users update failure"))
		}
	}))
	t.Cleanup(func() { _ = DB.Callback().Update().Remove(callbackName) })

	err = IncreaseUserQuota(9101, 100, true)
	require.Error(t, err, "数据库写入失败必须向上返回")

	// 给异步缓存写入留出执行窗口：修复后它根本不该发生。
	time.Sleep(300 * time.Millisecond)
	value, err := common.RDB.HGet(context.Background(), "user:9101", "Quota").Result()
	require.NoError(t, err)
	require.Equal(t, "1000", value, "DB 失败时缓存不能先加额度，否则用户可超额消费")
}

// 扣减路径同构：DB 失败时缓存不能先扣，否则用户被误判为额度不足。
func TestDecreaseUserQuotaDoesNotTouchCacheWhenDBWriteFails(t *testing.T) {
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
	require.NoError(t, DB.AutoMigrate(&User{}))
	t.Cleanup(func() { DB.Exec("DELETE FROM users") })

	user := User{Id: 9103, Username: "quota-order-user-3", Password: "Password123!", AffCode: "qou-aff-3", Quota: 1000, Status: common.UserStatusEnabled}
	require.NoError(t, DB.Create(&user).Error)
	require.NoError(t, common.RedisHSetField("user:9103", "Quota", "1000"))

	callbackName := "test:fail_user_quota_update_decrease"
	require.NoError(t, DB.Callback().Update().Before("gorm:update").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "users" {
			tx.AddError(errors.New("injected users update failure"))
		}
	}))
	t.Cleanup(func() { _ = DB.Callback().Update().Remove(callbackName) })

	err = DecreaseUserQuota(9103, 100, true)
	require.Error(t, err, "数据库写入失败必须向上返回")

	time.Sleep(300 * time.Millisecond)
	value, err := common.RDB.HGet(context.Background(), "user:9103", "Quota").Result()
	require.NoError(t, err)
	require.Equal(t, "1000", value, "DB 失败时缓存不能先扣额度")
}

// DB 成功时缓存仍必须同步增量，否则缓存过期前用户看到的是旧余额。
func TestIncreaseUserQuotaUpdatesCacheAfterDBWrite(t *testing.T) {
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
	require.NoError(t, DB.AutoMigrate(&User{}))
	t.Cleanup(func() { DB.Exec("DELETE FROM users") })

	user := User{Id: 9102, Username: "quota-order-user-2", Password: "Password123!", AffCode: "qou-aff-2", Quota: 1000, Status: common.UserStatusEnabled}
	require.NoError(t, DB.Create(&user).Error)
	require.NoError(t, common.RedisHSetField("user:9102", "Quota", "1000"))

	require.NoError(t, IncreaseUserQuota(9102, 100, true))

	require.Eventually(t, func() bool {
		value, err := common.RDB.HGet(context.Background(), "user:9102", "Quota").Result()
		return err == nil && value == "1100"
	}, time.Second, 20*time.Millisecond, "DB 成功后缓存必须加上增量")

	var refreshed User
	require.NoError(t, DB.First(&refreshed, 9102).Error)
	require.Equal(t, 1100, refreshed.Quota)
}
