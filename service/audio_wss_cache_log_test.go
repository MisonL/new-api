package service

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 音频与 realtime 结算已经按冻结 CacheRatio 折算缓存命中的文本输入，
// 但日志构造固定写 cache_tokens=0、cache_ratio=0：前台看不到缓存命中，
// 用户核对账单时只能看到一笔无法解释的差额。
//
// 日志分项必须与实际计价同值，且与文本路径同口径（命中 token 上限是文本输入）。

func TestPostAudioConsumeQuotaLogsChargedCacheTokens(t *testing.T) {
	truncate(t)
	gin.SetMode(gin.TestMode)
	model.KeyColumn()

	const userId = 71
	const initial = 1_000_000
	const audioModel = "audio-cache-log-probe"
	const tokenKey = "audio-cache-log-key-71"
	seedUser(t, userId, initial)
	seedToken(t, userId, userId, tokenKey, initial)

	c, _ := newRealtimeProbeContext()
	info := newAudioImageProbeInfo(userId, tokenKey, audioModel, types.PriceData{
		ModelRatio:           2,
		CompletionRatio:      4,
		CacheRatio:           0.1,
		AudioRatio:           5,
		AudioCompletionRatio: 1,
		GroupRatioInfo:       types.GroupRatioInfo{GroupRatio: 1},
		RatiosFrozen:         true,
	})
	require.Nil(t, PreConsumeBilling(c, 1000, info))

	usage := &dto.Usage{
		PromptTokens:     1000,
		CompletionTokens: 100,
		TotalTokens:      1100,
		PromptTokensDetails: dto.InputTokenDetails{
			TextTokens:   800,
			AudioTokens:  200,
			CachedTokens: 500,
		},
		CompletionTokenDetails: dto.OutputTokenDetails{TextTokens: 100},
	}
	PostAudioConsumeQuota(c, info, usage, "")

	// 未命中文本 300 + 缓存 500*0.1=50 + 输出 100*4=400 + 音频 200*5=1000
	// = 1750，乘模型倍率 2 = 3500。
	const expected = 3500
	require.Equal(t, initial-expected, readUserQuota(t, userId))

	logRow := getLastLog(t)
	require.NotNil(t, logRow)
	require.Equal(t, expected, logRow.Quota)
	other, err := common.StrToMap(logRow.Other)
	require.NoError(t, err)
	require.EqualValues(t, 500, other["cache_tokens"],
		"命中缓存的文本输入必须写进日志，金额已按 CacheRatio 折算: %v", other)
	require.EqualValues(t, 0.1, other["cache_ratio"])
}

func TestPostWssConsumeQuotaLogsChargedCacheTokens(t *testing.T) {
	setupRealtimeBillingProbe(t)

	const userId = 72
	const initial = 1_000_000
	const tokenKey = "realtime-cache-log-key-72"
	seedUser(t, userId, initial)
	seedToken(t, userId, userId, tokenKey, initial)

	c, _ := newRealtimeProbeContext()
	info := newRealtimeProbeInfo(userId, userId, tokenKey)
	info.OriginModelName = "realtime-cache-log-probe"
	info.ChannelMeta.UpstreamModelName = info.OriginModelName
	info.PriceData.ModelRatio = 2
	info.PriceData.CompletionRatio = 4
	info.PriceData.CacheRatio = 0.1
	info.PriceData.GroupRatioInfo.GroupRatio = 1
	info.PriceData.RatiosFrozen = true

	require.Nil(t, PreConsumeBilling(c, 0, info))

	usage := &dto.RealtimeUsage{
		TotalTokens:  1600,
		InputTokens:  1000,
		OutputTokens: 600,
		InputTokenDetails: dto.InputTokenDetails{
			TextTokens:   1000,
			CachedTokens: 400,
		},
		OutputTokenDetails: dto.OutputTokenDetails{TextTokens: 600},
	}
	PostWssConsumeQuota(c, info, info.OriginModelName, usage, "")

	// 未命中文本 600 + 缓存 400*0.1=40 + 输出 600*4=2400 = 3040，乘模型倍率 2
	// = 6080。
	const expected = 6080
	require.Equal(t, initial-expected, readUserQuota(t, userId))

	logRow := getLastLog(t)
	require.NotNil(t, logRow)
	require.Equal(t, expected, logRow.Quota)
	other, err := common.StrToMap(logRow.Other)
	require.NoError(t, err)
	require.EqualValues(t, 400, other["cache_tokens"],
		"逐 turn 与终态结算已按 CacheRatio 折算，日志必须写出命中 token: %v", other)
	require.EqualValues(t, 0.1, other["cache_ratio"])
}
