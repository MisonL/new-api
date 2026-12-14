package model

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// 退款在写库失败时会回退任务终态并重试。若上一次写库其实已经在服务端
// 提交、只是客户端丢失了应答（lost-ack），重试必须跳过已应用的组成；
// 否则同一笔预扣被退两次。这里直接对同一 (scope, ref) 退款两次。
func TestRefundUserQuotaOnceAppliesOnce(t *testing.T) {
	db := openTestDB(t, &User{}, &QuotaRefundRecord{})
	previous := DB
	DB = db
	t.Cleanup(func() { DB = previous })

	require.NoError(t, db.Create(&User{Id: 9401, Username: "refund-once", Quota: 100}).Error)

	applied, err := RefundUserQuotaOnce("midjourney", "mj-9401", 9401, 50)
	require.NoError(t, err)
	require.True(t, applied)

	applied, err = RefundUserQuotaOnce("midjourney", "mj-9401", 9401, 50)
	require.NoError(t, err)
	require.False(t, applied, "同一笔退款的重复调用不得再次累加")

	var user User
	require.NoError(t, db.First(&user, 9401).Error)
	require.Equal(t, 150, user.Quota)

	var records int64
	require.NoError(t, db.Model(&QuotaRefundRecord{}).Count(&records).Error)
	require.Equal(t, int64(1), records)
}

// 事务失败必须整体回滚：既不加额度，也不留下退款记录，下次可安全重试。
func TestRefundUserQuotaOnceRollsBackOnFailure(t *testing.T) {
	db := openTestDB(t, &User{}, &QuotaRefundRecord{})
	previous := DB
	DB = db
	t.Cleanup(func() { DB = previous })

	require.NoError(t, db.Create(&User{Id: 9402, Username: "refund-rollback", Quota: 100}).Error)

	const callbackName = "test:fail_refund_user_update"
	require.NoError(t, db.Callback().Update().Before("gorm:update").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "users" {
			tx.AddError(errors.New("injected refund failure"))
		}
	}))

	applied, err := RefundUserQuotaOnce("midjourney", "mj-9402", 9402, 50)
	require.Error(t, err)
	require.False(t, applied)

	var user User
	require.NoError(t, db.First(&user, 9402).Error)
	require.Equal(t, 100, user.Quota)
	var records int64
	require.NoError(t, db.Model(&QuotaRefundRecord{}).Count(&records).Error)
	require.Zero(t, records, "失败事务不得留下去重记录，否则重试会被误判为已退款")

	require.NoError(t, db.Callback().Update().Remove(callbackName))
	applied, err = RefundUserQuotaOnce("midjourney", "mj-9402", 9402, 50)
	require.NoError(t, err)
	require.True(t, applied)
	require.NoError(t, db.First(&user, 9402).Error)
	require.Equal(t, 150, user.Quota)
}

// 令牌退款的列语义与 IncreaseTokenQuota 一致：remain_quota 增加、
// used_quota 减少；重复调用只应用一次。
func TestRefundTokenQuotaOnceAppliesOnce(t *testing.T) {
	db := openTestDB(t, &Token{}, &QuotaRefundRecord{})
	previous := DB
	DB = db
	t.Cleanup(func() { DB = previous })

	require.NoError(t, db.Create(&Token{
		Id: 9403, UserId: 9, Key: "sk-refund-once", Name: "refund-probe",
		RemainQuota: 10, UsedQuota: 100, ExpiredTime: -1,
	}).Error)

	applied, err := RefundTokenQuotaOnce("midjourney", "mj-9403", 9403, "sk-refund-once", 60)
	require.NoError(t, err)
	require.True(t, applied)

	applied, err = RefundTokenQuotaOnce("midjourney", "mj-9403", 9403, "sk-refund-once", 60)
	require.NoError(t, err)
	require.False(t, applied)

	var token Token
	require.NoError(t, db.First(&token, 9403).Error)
	require.Equal(t, 70, token.RemainQuota)
	require.Equal(t, 40, token.UsedQuota)
}

// 钱包与令牌是独立组成：钱包已退、令牌失败后再试，只补做令牌，钱包不重复。
func TestRefundComponentsAreIdempotentIndependently(t *testing.T) {
	db := openTestDB(t, &User{}, &Token{}, &QuotaRefundRecord{})
	previous := DB
	DB = db
	t.Cleanup(func() { DB = previous })

	require.NoError(t, db.Create(&User{Id: 9404, Username: "refund-components", Quota: 0}).Error)
	require.NoError(t, db.Create(&Token{
		Id: 9405, UserId: 9, Key: "sk-refund-components", Name: "probe",
		RemainQuota: 0, UsedQuota: 80, ExpiredTime: -1,
	}).Error)

	applied, err := RefundUserQuotaOnce("midjourney", "mj-9404", 9404, 80)
	require.NoError(t, err)
	require.True(t, applied)

	// 令牌层第一次失败：只回滚令牌组成与它自己的记录。
	const callbackName = "test:fail_refund_token_update"
	require.NoError(t, db.Callback().Update().Before("gorm:update").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "tokens" {
			tx.AddError(errors.New("injected token refund failure"))
		}
	}))
	applied, err = RefundTokenQuotaOnce("midjourney", "mj-9404", 9405, "sk-refund-components", 80)
	require.Error(t, err)
	require.False(t, applied)
	require.NoError(t, db.Callback().Update().Remove(callbackName))

	applied, err = RefundTokenQuotaOnce("midjourney", "mj-9404", 9405, "sk-refund-components", 80)
	require.NoError(t, err)
	require.True(t, applied)

	var user User
	require.NoError(t, db.First(&user, 9404).Error)
	require.Equal(t, 80, user.Quota, "钱包组成不得被令牌层的重试再次累加")
	var token Token
	require.NoError(t, db.First(&token, 9405).Error)
	require.Equal(t, 80, token.RemainQuota)
	require.Zero(t, token.UsedQuota)
}

// 目标行已不存在（并发硬删）时更新 0 行、err 为 nil。不能把「没有退到钱」
// 记成已完成：去重记录必须随事务回滚，让调用方按失败处理并受重试上限约束。
func TestRefundUserQuotaOnceFailsWhenTargetRowMissing(t *testing.T) {
	db := openTestDB(t, &User{}, &QuotaRefundRecord{})
	previous := DB
	DB = db
	t.Cleanup(func() { DB = previous })

	applied, err := RefundUserQuotaOnce("midjourney", "mj-missing-user", 9499, 50)
	require.Error(t, err)
	require.False(t, applied)

	var records int64
	require.NoError(t, db.Model(&QuotaRefundRecord{}).Count(&records).Error)
	require.Zero(t, records, "目标行缺失时不得留下去重记录")
}
