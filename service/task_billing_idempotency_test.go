package service

import (
	"context"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

// 退款链路在写库失败时会回退任务终态并重试。MySQL/PG 上「语句已提交、
// 客户端只收到错误」的 lost-ack 会让第一次退款看起来失败；没有幂等记录时
// 重试会给同一笔预扣再退一次钱包和令牌。
func TestRefundTaskQuotaIsIdempotentAcrossRetries(t *testing.T) {
	truncate(t)
	model.KeyColumn()

	const userId, tokenId, channelId = 81, 81, 81
	const preConsumed = 800
	seedUser(t, userId, 0)
	seedToken(t, tokenId, userId, "task-refund-idem-key", 0)
	require.NoError(t, model.DB.Model(&model.Token{}).Where("id = ?", tokenId).
		Update("used_quota", preConsumed).Error)
	seedChannel(t, channelId)

	task := makeTask(userId, channelId, preConsumed, tokenId, BillingSourceWallet, 0)
	require.NoError(t, model.DB.Create(task).Error)

	require.NoError(t, RefundTaskQuota(context.Background(), task, "probe failure"))
	// 模拟 lost-ack 后的重试：同一任务再退一次。
	require.NoError(t, RefundTaskQuota(context.Background(), task, "probe failure"))

	var user model.User
	require.NoError(t, model.DB.First(&user, userId).Error)
	require.Equal(t, preConsumed, user.Quota, "同一笔预扣不得被退两次")

	var token model.Token
	require.NoError(t, model.DB.First(&token, tokenId).Error)
	require.Equal(t, preConsumed, token.RemainQuota)
	require.Zero(t, token.UsedQuota)

	require.Equal(t, int64(1), countLogs(t), "lost-ack 重试不得重复记退款日志")
}

func TestRecalculateTaskQuotaIsIdempotentAcrossRetries(t *testing.T) {
	truncate(t)
	model.KeyColumn()

	const userId, tokenId, channelId = 82, 82, 82
	const preConsumed = 100
	const actualQuota = 60
	seedUser(t, userId, 1000)
	seedToken(t, tokenId, userId, "task-settle-idem-key", 1000)
	require.NoError(t, model.DB.Model(&model.Token{}).Where("id = ?", tokenId).
		Update("used_quota", preConsumed).Error)
	seedChannel(t, channelId)

	task := makeTask(userId, channelId, preConsumed, tokenId, BillingSourceWallet, 0)
	require.NoError(t, model.DB.Create(task).Error)

	require.NoError(t, RecalculateTaskQuota(context.Background(), task, actualQuota, "probe settle"))
	// 同一 (预扣, 实际) 的差额只应应用一次。
	require.NoError(t, RecalculateTaskQuota(context.Background(), task, actualQuota, "probe settle"))

	var user model.User
	require.NoError(t, model.DB.First(&user, 82).Error)
	require.Equal(t, 1040, user.Quota, "差额退还只应用一次")

	var token model.Token
	require.NoError(t, model.DB.First(&token, tokenId).Error)
	require.Equal(t, 1040, token.RemainQuota)
	require.Equal(t, 60, token.UsedQuota)

	var persisted model.Task
	require.NoError(t, model.DB.First(&persisted, task.ID).Error)
	require.Equal(t, actualQuota, persisted.Quota)

	require.Equal(t, int64(1), countLogs(t), "同一笔差额结算不得重复记日志")
}

// 资金层已退、令牌层失败：返回 error 让调用方回退重试；重试只补做令牌层，
// 钱包不重复累加，任务额度在令牌层成功后才回写。
func TestRecalculateTaskQuotaTokenFailureRetriesOnlyTokenLayer(t *testing.T) {
	truncate(t)
	model.KeyColumn()

	const userId, tokenId, channelId = 83, 83, 83
	const preConsumed = 100
	const actualQuota = 60
	seedUser(t, userId, 1000)
	seedToken(t, tokenId, userId, "task-settle-token-retry-key", 1000)
	require.NoError(t, model.DB.Model(&model.Token{}).Where("id = ?", tokenId).
		Update("used_quota", preConsumed).Error)
	seedChannel(t, channelId)

	task := makeTask(userId, channelId, preConsumed, tokenId, BillingSourceWallet, 0)
	require.NoError(t, model.DB.Create(task).Error)

	installTokenQuotaUpdateFailure(t)
	require.Error(t, RecalculateTaskQuota(context.Background(), task, actualQuota, "probe settle"),
		"令牌层失败必须返回 error 让调用方回退重试")
	require.NoError(t, model.DB.Exec("DROP TRIGGER IF EXISTS token_quota_update_fail").Error)

	var user model.User
	require.NoError(t, model.DB.First(&user, userId).Error)
	require.Equal(t, 1040, user.Quota, "第一次调用资金层已退")

	var stillPre model.Task
	require.NoError(t, model.DB.First(&stillPre, task.ID).Error)
	require.Equal(t, preConsumed, stillPre.Quota, "令牌层失败时不得回写结算额度")

	require.NoError(t, RecalculateTaskQuota(context.Background(), task, actualQuota, "probe settle"))

	require.NoError(t, model.DB.First(&user, userId).Error)
	require.Equal(t, 1040, user.Quota, "重试不得再次累加钱包")
	var token model.Token
	require.NoError(t, model.DB.First(&token, tokenId).Error)
	require.Equal(t, 1040, token.RemainQuota)
	require.Equal(t, 60, token.UsedQuota)
	var settled model.Task
	require.NoError(t, model.DB.First(&settled, task.ID).Error)
	require.Equal(t, actualQuota, settled.Quota)

	require.Equal(t, int64(1), countLogs(t), "首次调用的失败日志之外不得再记一笔结算")
}

func TestRefundTaskQuotaTokenFailureRetriesOnlyTokenLayer(t *testing.T) {
	truncate(t)
	model.KeyColumn()

	const userId, tokenId, channelId = 84, 84, 84
	const preConsumed = 500
	seedUser(t, userId, 0)
	seedToken(t, tokenId, userId, "task-refund-token-retry-key", 0)
	require.NoError(t, model.DB.Model(&model.Token{}).Where("id = ?", tokenId).
		Update("used_quota", preConsumed).Error)
	seedChannel(t, channelId)

	task := makeTask(userId, channelId, preConsumed, tokenId, BillingSourceWallet, 0)
	require.NoError(t, model.DB.Create(task).Error)

	installTokenQuotaUpdateFailure(t)
	require.Error(t, RefundTaskQuota(context.Background(), task, "probe failure"))
	require.NoError(t, model.DB.Exec("DROP TRIGGER IF EXISTS token_quota_update_fail").Error)

	var user model.User
	require.NoError(t, model.DB.First(&user, userId).Error)
	require.Equal(t, preConsumed, user.Quota, "钱包层在第一次调用时已退")

	require.NoError(t, RefundTaskQuota(context.Background(), task, "probe failure"))

	require.NoError(t, model.DB.First(&user, userId).Error)
	require.Equal(t, preConsumed, user.Quota, "重试不得再次累加钱包")
	var token model.Token
	require.NoError(t, model.DB.First(&token, tokenId).Error)
	require.Equal(t, preConsumed, token.RemainQuota)
	require.Zero(t, token.UsedQuota)
}

// 统计的「恰好一次」不能挂在资金层的 applied 上：令牌层失败会让调用方回退
// 重试，而重试时资金层按幂等记录跳过（fundingApplied=false），旧实现据此
// 跳过 used_quota 调整，统计永远停在预扣值。修复后统计用独立 once 标记，
// 重试必须恰好补记一次。
func TestRecalculateTaskQuotaRecordsStatsOnceAfterTokenLegRetry(t *testing.T) {
	truncate(t)
	model.KeyColumn()

	const userId, tokenId, channelId = 83, 83, 83
	const preConsumed = 100
	const actualQuota = 60
	seedUser(t, userId, 1000)
	seedToken(t, tokenId, userId, "task-stats-retry-key", 1100)
	// 提交阶段已按预扣额度记过统计。
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", userId).
		Update("used_quota", preConsumed).Error)
	require.NoError(t, model.DB.Model(&model.Token{}).Where("id = ?", tokenId).
		Update("used_quota", preConsumed).Error)
	seedChannel(t, channelId)

	task := makeTask(userId, channelId, preConsumed, tokenId, BillingSourceWallet, 0)
	require.NoError(t, model.DB.Create(task).Error)

	// 第一次结算：令牌行缺失 → 令牌层失败；资金层已应用。
	require.NoError(t, model.DB.Unscoped().Delete(&model.Token{}, tokenId).Error)
	require.Error(t, RecalculateTaskQuota(context.Background(), task, actualQuota, "probe settle"))

	// 恢复令牌行后重试：资金层按幂等记录跳过，令牌层与统计必须补做。
	seedToken(t, tokenId, userId, "task-stats-retry-key", 1100)
	require.NoError(t, model.DB.Model(&model.Token{}).Where("id = ?", tokenId).
		Update("used_quota", preConsumed).Error)
	require.NoError(t, RecalculateTaskQuota(context.Background(), task, actualQuota, "probe settle"))

	var user model.User
	require.NoError(t, model.DB.First(&user, userId).Error)
	require.Equal(t, 1040, user.Quota, "差额退还只应用一次")
	require.Equal(t, actualQuota, user.UsedQuota, "used_quota 必须补记差额（100 → 60），不能停在预扣值")

	// 再重试一次：不允许统计二次回退。
	require.NoError(t, RecalculateTaskQuota(context.Background(), task, actualQuota, "probe settle"))
	require.NoError(t, model.DB.First(&user, userId).Error)
	require.Equal(t, actualQuota, user.UsedQuota)
}

