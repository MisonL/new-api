package service

import (
	"testing"

	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/stretchr/testify/require"
)

// 资金已扣、令牌扣减失败且资金回滚也失败时，钱包已经少额度，调用方却按
// 扣费失败把任务行额度清零，异步退款路径覆盖不到这笔钱。回滚错误必须并进
// 返回值，调用方的 MarkSettleFailure会把它写进消费日志 other供对账。
func TestPostConsumeQuotaGuardedSurfacesRollbackFailure(t *testing.T) {
	truncate(t)

	const userID = 75
	seedUser(t, userID, 1000)
	// 用户余额只许减不许增：扣费语句正常生效，回滚语句必定失败。
	require.NoError(t, model.DB.Exec(
		`CREATE TRIGGER user_quota_rollback_fail BEFORE UPDATE ON users WHEN NEW.quota > OLD.quota BEGIN SELECT RAISE(ABORT, 'injected rollback failure'); END;`,
	).Error)
	t.Cleanup(func() {
		require.NoError(t, model.DB.Exec("DROP TRIGGER IF EXISTS user_quota_rollback_fail").Error)
	})

	info := &relaycommon.RelayInfo{
		UserId:    userID,
		TokenId:   7501,
		TokenKey:  "missing-token",
		RequestId: "rollback-probe",
	}
	// 不放令牌行：令牌层扣减返回额度不足，随后资金回滚被触发器拒绝。
	err := PostConsumeQuotaGuarded(info, 100, 0, false)
	require.Error(t, err)
	require.ErrorIs(t, err, model.ErrTokenQuotaInsufficient)
	require.Contains(t, err.Error(), "rollback funding charge failed",
		"资金回滚失败必须并进返回值，供调用方写进可对账的消费日志")
}
