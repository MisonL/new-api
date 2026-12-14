package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

// DataExportInterval 直接决定 UpdateQuotaData 的 Sleep 时长：0/负数会让循环
// 变成无休眠紧循环，持续持缓存锁打数据库；非数字被 Atoi 吞成 0 同理。既要在
// 写库前拒绝坏值（否则坏值持久化、重启后读回），也要在读回路径兜底。
func TestUpdateOptionRejectsNonPositiveDataExportInterval(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&Option{}))
	previous := common.DataExportInterval
	previousMap := common.OptionMap
	common.OptionMap = make(map[string]string)
	t.Cleanup(func() {
		common.DataExportInterval = previous
		common.OptionMap = previousMap
		DB.Where("key = ?", "DataExportInterval").Delete(&Option{})
	})

	for _, bad := range []string{"0", "-5", "abc", ""} {
		require.Error(t, UpdateOption("DataExportInterval", bad),
			"间隔 %q 必须在写库前被拒绝", bad)
		require.Equal(t, previous, common.DataExportInterval,
			"坏值 %q 不能改动当前间隔", bad)
	}

	require.NoError(t, UpdateOption("DataExportInterval", "10"))
	require.Equal(t, 10, common.DataExportInterval)

	// 库里遗留的坏值在启动/同步时被读回：更新映射必须保留当前值。
	common.DataExportInterval = 10
	require.NoError(t, updateOptionMap("DataExportInterval", "0"))
	require.Equal(t, 10, common.DataExportInterval, "读回路径不能把间隔置 0")
}