// 提交结算失败时资金层只收了预扣额度：退款必须按实际收取额退，而不是按
// 任务额度。此前按任务额度退，资金层会多退「任务额度 - 预扣」。
func TestRefundTaskQuotaUsesCollectedAmountsAfterSettleFailure(t *testing.T) {
	truncate(t)
	model.KeyColumn()

	const userId, tokenId, channelId = 84, 84, 84
	const taskQuota = 800
	const fundingCollected = 300
	const tokenCollected = 650
	seedUser(t, userId, 0)
	seedToken(t, tokenId, userId, "task-collected-refund-key", 0)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", userId).
		Update("used_quota", taskQuota).Error)
	require.NoError(t, model.DB.Model(&model.Token{}).Where("id = ?", tokenId).
		Update("used_quota", taskQuota).Error)
	seedChannel(t, channelId)

	task := makeTask(userId, channelId, taskQuota, tokenId, BillingSourceWallet, 0)
	funding := fundingCollected
	token := tokenCollected
	task.PrivateData.BillingContext = &model.TaskBillingContext{
		FundingCollectedQuota: &funding,
		TokenCollectedQuota:   &token,
	}
	require.NoError(t, model.DB.Create(task).Error)

	require.NoError(t, RefundTaskQuota(context.Background(), task, "probe settle failure refund"))
	require.NoError(t, RefundTaskQuota(context.Background(), task, "probe settle failure refund"))

	var user model.User
	require.NoError(t, model.DB.First(&user, userId).Error)
	require.Equal(t, fundingCollected, user.Quota, "资金腿只收过预扣 300，不得按任务额度 800 退")

	var tokenRow model.Token
	require.NoError(t, model.DB.First(&tokenRow, tokenId).Error)
	require.Equal(t, tokenCollected, tokenRow.RemainQuota, "令牌腿按实际收取 650 退")
}

