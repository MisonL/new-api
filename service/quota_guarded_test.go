package service

import (
	"testing"

	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/stretchr/testify/require"
)

// Midjourney的准入检查读余额与真正扣减之间没有锁：并发请求都能通过
// 检查，不带守卫的扣减会把余额扣成负数。守卫版在 SQL层判定余额。
func TestPostConsumeQuotaGuardedPreventsWalletOverdraw(t *testing.T) {
	truncate(t)
	model.KeyColumn()

	const userId, tokenId = 91, 91
	seedUser(t, userId, 100)
	seedToken(t, tokenId, userId, "guarded-overdraw-key", 100)

	info := &relaycommon.RelayInfo{UserId: userId, TokenId: tokenId, TokenKey: "guarded-overdraw-key"}
	require.NoError(t, PostConsumeQuotaGuarded(info, 80, 0, false))
	require.Error(t, PostConsumeQuotaGuarded(info, 80, 0, false),
		"第二笔并发扣费必须被余额守卫拒绝")

	var user model.User
	require.NoError(t, model.DB.First(&user, userId).Error)
	require.Equal(t, 20, user.Quota, "余额不得被扣成负数")

	var token model.Token
	require.NoError(t, model.DB.First(&token, tokenId).Error)
	require.Equal(t, 20, token.RemainQuota)
}

// 钱包扣成功、令牌层失败时，必须回滚钱包：调用方看到 charged=false会把
// 任务行额度记为0，失败退款不会回补这笔半截扣款。
func TestPostConsumeQuotaGuardedRollsBackWalletWhenTokenFails(t *testing.T) {
	truncate(t)
	model.KeyColumn()

	const userId, tokenId = 92, 92
	seedUser(t, userId, 1000)
	seedToken(t, tokenId, userId, "guarded-token-fail-key", 100)

	installTokenQuotaUpdateFailure(t)

	info := &relaycommon.RelayInfo{UserId: userId, TokenId: tokenId, TokenKey: "guarded-token-fail-key"}
	require.Error(t, PostConsumeQuotaGuarded(info, 80, 0, false))
	require.NoError(t, model.DB.Exec("DROP TRIGGER IF EXISTS token_quota_update_fail").Error)

	var user model.User
	require.NoError(t, model.DB.First(&user, userId).Error)
	require.Equal(t, 1000, user.Quota, "令牌层失败时钱包扣款必须回滚")
}

// 令牌余额不足时，钱包扣款同样要回滚，不能留下半截状态。
func TestPostConsumeQuotaGuardedRollsBackWalletWhenTokenInsufficient(t *testing.T) {
	truncate(t)
	model.KeyColumn()

	const userId, tokenId = 93, 93
	seedUser(t, userId, 1000)
	seedToken(t, tokenId, userId, "guarded-token-short-key", 10)

	info := &relaycommon.RelayInfo{UserId: userId, TokenId: tokenId, TokenKey: "guarded-token-short-key"}
	require.Error(t, PostConsumeQuotaGuarded(info, 80, 0, false))

	var user model.User
	require.NoError(t, model.DB.First(&user, userId).Error)
	require.Equal(t, 1000, user.Quota, "令牌不足时钱包扣款必须回滚")

	var token model.Token
	require.NoError(t, model.DB.First(&token, tokenId).Error)
	require.Equal(t, 10, token.RemainQuota)
}
