package vertex

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// 渠道配置只校验 default存在，值类型没有约束（历史配置可能是数字）。
// GetModelRegion必须按逗号-ok取字符串：直接 .(string)会让一次坏配置
// 把整条渠道的请求打成 panic。
func TestGetModelRegionIgnoresNonStringValues(t *testing.T) {
	require.Equal(t, "us-central1", GetModelRegion(`{"default":"us-central1"}`, "gemini-2.5-pro"))
	require.Equal(t, "europe-west1", GetModelRegion(`{"gemini-2.5-pro":"europe-west1","default":"us-central1"}`, "gemini-2.5-pro"))

	//模型专属值是数字：跳过它，回退到 default。
	require.Equal(t, "us-central1", GetModelRegion(`{"gemini-2.5-pro":123,"default":"us-central1"}`, "gemini-2.5-pro"))
	// default本身是数字：两个取值都不可用，回退 global，不得 panic。
	require.Equal(t, "global", GetModelRegion(`{"default":123}`, "gemini-2.5-pro"))
	//非 JSON配置按原值使用（既有行为）。
	require.Equal(t, "asia-east1", GetModelRegion("asia-east1", "gemini-2.5-pro"))
}
