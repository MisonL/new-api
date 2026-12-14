package model

import (
	"context"
	"testing"

	"github.com/QuantumNous/new-api/common"
	miniredis "github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/require"
)

// 礼品码生成/领取在事务里直接写 quota 列，不经过缓存增量路径。事务提交后
// 此前调用 GetUserQuota(id, true) 想刷新缓存，但它走的是 updateUserQuotaCache
// 的 HSETNX：字段已存在时不覆盖，缓存里仍是转账前的旧额度。用户据此继续
// 消费，转进礼品码的额度还能被另一个账号领取，形成双花。
//
// 修复方向与兑换码/充值一致：提交后直接失效整条用户缓存，下次读取回源。
func TestGiftCodeQuotaChangeInvalidatesUserCache(t *testing.T) {
	db := setupGiftCodeTestDB(t)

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

	creator := User{Id: 8801, Username: "gc-creator", Password: "Password123!", AffCode: "gc-creator-aff", Quota: 1000, Status: common.UserStatusEnabled}
	receiver := User{Id: 8802, Username: "gc-receiver", Password: "Password123!", AffCode: "gc-receiver-aff", Email: "gc-receiver@example.com", Quota: 100, Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(&creator).Error)
	require.NoError(t, db.Create(&receiver).Error)

	// 模拟缓存里已有转账前的额度（任何活跃用户首次回填后都会存在这个字段）。
	require.NoError(t, common.RedisHSetField("user:8801", "Quota", "1000"))
	require.NoError(t, common.RedisHSetField("user:8802", "Quota", "100"))

	bindType, bindValue, boundUser, err := NormalizeGiftCodeReceiver(GiftCodeReceiverTypeEmail, receiver.Email)
	require.NoError(t, err)

	giftCode, err := CreateGiftCode(creator.Id, 300, boundUser.Id, bindType, bindValue, "hi", common.GetTimestamp()+3600)
	require.NoError(t, err)

	creatorQuota, err := GetUserQuota(creator.Id, false)
	require.NoError(t, err)
	require.Equal(t, 700, creatorQuota, "生成后缓存必须反映已转出的额度，否则可继续双花")

	_, err = ReceiveGiftCode(giftCode.Code, receiver.Id, "thanks")
	require.NoError(t, err)

	receiverQuota, err := GetUserQuota(receiver.Id, false)
	require.NoError(t, err)
	require.Equal(t, 400, receiverQuota, "领取后缓存必须反映到账的额度")

	// 直接核对缓存字段确实被失效/更新，而非恰好回源。
	value, err := common.RDB.HGet(context.Background(), "user:8801", "Quota").Result()
	if err == nil {
		require.Equal(t, "700", value)
	}
}
