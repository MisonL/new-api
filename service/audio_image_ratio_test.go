package service

import (
	"fmt"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// withLiveImageRatio 在用例运行期间把实时 ImageRatio 表替换为只含该模型的值，
// 并在用例结束时恢复原表。LoadFromJsonString 是整体替换语义，因此必须保存
// 原 JSON 再恢复；本用例不调用 t.Parallel，不会与其它用例并发改写共享配置。
func withLiveImageRatio(t *testing.T, modelName string, ratio float64) {
	t.Helper()
	saved := ratio_setting.ImageRatio2JSONString()
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateImageRatioByJSONString(saved))
	})
	require.NoError(t, ratio_setting.UpdateImageRatioByJSONString(fmt.Sprintf(`{"%s":%v}`, modelName, ratio)))
}

// newAudioImageProbeInfo 构造与生产音频结算一致的最小 RelayInfo：把倍率冻结进
// PriceData 并置 RatiosFrozen，让 PostAudioConsumeQuota 走冻结快照而非回查
// 实时倍率表（否则测到的不是生产的冻结语义）。
func newAudioImageProbeInfo(userId int, tokenKey, modelName string, priceData types.PriceData) *relaycommon.RelayInfo {
	info := &relaycommon.RelayInfo{
		UserId:          userId,
		TokenId:         userId,
		TokenKey:        tokenKey,
		OriginModelName: modelName,
		UserGroup:       "default",
		UsingGroup:      "default",
		StartTime:       time.Now(),
	}
	info.ChannelMeta = &relaycommon.ChannelMeta{UpstreamModelName: modelName}
	info.PriceData = priceData
	return info
}

