package model

import (
	"testing"

	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/require"
)

// 签到奖励直接加到用户 quota 上：负的 min_quota 等于签到扣钱。前端表单的
// min(0) 只保护 UI，后台配置接口必须自己拒绝，否则 min=max=-100 时每次签到
// 都给用户扣 100。
func TestValidateOptionValueRejectsNegativeCheckinQuota(t *testing.T) {
	previous := operation_setting.GetCheckinSetting()
	saved := *previous
	t.Cleanup(func() { *previous = saved })

	require.NoError(t, validateOptionValue("checkin_setting.min_quota", "0"))
	require.NoError(t, validateOptionValue("checkin_setting.max_quota", "5000"))
	require.Error(t, validateOptionValue("checkin_setting.min_quota", "-100"))
	require.Error(t, validateOptionValue("checkin_setting.max_quota", "-1"))
	require.Error(t, validateOptionValue("checkin_setting.min_quota", "abc"))
}

// min > max 时发放逻辑退化成固定 min（MaxQuota > MinQuota 不成立），配置本身
// 应当被拒绝而不是静默改变语义。
func TestValidateOptionValueRejectsInvertedCheckinRange(t *testing.T) {
	previous := operation_setting.GetCheckinSetting()
	saved := *previous
	t.Cleanup(func() { *previous = saved })

	previous.MinQuota = 1000
	previous.MaxQuota = 5000
	require.Error(t, validateOptionValue("checkin_setting.min_quota", "9000"),
		"min above the current max must be rejected")
	require.NoError(t, validateOptionValue("checkin_setting.min_quota", "5000"))
}
