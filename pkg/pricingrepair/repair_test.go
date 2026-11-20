package pricingrepair

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCalculateQuotaUsesUpdatedRatios(t *testing.T) {
	quota := CalculateQuota(LogSnapshot{
		PromptTokens:     50000,
		CompletionTokens: 38,
		GroupRatio:       1,
	}, ModelPricing{
		ModelRatio:      0.3,
		CompletionRatio: 11.0 / 3.0,
		CacheRatio:      0.5,
	})

	require.Equal(t, int64(15042), quota)
}

func TestCalculateQuotaSupportsCacheTokens(t *testing.T) {
	quota := CalculateQuota(LogSnapshot{
		PromptTokens:     1000,
		CompletionTokens: 100,
		CacheTokens:      400,
		GroupRatio:       1.2,
	}, ModelPricing{
		ModelRatio:      0.28,
		CompletionRatio: 3,
		CacheRatio:      0.5,
	})

	require.Equal(t, int64(370), quota)
}

func TestCalculateQuotaSupportsCacheCreationTokens(t *testing.T) {
	quota := CalculateQuota(LogSnapshot{
		PromptTokens:        1000,
		CompletionTokens:    100,
		CacheCreationTokens: 200,
		GroupRatio:          1,
		GroupRatioSet:       true,
	}, ModelPricing{
		ModelRatio:         1,
		CompletionRatio:    1,
		CacheCreationRatio: 1.25,
	})

	require.Equal(t, int64(1150), quota)
}

func TestCalculateQuotaUsesAnthropicCacheSemantics(t *testing.T) {
	quota := CalculateQuota(LogSnapshot{
		PromptTokens:          1000,
		CompletionTokens:      100,
		CacheTokens:           400,
		CacheCreationTokens:   200,
		CacheCreationTokens5m: 100,
		CacheCreationTokens1h: 50,
		GroupRatio:            1,
		GroupRatioSet:         true,
		UsageSemantic:         "anthropic",
	}, ModelPricing{
		ModelRatio:           1,
		CompletionRatio:      1,
		CacheRatio:           0.1,
		CacheCreationRatio:   1.25,
		CacheCreationRatio5m: 1.25,
		CacheCreationRatio1h: 2,
	})

	require.Equal(t, int64(1428), quota)
}

// 拆分 TTL 与 UsageSemantic=openai（Bedrock Converse / Claude 转 OpenAI 响应）
// 并存时，也要按 5m/1h 各自倍率计价，不能退回单一 5m 倍率少收 1h 差价。
func TestCalculateQuotaPricesSplitCacheCreationUnderOpenAISemantic(t *testing.T) {
	quota := CalculateQuota(LogSnapshot{
		PromptTokens:          1000,
		CompletionTokens:      0,
		CacheTokens:           0,
		CacheCreationTokens:   100,
		CacheCreationTokens5m: 60,
		CacheCreationTokens1h: 40,
		GroupRatio:            1,
		GroupRatioSet:         true,
		UsageSemantic:         "openai",
	}, ModelPricing{
		ModelRatio:           1,
		CompletionRatio:      1,
		CacheCreationRatio:   1.25,
		CacheCreationRatio5m: 1.25,
		CacheCreationRatio1h: 2,
	})

	// 非缓存输入 900 + 5m 60*1.25=75 + 1h 40*2=80 = 1055。
	require.Equal(t, int64(1055), quota)
}

func TestCalculateQuotaHonorsExplicitZeroGroupRatio(t *testing.T) {
	quota := CalculateQuota(LogSnapshot{
		PromptTokens:     1000,
		CompletionTokens: 100,
		GroupRatio:       0,
		GroupRatioSet:    true,
	}, ModelPricing{ModelRatio: 1, CompletionRatio: 1})

	require.Zero(t, quota)
}

func TestCalculateQuotaForZeroUsageReturnsZero(t *testing.T) {
	quota := CalculateQuota(LogSnapshot{}, ModelPricing{
		ModelRatio:      0.28,
		CompletionRatio: 3,
		CacheRatio:      0.5,
	})

	require.Zero(t, quota)
}

func TestHourBucketRoundsDownToHour(t *testing.T) {
	require.Equal(t, int64(7200), HourBucket(7359))
	require.Equal(t, int64(3600), HourBucket(3601))
}
