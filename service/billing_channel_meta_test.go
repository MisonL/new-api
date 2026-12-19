package service

import (
	"errors"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/stretchr/testify/require"
)

// 内置搜索本地执行不经渠道选路，RelayInfo.ChannelMeta 为 nil。此时
// MarkSettleFailure / MarkUsageStatsFailure 若直接读 relayInfo.ChannelId
// （内嵌 *ChannelMeta 指针）会空指针 panic，把一次结算失败变成进程崩溃。
func TestMarkFailureHelpersTolerateNilChannelMeta(t *testing.T) {
	truncate(t)
	c := testSearchContext(t)
	info := &relaycommon.RelayInfo{UserId: 5901, TokenId: 59011, RequestId: "req-nil-channel-meta"}
	require.Nil(t, info.ChannelMeta)

	require.NotPanics(t, func() {
		MarkSettleFailure(c, info, 100, errors.New("settle failed"), nil)
	})
	require.NotPanics(t, func() {
		MarkUsageStatsFailure(c, info, 100, errors.New("stats failed"), nil)
	})
}
