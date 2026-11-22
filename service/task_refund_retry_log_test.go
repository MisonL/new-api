package service

import (
	"context"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

// 退款日志的既定规则是「只在资金来源层本次真正到账时记录」。原先的跳过
// 条件多带了 !tokenApplied 一项：首次令牌失败已写过一笔带失败标记的退款
// 日志，重试补做令牌层时 walletApplied=false、tokenApplied=true，条件不
// 成立，又落第二笔同额退款日志，退款统计重复计数。

func TestRefundTaskQuotaLogsOnceAcrossTokenRetry(t *testing.T) {
	truncate(t)
	model.KeyColumn()

	const userId, tokenId, channelId = 76, 76, 76
	seedUser(t, userId, 1_000_000)
	seedToken(t, tokenId, userId, "refund-retry-log-key", 1_000_000)
	seedChannel(t, channelId)

	task := makeTask(userId, channelId, 800, tokenId, BillingSourceWallet, 0)
	require.NoError(t, model.DB.Create(task).Error)

	installTokenQuotaUpdateFailure(t)
	require.Error(t, RefundTaskQuota(context.Background(), task, "retry probe"),
		"令牌层失败必须上抛，让调用方回退终态重试")

	// 令牌触发器移除后的补做重试：资金层已到账，不再重复记退款。
	require.NoError(t, model.DB.Exec("DROP TRIGGER IF EXISTS token_quota_update_fail").Error)
	require.NoError(t, RefundTaskQuota(context.Background(), task, "retry probe"))

	var refundLogs []model.Log
	require.NoError(t, model.DB.Where("type = ?", model.LogTypeRefund).Find(&refundLogs).Error)
	require.Len(t, refundLogs, 1, "令牌补做重试不得重复记一笔退款日志")

	var user model.User
	require.NoError(t, model.DB.First(&user, userId).Error)
	require.Equal(t, 1_000_800, user.Quota, "资金层只退一次预扣")
}