// 音频结算此前只按 text/audio 细分计价：PromptTokensDetails.ImageTokens
// 既不进文本（回推时被显式减掉），也没有按 ImageRatio 单独计价，图像输入在
// 音频路径等于免费；文字路径 calculateTextQuotaSummary 则按冻结 ImageRatio
// 计入。这里用真实 PostAudioConsumeQuota + SQLite 验证同口径。
//
// gpt-4o-audio-preview 等音频模型的 ModelPriceHelper 走按量计费路径，
// 冻结进 PriceData 的 ImageRatio 就是请求开始时 GetImageRatio 的结果；
// 因此冻结值用 3、期望金额按 3 手算，实时倍率表不参与（不修改全局表，
// 避免与其它用例并发改写共享配置）。
func TestPostAudioConsumeQuotaChargesFrozenImageRatio(t *testing.T) {
	truncate(t)
	gin.SetMode(gin.TestMode)
	model.KeyColumn()

	const userId = 27
	const initial = 1_000_000
	const audioModel = "audio-image-frozen-probe"
	const tokenKey = "audio-image-key-27"

	seedUser(t, userId, initial)
	seedToken(t, userId, userId, tokenKey, initial)

	c, _ := newRealtimeProbeContext()
	info := newAudioImageProbeInfo(userId, tokenKey, audioModel, types.PriceData{
		ModelRatio:           2,
		CompletionRatio:      4,
		CacheRatio:           0.1,
		ImageRatio:           3,
		AudioRatio:           5,
		AudioCompletionRatio: 1,
		GroupRatioInfo:       types.GroupRatioInfo{GroupRatio: 1},
		RatiosFrozen:         true,
	})

	require.Nil(t, PreConsumeBilling(c, 1000, info))

	// 文本输入 700（其中缓存命中 200）、音频输入 200、图像输入 100；
	// 文本输出 100。
	usage := &dto.Usage{
		PromptTokens:     1000,
		CompletionTokens: 100,
		TotalTokens:      1100,
		PromptTokensDetails: dto.InputTokenDetails{
			TextTokens:   700,
			AudioTokens:  200,
			ImageTokens:  100,
			CachedTokens: 200,
		},
		CompletionTokenDetails: dto.OutputTokenDetails{
			TextTokens: 100,
		},
	}
	PostAudioConsumeQuota(c, info, usage, "")

	// 未命中文本 500 + 缓存 200*0.1=20 + 输出 100*4=400 + 音频 200*5=1000
	// + 图像 100*3=300 = 2220，乘模型倍率 2 = 4440。
	// 图像不按冻结倍率计价时是 3840。
	const expected = 4440
	require.Equal(t, initial-expected, readUserQuota(t, userId),
		"图像输入必须按冻结 ImageRatio 与文本链路口径一致计价")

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

// 请求开始后才改实时 ImageRatio：结算必须仍用请求开始时冻结的快照，
// 否则同一请求的金额取决于结算时刻的管理员配置。实时表改为 9 时，
// 若实现回查实时配置，图像按 9 计费（2100+900=3000 → 6000）。
func TestPostAudioConsumeQuotaUsesFrozenImageRatioAfterLiveChange(t *testing.T) {
	truncate(t)
	gin.SetMode(gin.TestMode)
	model.KeyColumn()

	const userId = 33
	const initial = 1_000_000
	const audioModel = "audio-image-live-change-probe"
	const tokenKey = "audio-image-key-33"

	seedUser(t, userId, initial)
	seedToken(t, userId, userId, tokenKey, initial)

	c, _ := newRealtimeProbeContext()
	info := newAudioImageProbeInfo(userId, tokenKey, audioModel, types.PriceData{
		ModelRatio:           2,
		CompletionRatio:      4,
		ImageRatio:           3,
		AudioRatio:           5,
		AudioCompletionRatio: 1,
		GroupRatioInfo:       types.GroupRatioInfo{GroupRatio: 1},
		RatiosFrozen:         true,
	})

	require.Nil(t, PreConsumeBilling(c, 1000, info))

	// 请求预扣完成后管理员把实时倍率从 3 改成 9。
	withLiveImageRatio(t, audioModel, 9)

	usage := &dto.Usage{
		PromptTokens:     1000,
		CompletionTokens: 100,
		TotalTokens:      1100,
		PromptTokensDetails: dto.InputTokenDetails{
			TextTokens:  700,
			AudioTokens: 200,
			ImageTokens: 100,
		},
		CompletionTokenDetails: dto.OutputTokenDetails{TextTokens: 100},
	}
	PostAudioConsumeQuota(c, info, usage, "")

	// 文本 700 + 输出 400 + 音频 1000 + 图像 100*3=300 = 2400，乘 2 = 4800。
	// 若错误地回查实时倍率 9：700+400+1000+900=3000，乘 2 = 6000。
	const expected = 4800
	require.Equal(t, initial-expected, readUserQuota(t, userId),
		"结算必须使用请求开始时冻结的 ImageRatio")

	logRow := getLastLog(t)
	require.NotNil(t, logRow)
	other, err := common.StrToMap(logRow.Other)
	require.NoError(t, err)
	require.EqualValues(t, 3, other["image_ratio"])
	require.EqualValues(t, 100, other["image_output"])
}

// 上游不返回 text_tokens 时按「总量 − 音频 − 图像」回推文本；图像必须从
// 文本里扣除后，再按自己的 ImageRatio 计价，不能既算文本又算图像。
func TestPostAudioConsumeQuotaDerivedTextExcludesImageTokens(t *testing.T) {
	truncate(t)
	gin.SetMode(gin.TestMode)
	model.KeyColumn()

	const userId = 28
	const initial = 1_000_000
	const audioModel = "audio-image-derived-probe"
	const tokenKey = "audio-image-key-28"

	seedUser(t, userId, initial)
	seedToken(t, userId, userId, tokenKey, initial)

	c, _ := newRealtimeProbeContext()
	info := newAudioImageProbeInfo(userId, tokenKey, audioModel, types.PriceData{
		ModelRatio:           2,
		CompletionRatio:      4,
		CacheRatio:           0.1,
		ImageRatio:           3,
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
			AudioTokens:  200,
			ImageTokens:  100,
			CachedTokens: 200,
		},
	}
	PostAudioConsumeQuota(c, info, usage, "")

	// 回推文本 1000-200-100=700，命中缓存 200：
	// 500 + 20 + 400 + 1000 + 300 = 2220，乘 2 = 4440。
	const expected = 4440
	require.Equal(t, initial-expected, readUserQuota(t, userId))

	logRow := getLastLog(t)
	require.NotNil(t, logRow)
	other, err := common.StrToMap(logRow.Other)
	require.NoError(t, err)
	require.EqualValues(t, 700, other["text_input"], "回推文本不得包含图像 token")
	require.EqualValues(t, 100, other["image_output"])
}

// 0 是合法的冻结倍率：ImageRatio 快照为 0 时图像免费，不得因为“看起来没配”
// 回查实时表。这里把实时 ImageRatio 设为 9，若实现回查实时配置，图像会按
// 9 计费（2100+900=3000 → 6000），用例即可捕捉；同时断言日志倍率来自快照 0。
func TestPostAudioConsumeQuotaFrozenZeroImageRatioDoesNotFallBackToLive(t *testing.T) {
	truncate(t)
	gin.SetMode(gin.TestMode)
	model.KeyColumn()

	const userId = 29
	const initial = 1_000_000
	const audioModel = "audio-image-zero-probe"
	const tokenKey = "audio-image-key-29"

	withLiveImageRatio(t, audioModel, 9)

	seedUser(t, userId, initial)
	seedToken(t, userId, userId, tokenKey, initial)

	c, _ := newRealtimeProbeContext()
	info := newAudioImageProbeInfo(userId, tokenKey, audioModel, types.PriceData{
		ModelRatio:           2,
		CompletionRatio:      4,
		ImageRatio:           0,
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
			TextTokens:  700,
			AudioTokens: 200,
			ImageTokens: 100,
		},
		CompletionTokenDetails: dto.OutputTokenDetails{TextTokens: 100},
	}
	PostAudioConsumeQuota(c, info, usage, "")

	// 文本 700 + 输出 400 + 音频 1000 = 2100，乘 2 = 4200；图像倍率 0。
	const expected = 4200
	require.Equal(t, initial-expected, readUserQuota(t, userId))

	logRow := getLastLog(t)
	require.NotNil(t, logRow)
	other, err := common.StrToMap(logRow.Other)
	require.NoError(t, err)
	require.Equal(t, true, other["image"])
	require.EqualValues(t, 0, other["image_ratio"], "冻结的 0 倍率必须保持为 0")
	require.EqualValues(t, 100, other["image_output"])
}

// 无图像 token 时保持既有金额与日志形状，避免修复把普通音频请求的账单改掉。
func TestPostAudioConsumeQuotaNoImageTokensKeepsExistingCaliber(t *testing.T) {
	truncate(t)
	gin.SetMode(gin.TestMode)
	model.KeyColumn()

	const userId = 30
	const initial = 1_000_000
	const audioModel = "audio-image-none-probe"
	const tokenKey = "audio-image-key-30"

	seedUser(t, userId, initial)
	seedToken(t, userId, userId, tokenKey, initial)

	c, _ := newRealtimeProbeContext()
	info := newAudioImageProbeInfo(userId, tokenKey, audioModel, types.PriceData{
		ModelRatio:           2,
		CompletionRatio:      4,
		ImageRatio:           3,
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
			TextTokens:  800,
			AudioTokens: 200,
		},
		CompletionTokenDetails: dto.OutputTokenDetails{TextTokens: 100},
	}
	PostAudioConsumeQuota(c, info, usage, "")

	// 800 + 100*4 + 200*5 = 2200，乘 2 = 4400。
	const expected = 4400
	require.Equal(t, initial-expected, readUserQuota(t, userId))

	logRow := getLastLog(t)
	require.NotNil(t, logRow)
	other, err := common.StrToMap(logRow.Other)
	require.NoError(t, err)
	require.NotContains(t, other, "image")
	require.NotContains(t, logRow.Content, "图像")
}

// 按次计费只按 ModelPrice 收一次请求价，token 细分不参与；不能把图像 token
// 再乘一次 ImageRatio 叠加上去。
func TestPostAudioConsumeQuotaPerCallIgnoresImageTokens(t *testing.T) {
	truncate(t)
	gin.SetMode(gin.TestMode)
	model.KeyColumn()

	const userId = 31
	const initial = 1_000_000
	const audioModel = "audio-image-percall-probe"
	const tokenKey = "audio-image-key-31"

	seedUser(t, userId, initial)
	seedToken(t, userId, userId, tokenKey, initial)

	c, _ := newRealtimeProbeContext()
	info := newAudioImageProbeInfo(userId, tokenKey, audioModel, types.PriceData{
		UsePrice:       true,
		ModelPrice:     0.02,
		ImageRatio:     3,
		GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1},
		RatiosFrozen:   true,
	})

	const preConsume = 10000
	require.Nil(t, PreConsumeBilling(c, preConsume, info))

	usage := &dto.Usage{
		PromptTokens:     1000,
		CompletionTokens: 100,
		TotalTokens:      1100,
		PromptTokensDetails: dto.InputTokenDetails{
			TextTokens:  700,
			AudioTokens: 200,
			ImageTokens: 100,
		},
		CompletionTokenDetails: dto.OutputTokenDetails{TextTokens: 100},
	}
	PostAudioConsumeQuota(c, info, usage, "")

	// 0.02 * 500000 = 10000，与 token 无关。
	const expected = 10000
	require.Equal(t, initial-expected, readUserQuota(t, userId))

	logRow := getLastLog(t)
	require.NotNil(t, logRow)
	other, err := common.StrToMap(logRow.Other)
	require.NoError(t, err)
	require.NotContains(t, other, "image_ratio")
}

