package service

import (
	"testing"

	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/stretchr/testify/require"
)

// 上游只发文本增量、response.done 又不带 usage 时（客户端中途断开或兼容
// 上游不回报 usage），逐事件计数是唯一的用量来源。OpenAI Realtime 协议里
// 正文文本的增量事件是 response.text.delta / response.output_text.delta，
// 漏掉它们会让纯文本连接按 0 结算、把预扣全额退回。
func TestCountTokenRealtimeCountsTextDeltaEvents(t *testing.T) {
	info := &relaycommon.RelayInfo{}
	for _, eventType := range []string{
		"response.text.delta",
		"response.output_text.delta",
	} {
		textTokens, audioTokens, err := CountTokenRealtime(info, dto.RealtimeEvent{
			Type:  eventType,
			Delta: "hello world, this is a probe sentence.",
		}, "gpt-4o-mini")
		require.NoError(t, err)
		require.Greater(t, textTokens, 0, "%s 必须计入输出文本 token", eventType)
		require.Zero(t, audioTokens)
	}
}
