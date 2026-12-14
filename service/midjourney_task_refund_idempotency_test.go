package service

import (
	"context"
	"errors"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// 退款链路在写库失败时会回退任务终态并重试。MySQL/PG 上「语句已提交、
// 客户端只收到错误」的 lost-ack 会让第一次退款看起来失败；没有幂等记录时
// 重试会给同一笔预扣再退一次。这里直接模拟同一个任务的两次退款调用。
func TestRefundMidjourneyTaskQuotaIsIdempotentAcrossRetries(t *testing.T) {
	truncate(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Midjourney{}, &model.QuotaRefundRecord{}))

	require.NoError(t, model.DB.Create(&model.User{Id: 9501, Username: "mj-refund-idem", Quota: 0}).Error)
	require.NoError(t, model.DB.Create(&model.Token{
		Id: 9502, UserId: 9501, Key: "sk-mj-refund-idem", Name: "probe",
		RemainQuota: 0, UsedQuota: 60, ExpiredTime: -1, Status: 1,
	}).Error)
	task := &model.Midjourney{
		MjId: "mj-idem-task", UserId: 9501, Action: "IMAGINE", Code: 1,
		Status: "FAILURE", Quota: 60, ChannelId: 1,
		PrivateData: model.TaskPrivateData{TokenId: 9502},
	}
	require.NoError(t, model.DB.Create(task).Error)

	require.True(t, RefundMidjourneyTaskQuota(context.Background(), task, "构图失败"))
	// 模拟 lost-ack 后的重试：同一任务再退一次。
	require.True(t, RefundMidjourneyTaskQuota(context.Background(), task, "构图失败"))

	var user model.User
	require.NoError(t, model.DB.First(&user, 9501).Error)
	require.Equal(t, 60, user.Quota, "同一笔预扣不得被退两次")

	var token model.Token
	require.NoError(t, model.DB.First(&token, 9502).Error)
	require.Equal(t, 60, token.RemainQuota)
	require.Zero(t, token.UsedQuota)
}

// 钱包已退、令牌层失败时返回 false 让调用方回退重试；重试只补做令牌层，
// 钱包层次不再累加（两层各自的幂等记录）。
func TestRefundMidjourneyTokenFailureRetriesOnlyTokenLayer(t *testing.T) {
	truncate(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Midjourney{}, &model.QuotaRefundRecord{}))
	require.NoError(t, model.DB.Create(&model.User{Id: 9511, Username: "mj-refund-token-retry", Quota: 0}).Error)
	require.NoError(t, model.DB.Create(&model.Token{
		Id: 9512, UserId: 9511, Key: "sk-mj-refund-token-retry", Name: "probe",
		RemainQuota: 0, UsedQuota: 70, ExpiredTime: -1, Status: 1,
	}).Error)
	task := &model.Midjourney{
		MjId: "mj-token-retry", UserId: 9511, Action: "IMAGINE", Code: 1,
		Status: "FAILURE", Quota: 70, ChannelId: 1,
		PrivateData: model.TaskPrivateData{TokenId: 9512},
	}
	require.NoError(t, model.DB.Create(task).Error)

	const callbackName = "test:fail_mj_refund_token_update"
	require.NoError(t, model.DB.Callback().Update().Before("gorm:update").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "tokens" {
			tx.AddError(errors.New("injected token refund failure"))
		}
	}))
	require.False(t, RefundMidjourneyTaskQuota(context.Background(), task, "构图失败"),
		"令牌层失败必须让调用方回退重试")
	require.NoError(t, model.DB.Callback().Update().Remove(callbackName))

	var user model.User
	require.NoError(t, model.DB.First(&user, 9511).Error)
	require.Equal(t, 70, user.Quota, "钱包层在第一次调用时已退")

	require.True(t, RefundMidjourneyTaskQuota(context.Background(), task, "构图失败"))
	require.NoError(t, model.DB.First(&user, 9511).Error)
	require.Equal(t, 70, user.Quota, "重试不得再次累加钱包")
	var token model.Token
	require.NoError(t, model.DB.First(&token, 9512).Error)
	require.Equal(t, 70, token.RemainQuota)
	require.Zero(t, token.UsedQuota)
}
