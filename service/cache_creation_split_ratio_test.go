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

// 上游回报 5m/1h 缓存写入拆分时，按各自倍率计价：Anthropic 口径（含
// UsageSemantic=anthropic）早已按拆分处理，但 OpenAI 口径（Bedrock Converse
// 写 UsageSemantic=openai；Claude 渠道转 OpenAI 响应时也写 openai）只把整笔
// cache creation 乘 5m 倍率，1h 写入按 5m 价格收，等于少收 1.6 倍差价。
// 这里用真实 PostTextConsumeQuota 钉住拆分倍率：60 个 5m + 40 个 1h。

const cacheCreationSplitProbeModel = "cache-creation-split-probe"

func TestPostTextConsumeQuotaPricesSplitCacheCreationUnderOpenAISemantic(t *testing.T) {
	truncate(t)
	gin.SetMode(gin.TestMode)
	model.KeyColumn()

	const userId = 64
	const initial = 1_000_000
	const tokenKey = "cache-creation-split-key-64"
	seedUser(t, userId, initial)
	seedToken(t, userId, userId, tokenKey, initial)

	info := &relaycommon.RelayInfo{
		UserId:          userId,
		TokenId:         userId,
		TokenKey:        tokenKey,
		OriginModelName: cacheCreationSplitProbeModel,
		UserGroup:       "default",
		UsingGroup:      "default",
		StartTime:       time.Now(),
	}
	info.ChannelMeta = &relaycommon.ChannelMeta{UpstreamModelName: cacheCreationSplitProbeModel}
	info.PriceData = types.PriceData{
		ModelRatio:           1,
		CompletionRatio:      1,
		CacheCreationRatio:   1.25,
		CacheCreation5mRatio: 1.25,
		CacheCreation1hRatio: 2,
		GroupRatioInfo:       types.GroupRatioInfo{GroupRatio: 1},
		RatiosFrozen:         true,
	}

	c, _ := newRealtimeProbeContext()
	require.Nil(t, PreConsumeBilling(c, 1000, info))

	usage := &dto.Usage{
		PromptTokens:     1000,
		CompletionTokens: 0,
		TotalTokens:      1000,
		UsageSemantic:    "openai",
		PromptTokensDetails: dto.InputTokenDetails{
			CachedCreationTokens: 100,
		},
		ClaudeCacheCreation5mTokens: 60,
		ClaudeCacheCreation1hTokens: 40,
	}
	PostTextConsumeQuota(c, info, usage, nil)

	// 非缓存输入 900 + 5m 60*1.25=75 + 1h 40*2=80 = 1055。
	// 旧实现把 100 个写入全按 5m 倍率：900+125=1025。
	const expected = 1055
	require.Equal(t, initial-expected, readUserQuota(t, userId))
	logRow := getLastLog(t)
	require.NotNil(t, logRow)
	require.Equal(t, expected, logRow.Quota)
}
