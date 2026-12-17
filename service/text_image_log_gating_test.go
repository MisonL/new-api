package service

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 图像分项日志只在 ImageRatio 真正参与额度计算时才有意义。按次计费
// （UsePrice）与分档表达式分别按 ModelPrice 或表达式计价，ImageRatio 不参与
// 金额；此时写 image_ratio/image_output 会让日志看起来按图像倍率计过费，
// 与账单金额对不上。WSS 与音频结算路径已有该门控，文本路径此前缺失。
// 这里用真实 PostTextConsumeQuota + SQLite 钉住三种计价模式下的日志形状。

const textImageLogProbeModel = "text-image-log-probe"

func newTextImageLogProbeInfo(userId int, tokenKey string, priceData types.PriceData) *relaycommon.RelayInfo {
	info := &relaycommon.RelayInfo{
		UserId:          userId,
		TokenId:         userId,
		TokenKey:        tokenKey,
		OriginModelName: textImageLogProbeModel,
		UserGroup:       "default",
		UsingGroup:      "default",
		StartTime:       time.Now(),
	}
	info.ChannelMeta = &relaycommon.ChannelMeta{UpstreamModelName: textImageLogProbeModel}
	info.PriceData = priceData
	return info
}

func textImageLogProbeUsage() *dto.Usage {
	return &dto.Usage{
		PromptTokens:     1000,
		CompletionTokens: 10,
		TotalTokens:      1010,
		PromptTokensDetails: dto.InputTokenDetails{
			ImageTokens: 100,
		},
	}
}

func lastLogOther(t *testing.T) map[string]interface{} {
	t.Helper()
	logRow := getLastLog(t)
	require.NotNil(t, logRow)
	other, err := common.StrToMap(logRow.Other)
	require.NoError(t, err)
	return other
}

// 按次计费：金额由 ModelPrice 决定（0.02 美元 = 10000 配额），ImageRatio 不参与。
func TestPostTextConsumeQuotaOmitsImageLogUnderModelPrice(t *testing.T) {
	truncate(t)
	gin.SetMode(gin.TestMode)
	model.KeyColumn()

	const userId = 61
	const initial = 1_000_000
	const tokenKey = "text-image-log-key-61"
	seedUser(t, userId, initial)
	seedToken(t, userId, userId, tokenKey, initial)

	c, _ := newRealtimeProbeContext()
	info := newTextImageLogProbeInfo(userId, tokenKey, types.PriceData{
		UsePrice:       true,
		ModelPrice:     0.02,
		ImageRatio:     3,
		GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1},
		RatiosFrozen:   true,
	})
	require.Nil(t, PreConsumeBilling(c, 1000, info))

	PostTextConsumeQuota(c, info, textImageLogProbeUsage(), nil)

	const expected = 10000
	require.Equal(t, initial-expected, readUserQuota(t, userId))
	logRow := getLastLog(t)
	require.NotNil(t, logRow)
	require.Equal(t, expected, logRow.Quota)

	other := lastLogOther(t)
	_, hasImage := other["image"]
	require.False(t, hasImage, "按次计费时 ImageRatio 不参与金额，日志不能写图像分项: %v", other)
}

// 分档表达式：金额由表达式决定（p*2+c*10 = 1000*2+10*10 = 2100，除以 1e6
// 再乘 QuotaPerUnit=500000 得 1050 配额），ImageRatio 不参与。
func TestPostTextConsumeQuotaOmitsImageLogUnderTieredBilling(t *testing.T) {
	truncate(t)
	gin.SetMode(gin.TestMode)
	model.KeyColumn()

	const userId = 62
	const initial = 1_000_000
	const tokenKey = "text-image-log-key-62"
	seedUser(t, userId, initial)
	seedToken(t, userId, userId, tokenKey, initial)

	c, _ := newRealtimeProbeContext()
	info := newTextImageLogProbeInfo(userId, tokenKey, types.PriceData{
		ImageRatio:     3,
		GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1},
		RatiosFrozen:   true,
	})
	info.TieredBillingSnapshot = makeSnapshot(flatExpr, 1, 1000, 10)

	require.Nil(t, PreConsumeBilling(c, 1000, info))

	PostTextConsumeQuota(c, info, textImageLogProbeUsage(), nil)

	logRow := getLastLog(t)
	require.NotNil(t, logRow)
	require.Equal(t, 1050, logRow.Quota, "金额必须来自分档表达式")

	other := lastLogOther(t)
	_, hasImage := other["image"]
	require.False(t, hasImage, "分档表达式结算时 ImageRatio 不参与金额，日志不能写图像分项: %v", other)
}

// 倍率计费：图像 token 按 ImageRatio 参与金额，分项必须保留，且金额手算可核。
// 文本 900 + 图像 100*3=300 + 输出 10 = 1210，乘模型倍率 1 = 1210。
func TestPostTextConsumeQuotaKeepsImageLogUnderRatioBilling(t *testing.T) {
	truncate(t)
	gin.SetMode(gin.TestMode)
	model.KeyColumn()

	const userId = 63
	const initial = 1_000_000
	const tokenKey = "text-image-log-key-63"
	seedUser(t, userId, initial)
	seedToken(t, userId, userId, tokenKey, initial)

	c, _ := newRealtimeProbeContext()
	info := newTextImageLogProbeInfo(userId, tokenKey, types.PriceData{
		ModelRatio:      1,
		CompletionRatio: 1,
		ImageRatio:      3,
		GroupRatioInfo:  types.GroupRatioInfo{GroupRatio: 1},
		RatiosFrozen:    true,
	})
	require.Nil(t, PreConsumeBilling(c, 1000, info))

	PostTextConsumeQuota(c, info, textImageLogProbeUsage(), nil)

	const expected = 1210
	require.Equal(t, initial-expected, readUserQuota(t, userId))
	logRow := getLastLog(t)
	require.NotNil(t, logRow)
	require.Equal(t, expected, logRow.Quota)

	other := lastLogOther(t)
	require.Equal(t, true, other["image"])
	require.EqualValues(t, 100, other["image_output"])
	require.EqualValues(t, 3, other["image_ratio"])
}