// 阶梯表达式由自己处理 img/img_o/ai/ao；音频结算的 ImageRatio 只能用于
// 非阶梯路径，不能在表达式额度上再加一遍。
func TestPostAudioConsumeQuotaTieredExpressionPricesImageTokensOnce(t *testing.T) {
	truncate(t)
	gin.SetMode(gin.TestMode)
	model.KeyColumn()

	const userId = 32
	const initial = 1_000_000
	const audioModel = "audio-image-tiered-probe"
	const tokenKey = "audio-image-key-32"
	const expr = `tier("base", p * 2 + c * 10 + img * 5 + ai * 3 + ao * 4 + img_o * 6)`

	seedUser(t, userId, initial)
	seedToken(t, userId, userId, tokenKey, initial)

	c, _ := newRealtimeProbeContext()
	info := makeRelayInfo(expr, 1.0, 1000, 500)
	info.UserId = userId
	info.TokenId = userId
	info.TokenKey = tokenKey
	info.OriginModelName = audioModel
	info.UserGroup = "default"
	info.UsingGroup = "default"
	info.StartTime = time.Now()
	info.ChannelMeta = &relaycommon.ChannelMeta{UpstreamModelName: audioModel}
	info.PriceData = types.PriceData{
		ImageRatio:     3,
		GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1},
	}

	require.Nil(t, PreConsumeBilling(c, info.FinalPreConsumedQuota, info))

	usage := &dto.Usage{
		PromptTokens:     1000,
		CompletionTokens: 500,
		TotalTokens:      1500,
		PromptTokensDetails: dto.InputTokenDetails{
			TextTokens:  700,
			AudioTokens: 200,
			ImageTokens: 100,
		},
		CompletionTokenDetails: dto.OutputTokenDetails{
			TextTokens:  300,
			AudioTokens: 100,
			ImageTokens: 100,
		},
	}
	PostAudioConsumeQuota(c, info, usage, "")

	// p = 1000 - img100 - ai200 = 700；c = 500 - img_o100 - ao100 = 300。
	// 700*2 + 300*10 + 100*5 + 200*3 + 100*4 + 100*6 = 6500；
	// 6500 / 1M * 500000 = 3250。
	const expected = 3250
	require.Equal(t, initial-expected, readUserQuota(t, userId))

	logRow := getLastLog(t)
	require.NotNil(t, logRow)
	require.Equal(t, expected, logRow.Quota)
	other, err := common.StrToMap(logRow.Other)
	require.NoError(t, err)
	require.Equal(t, "tiered_expr", other["billing_mode"])
	require.NotContains(t, other, "image_ratio")
}
