package common

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// 非正的定时间隔（SYNC_FREQUENCY=0 等）会让维护循环变成无休眠紧循环，
// 持续全量重读数据库；配置必须兜回默认值而不是原样使用。
func TestNormalizePositiveSeconds(t *testing.T) {
	require.Equal(t, 60, NormalizePositiveSeconds(0, 60, "SYNC_FREQUENCY"))
	require.Equal(t, 60, NormalizePositiveSeconds(-5, 60, "SYNC_FREQUENCY"))
	require.Equal(t, 30, NormalizePositiveSeconds(30, 60, "SYNC_FREQUENCY"))
}
