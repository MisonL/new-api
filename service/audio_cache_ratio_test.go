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

// 音频计费路径此前完全没有缓存计价：QuotaInfo 不填 CachedTokens/CacheRatio，
// 命中缓存的文本输入按全价扣费。文字路径（text_quota.go）与 realtime 路径
// 都已按冻结 CacheRatio 折算，音频路径必须同源。
func TestPostAudioConsumeQuota_AppliesFrozenCacheRatio(t *testing.T) {
	truncate(t)
	gin.SetMode(gin.TestMode)
	model.KeyColumn()

	const userId = 25
	const initial = 1_000_000
	const audioModel = "audio-cache-probe"
	const preConsume = 1000

	seedUser(t, userId, initial)
	seedToken(t, userId, userId, "audio-cache-key-25", initial)

	c, _ := newRealtimeProbeContext()
	info := &relaycommon.RelayInfo{
		UserId:          userId,
		TokenId:         userId,
		TokenKey:        "audio-cache-key-25",
		OriginModelName: audioModel,
		UserGroup:       "default",
		UsingGroup:      "default",
		StartTime:       time.Now(),
	}
	info.ChannelMeta = &relaycommon.ChannelMeta{UpstreamModelName: audioModel}
	info.PriceData = types.PriceData{
		ModelRatio:           2,
		CompletionRatio:      4,
		CacheRatio:           0.1,
		AudioRatio:           5,
		AudioCompletionRatio: 1,
		GroupRatioInfo:       types.GroupRatioInfo{GroupRatio: 1},
		RatiosFrozen:         true,
	}

	require.Nil(t, PreConsumeBilling(c, preConsume, info))

	// 文本输入 800（其中缓存命中 500）、音频输入 200、文本输出 100。
	usage := &dto.Usage{
		PromptTokens:     1000,
		CompletionTokens: 100,
		TotalTokens:      1100,
		PromptTokensDetails: dto.InputTokenDetails{
			CachedTokens: 500,
			AudioTokens:  200,
		},
		CompletionTokenDetails: dto.OutputTokenDetails{},
	}
	PostAudioConsumeQuota(c, info, usage, "")

	// 未命中文本 300 + 缓存 500*0.1=50 + 文本输出 100*4=400 + 音频输入 200*5=1000
	// = 1750，乘模型倍率 2 = 3500。不折算缓存时为 4400。
	const expected = 3500
	require.Equal(t, initial-expected, readUserQuota(t, userId),
		"命中缓存的文本输入必须按冻结 CacheRatio 折算")
}

// 上游不返回 CacheRatio/缓存字段时行为不变：CachedTokens 为 0 不参与折算。
func TestPostAudioConsumeQuota_NoCacheHitKeepsFullPrice(t *testing.T) {
	truncate(t)
	gin.SetMode(gin.TestMode)
	model.KeyColumn()

	const userId = 26
	const initial = 1_000_000
	const audioModel = "audio-nocache-probe"
	const preConsume = 1000

	seedUser(t, userId, initial)
	seedToken(t, userId, userId, "audio-nocache-key-26", initial)

	c, _ := newRealtimeProbeContext()
	info := &relaycommon.RelayInfo{
		UserId:          userId,
		TokenId:         userId,
		TokenKey:        "audio-nocache-key-26",
		OriginModelName: audioModel,
		UserGroup:       "default",
		UsingGroup:      "default",
		StartTime:       time.Now(),
	}
	info.ChannelMeta = &relaycommon.ChannelMeta{UpstreamModelName: audioModel}
	info.PriceData = types.PriceData{
		ModelRatio:           2,
		CompletionRatio:      4,
		CacheRatio:           0.1,
		AudioRatio:           5,
		AudioCompletionRatio: 1,
		GroupRatioInfo:       types.GroupRatioInfo{GroupRatio: 1},
		RatiosFrozen:         true,
	}

	require.Nil(t, PreConsumeBilling(c, preConsume, info))

	usage := &dto.Usage{
		PromptTokens:     1000,
		CompletionTokens: 100,
		TotalTokens:      1100,
		PromptTokensDetails: dto.InputTokenDetails{
			AudioTokens: 200,
		},
	}
	PostAudioConsumeQuota(c, info, usage, "")

	// 800 + 400 + 1000 = 2200，乘 2 = 4400。
	const expected = 4400
	require.Equal(t, initial-expected, readUserQuota(t, userId))
}
