package aws

import (
	"context"
	"fmt"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
)

// 客户端断开时看门狗会关闭上游流并返回 context.Canceled；这条路径必须记为
// client_gone，否则渠道健康探针把每次断连都算成上游故障。
func TestConverseStreamWatchdogMarksClientGone(t *testing.T) {
	info := &relaycommon.RelayInfo{IsStream: true, StreamStatus: relaycommon.NewStreamStatus()}

	apiErr, usage := converseStreamWatchdogError(info, context.Canceled, &dto.Usage{PromptTokens: 7})

	require.Nil(t, apiErr, "a client disconnect must not be reported as a channel error")
	require.NotNil(t, usage)
	require.Equal(t, relaycommon.StreamEndReasonClientGone, info.StreamStatus.EndReason)
	require.True(t, info.StreamStatus.IsCanceled())
}

// 空闲超时是真实的上游故障，必须仍然报错。
func TestConverseStreamWatchdogIdleTimeoutReportsError(t *testing.T) {
	info := &relaycommon.RelayInfo{IsStream: true, StreamStatus: relaycommon.NewStreamStatus()}

	apiErr, _ := converseStreamWatchdogError(info, fmt.Errorf("idle"), nil)

	require.NotNil(t, apiErr, "an idle upstream stream must still fail")
	require.NotEqual(t, relaycommon.StreamEndReasonClientGone, info.StreamStatus.EndReason)
}
