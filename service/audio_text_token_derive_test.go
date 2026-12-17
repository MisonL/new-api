package service

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 音频计费路径按 usage 的 text/audio 细分计价，但 text_tokens 是上游可选字段：
// 早期 gpt-4o-audio-preview 响应与部分 OpenAI 兼容实现只报总量与 audio_tokens，
// 不报 text_tokens。若直接拿 0 当文本 token，整段文本输入与文本输出都会漏计。
// 回推口径：文本 = 总量 - 音频（输出再减推理），显式给出 text_tokens 时不动。
func TestPostAudioConsumeQuota_DerivesTextTokensFromTotals(t *testing.T) {
	truncate(t)
	gin.SetMode(gin.TestMode)
	model.KeyColumn()

	const userId = 23
	const initial = 1_000_000
	const audioModel = "audio-text-derive-probe"
	const preConsume = 1000

	seedUser(t, userId, initial)
	seedToken(t, userId, userId, "audio-derive-key-23", initial)

	c, _ := newRealtimeProbeContext()
	info := &relaycommon.RelayInfo{
		UserId:          userId,
		TokenId:         userId,
		TokenKey:        "audio-derive-key-23",
		OriginModelName: audioModel,
		UserGroup:       "default",
		UsingGroup:      "default",
		StartTime:       time.Now(),
	}
	info.ChannelMeta = &relaycommon.ChannelMeta{UpstreamModelName: audioModel}
	info.PriceData = types.PriceData{
		ModelRatio:           1.25,
		CompletionRatio:      16,
		AudioRatio:           16,
		AudioCompletionRatio: 2,
		GroupRatioInfo:       types.GroupRatioInfo{GroupRatio: 1},
		RatiosFrozen:         true,
	}

	require.Nil(t, PreConsumeBilling(c, preConsume, info))

	// 混合场景：文本输入 700 + 音频输入 300、文本输出 100 + 音频输出 400。
	// 上游只报总量与 audio 细分，text_tokens 缺省为 0。
	usage := &dto.Usage{
		PromptTokens:     1000,
		CompletionTokens: 500,
		TotalTokens:      1500,
		PromptTokensDetails: dto.InputTokenDetails{
			AudioTokens: 300,
		},
		CompletionTokenDetails: dto.OutputTokenDetails{
			AudioTokens: 400,
		},
	}
	PostAudioConsumeQuota(c, info, usage, "")

	// 700 + 100*16 + 300*16 + 400*16*2 = 19900；乘模型倍率 1.25 与分组 1。
	const expected = 24875
	require.Equal(t, initial-expected, readUserQuota(t, userId),
		"文本部分必须按总量回推后计价，不得按 0 计费")
}

// 上游显式给出 text_tokens 时不得再按总量回推覆盖，否则会与上游口径打架。
func TestPostAudioConsumeQuota_KeepsExplicitTextTokens(t *testing.T) {
	truncate(t)
	gin.SetMode(gin.TestMode)
	model.KeyColumn()

	const userId = 24
	const initial = 1_000_000
	const audioModel = "audio-text-explicit-probe"
	const preConsume = 1000

	seedUser(t, userId, initial)
	seedToken(t, userId, userId, "audio-explicit-key-24", initial)

	c, _ := newRealtimeProbeContext()
	info := &relaycommon.RelayInfo{
		UserId:          userId,
		TokenId:         userId,
		TokenKey:        "audio-explicit-key-24",
		OriginModelName: audioModel,
		UserGroup:       "default",
		UsingGroup:      "default",
		StartTime:       time.Now(),
	}
	info.ChannelMeta = &relaycommon.ChannelMeta{UpstreamModelName: audioModel}
	info.PriceData = types.PriceData{
		ModelRatio:           1.25,
		CompletionRatio:      16,
		AudioRatio:           16,
		AudioCompletionRatio: 2,
		GroupRatioInfo:       types.GroupRatioInfo{GroupRatio: 1},
		RatiosFrozen:         true,
	}

	require.Nil(t, PreConsumeBilling(c, preConsume, info))

	// 同样总量，但文本/音频拆分显式给出：文本输入 650、文本输出 80、
	// 音频输入 350、音频输出 420（输出含推理 0）。
	usage := &dto.Usage{
		PromptTokens:     1000,
		CompletionTokens: 500,
		TotalTokens:      1500,
		PromptTokensDetails: dto.InputTokenDetails{
			TextTokens:  650,
			AudioTokens: 350,
		},
		CompletionTokenDetails: dto.OutputTokenDetails{
			TextTokens:  80,
			AudioTokens: 420,
		},
	}
	PostAudioConsumeQuota(c, info, usage, "")

	// 650 + 80*16 + 350*16 + 420*16*2 = 650+1280+5600+13440 = 20970；
	// 乘 1.25 = 26212.5，向上取整 26213。
	const expected = 26213
	require.Equal(t, initial-expected, readUserQuota(t, userId),
		"显式 text_tokens 必须原样使用")
}
