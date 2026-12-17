package service

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
)

// realtime 的逐 turn 直扣（PreWssConsumeQuota）与终态结算（PostWssConsumeQuota）
// 都走 calculateAudioQuota，但此前构造 QuotaInfo 时只传 text/audio 细分，
// dto.RealtimeUsage.InputTokenDetails.ImageTokens 被整个丢掉：上游在
// response.done 的 usage 里报告了 image_tokens，结算时既不进文本也不单独计价，
// 图像输入等于免费；而同包文本路径 calculateTextQuotaSummary 与音频路径
// PostAudioConsumeQuota 都按冻结 ImageRatio 计入。

const realtimeImageProbeModel = "realtime-image-ratio-probe"

// realtimeImageTurn 是一次含图像输入的 turn：文本 700、音频 200、图像 100，
// 输出文本 100。InputTokens 合计 1000，与细分一致。
func realtimeImageTurn() *dto.RealtimeUsage {
	return &dto.RealtimeUsage{
		TotalTokens:  1100,
		InputTokens:  1000,
		OutputTokens: 100,
		InputTokenDetails: dto.InputTokenDetails{
			TextTokens:  700,
			AudioTokens: 200,
			ImageTokens: 100,
		},
		OutputTokenDetails: dto.OutputTokenDetails{TextTokens: 100},
	}
}

// realtimeImageProbeInfo 冻结一组可手算的倍率：模型 2、补全 4、音频 5、图像 3。
func realtimeImageProbeInfo(userId int, tokenKey string) *relaycommon.RelayInfo {
	info := newRealtimeProbeInfo(userId, userId, tokenKey)
	info.OriginModelName = realtimeImageProbeModel
	info.ChannelMeta.UpstreamModelName = realtimeImageProbeModel
	info.PriceData.ModelRatio = 2
	info.PriceData.CompletionRatio = 4
	info.PriceData.AudioRatio = 5
	info.PriceData.AudioCompletionRatio = 1
	info.PriceData.ImageRatio = 3
	info.PriceData.GroupRatioInfo.GroupRatio = 1
	info.PriceData.RatiosFrozen = true
	return info
}

// 终态结算：文本 700 + 图像 100*3=300 + 输出 100*4=400 + 音频 200*5=1000
// = 2400，乘模型倍率 2 = 4800。图像被丢弃时是 2100*2=4200。
func TestPostWssConsumeQuotaChargesFrozenImageRatio(t *testing.T) {
	setupRealtimeBillingProbe(t)

	const userId = 31
	const initial = 1_000_000
	const tokenKey = "realtime-image-key-31"
	seedUser(t, userId, initial)
	seedToken(t, userId, userId, tokenKey, initial)

	c, _ := newRealtimeProbeContext()
	info := realtimeImageProbeInfo(userId, tokenKey)

	// 生产链路里请求开始前会先建立 Billing 会话（预扣 0），终态按 delta 结算。
	require.Nil(t, PreConsumeBilling(c, 0, info))
	PostWssConsumeQuota(c, info, info.OriginModelName, realtimeImageTurn(), "")

	const expected = 4800
	require.Equal(t, initial-expected, readUserQuota(t, userId),
		"realtime 终态结算必须按冻结 ImageRatio 计入输入图像 token")

	logRow := getLastLog(t)
	require.NotNil(t, logRow)
	require.Equal(t, expected, logRow.Quota)
	other, err := common.StrToMap(logRow.Other)
	require.NoError(t, err)
	require.Equal(t, true, other["image"])
	require.EqualValues(t, 100, other["image_output"])
	require.EqualValues(t, 3, other["image_ratio"])
	require.Contains(t, logRow.Content, "图像")
}

// 逐 turn 直扣必须与终态同口径，否则逐 turn 累加与结算 delta 互相打架。
func TestPreWssConsumeQuotaChargesFrozenImageRatio(t *testing.T) {
	setupRealtimeBillingProbe(t)

	const userId = 32
	const initial = 1_000_000
	const tokenKey = "realtime-image-key-32"
	seedUser(t, userId, initial)
	seedToken(t, userId, userId, tokenKey, initial)

	c, _ := newRealtimeProbeContext()
	info := realtimeImageProbeInfo(userId, tokenKey)

	require.NoError(t, PreWssConsumeQuota(c, info, realtimeImageTurn(), nil))

	const expected = 4800
	require.Equal(t, initial-expected, readUserQuota(t, userId),
		"逐 turn 直扣必须按冻结 ImageRatio 计入输入图像 token")
}

// 冻结为 0 的图像倍率（未定价图像）必须原样生效：若误判缺失并回查实时配置，
// 管理员事后配的倍率会给已经发生的请求补扣费用。
func TestPostWssConsumeQuotaHonorsFrozenZeroImageRatio(t *testing.T) {
	setupRealtimeBillingProbe(t)
	withLiveImageRatio(t, realtimeImageProbeModel, 3)

	const userId = 33
	const initial = 1_000_000
	const tokenKey = "realtime-image-key-33"
	seedUser(t, userId, initial)
	seedToken(t, userId, userId, tokenKey, initial)

	c, _ := newRealtimeProbeContext()
	info := realtimeImageProbeInfo(userId, tokenKey)
	info.PriceData.ImageRatio = 0

	require.Nil(t, PreConsumeBilling(c, 0, info))
	PostWssConsumeQuota(c, info, info.OriginModelName, realtimeImageTurn(), "")

	// 图像免费：文本 700 + 输出 400 + 音频 1000 = 2100，乘 2 = 4200。
	const expected = 4200
	require.Equal(t, initial-expected, readUserQuota(t, userId),
		"冻结的 0 图像倍率必须生效，不得回退实时配置")
}
