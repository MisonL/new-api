package service

import (
	"encoding/base64"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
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

// Realtime GA 把 beta 的 response.audio.delta / response.audio_transcript.delta
// 改名为 response.output_audio.delta / response.output_audio_transcript.delta。
// 上游按 GA 发事件时，逐事件计数必须同样计入输出音频 / 转写文本；漏认会让
// response.done 缺 usage 时的结算按 0 记账。
func TestCountTokenRealtimeCountsGAAudioDeltaEvents(t *testing.T) {
	// 24kHz pcm16：两个样本 4 字节 = 1/12000 秒，乘输出音频换算系数后应 > 0。
	pcm := base64.StdEncoding.EncodeToString(make([]byte, 4*24000))
	info := &relaycommon.RelayInfo{OutputAudioFormat: "pcm16"}

	textTokens, audioTokens, err := CountTokenRealtime(info, dto.RealtimeEvent{
		Type:  dto.RealtimeEventResponseOutputAudioDelta,
		Delta: pcm,
	}, "gpt-4o-mini")
	require.NoError(t, err)
	require.Greater(t, audioTokens, 0, "response.output_audio.delta 必须计入音频 token")
	require.Zero(t, textTokens)

	textTokens, audioTokens, err = CountTokenRealtime(info, dto.RealtimeEvent{
		Type:  dto.RealtimeEventResponseOutputAudioTranscriptDelta,
		Delta: "hello world, this is a probe sentence.",
	}, "gpt-4o-mini")
	require.NoError(t, err)
	require.Greater(t, textTokens, 0, "response.output_audio_transcript.delta 必须计入文本 token")
	require.Zero(t, audioTokens)
}