// 差额结算后，提交时记录的两条腿实际收取额必须同步推进同一差额，否则后续
// 退款按陈旧基准退：先按 60 结算（已收 60），退款又按 100 退，多退 40。
func TestRecalculateTaskQuotaAdvancesCollectedBasis(t *testing.T) {
	truncate(t)
	model.KeyColumn()

	const userId, tokenId, channelId = 85, 85, 85
	const preConsumed = 100
	const actualQuota = 60
	const fundingCollected = 40 // 提交结算失败时资金腿只收了 40
	const tokenCollected = 100  // 令牌腿已结算到 100
	seedUser(t, userId, 1000)
	seedToken(t, tokenId, userId, "task-recalc-collected-key", 1000)
	require.NoError(t, model.DB.Model(&model.Token{}).Where("id = ?", tokenId).
		Update("used_quota", preConsumed).Error)
	seedChannel(t, channelId)

	task := makeTask(userId, channelId, preConsumed, tokenId, BillingSourceWallet, 0)
	funding := fundingCollected
	token := tokenCollected
	task.PrivateData.BillingContext = &model.TaskBillingContext{
		FundingCollectedQuota: &funding,
		TokenCollectedQuota:   &token,
	}
	require.NoError(t, model.DB.Create(task).Error)

	require.NoError(t, RecalculateTaskQuota(context.Background(), task, actualQuota, "probe recalc"))

	// 收取基准随差额 -40 推进：资金 40→0，令牌 100→60。
	var persisted model.Task
	require.NoError(t, model.DB.First(&persisted, task.ID).Error)
	require.NotNil(t, persisted.PrivateData.BillingContext)
	require.NotNil(t, persisted.PrivateData.BillingContext.FundingCollectedQuota)
	require.Equal(t, 0, *persisted.PrivateData.BillingContext.FundingCollectedQuota)
	require.NotNil(t, persisted.PrivateData.BillingContext.TokenCollectedQuota)
	require.Equal(t, actualQuota, *persisted.PrivateData.BillingContext.TokenCollectedQuota)

	// 随后退款只按推进后的基准退：资金 0、令牌 60。
	require.NoError(t, RefundTaskQuota(context.Background(), &persisted, "probe refund after recalc"))
	var user model.User
	require.NoError(t, model.DB.First(&user, userId).Error)
	require.Equal(t, 1040, user.Quota, "资金腿：结算退款 40 + 退款基准 0")
	var tokenRow model.Token
	require.NoError(t, model.DB.First(&tokenRow, tokenId).Error)
	require.Equal(t, 1100, tokenRow.RemainQuota, "令牌腿：结算退还 40 + 退款 60（预扣 100）")
}
