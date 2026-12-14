package controller

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// 巡检间隔必须钳到至少 1 分钟：小数/零配置经 math.Round 会得 0，
// 退化为背靠背全量巡检（每轮两次全量 DB 查询）。
func TestAutoTestChannelIntervalClampsToMinimum(t *testing.T) {
	cases := []struct {
		frequency float64
		want      time.Duration
	}{
		{0, time.Minute},
		{0.4, time.Minute},
		{-3, time.Minute},
		{0.6, time.Minute},
		{1, time.Minute},
		{1.4, time.Minute},
		{2.5, 3 * time.Minute},
		{10, 10 * time.Minute},
	}
	for _, tc := range cases {
		require.Equal(t, tc.want, autoTestChannelInterval(tc.frequency), "frequency=%v", tc.frequency)
	}
}
