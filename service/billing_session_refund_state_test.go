package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// 补充预扣时资金来源已扣款、令牌预扣失败且资金回滚也失败，意味着钱包/订阅
// 已被扣走一笔不在 preConsumedQuota / tokenConsumed 里的额度。NeedsRefund 必须
// 看到它，否则控制器 defer 的 Refund 直接早退，这笔额度永久损失。
func TestBillingSessionFailedFundingRollbackStaysRefundable(t *testing.T) {
	session := &BillingSession{}
	session.pendingFundingRollback = 10

	require.True(t, session.needsRefundLocked(),
		"补充预扣回滚失败后必须仍需退款")

	// 对照组：没有任何预扣时不产生退款义务。
	clean := &BillingSession{}
	require.False(t, clean.needsRefundLocked())
}
