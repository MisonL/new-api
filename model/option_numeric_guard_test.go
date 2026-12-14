package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

// QuotaPerUnit 与 ChannelDisableThreshold 不校验数值形态时，"NaN"/"inf"/0
// 会经 strconv.ParseFloat 落进全局变量：计价全部失真，或通道延迟阈值变成
// 永远超时（NaN 转 int64 后是负值，`ms > threshold` 恒真，自动禁用把正常
// 通道全部禁用）。
func TestUpdateOptionRejectsNonFiniteNumericSettings(t *testing.T) {
	previousOptionMap := common.OptionMap
	previousQuotaPerUnit := common.QuotaPerUnit
	previousThreshold := common.ChannelDisableThreshold
	common.OptionMap = map[string]string{}
	t.Cleanup(func() {
		DB.Exec("DELETE FROM options")
		common.OptionMap = previousOptionMap
		common.QuotaPerUnit = previousQuotaPerUnit
		common.ChannelDisableThreshold = previousThreshold
	})

	for _, value := range []string{"NaN", "nan", "inf", "-inf", "0", "-1", ""} {
		require.Error(t, UpdateOption("QuotaPerUnit", value), "QuotaPerUnit=%q must be rejected", value)
	}
	for _, value := range []string{"NaN", "nan", "inf", "-inf", "-1", ""} {
		require.Error(t, UpdateOption("ChannelDisableThreshold", value), "ChannelDisableThreshold=%q must be rejected", value)
	}
	require.Equal(t, previousQuotaPerUnit, common.QuotaPerUnit)
	require.Equal(t, previousThreshold, common.ChannelDisableThreshold)

	require.NoError(t, UpdateOption("ChannelDisableThreshold", "0"))
	require.NoError(t, UpdateOption("QuotaPerUnit", "500000"))
	require.Equal(t, 500000.0, common.QuotaPerUnit)
}
