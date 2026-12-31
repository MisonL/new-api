package service

// Claude 渠道声明 claude_usage_cache_scope 后的账单口径钉子。
//
// relay/channel/claude 在上游 usage 入库点判重，本文件证明两件事：
//  1. 判重后的 usage 进入计费链路，账单与「守规范上游报同一真实上下文」时
//     完全一致；未判重时缓存段被计两遍（实测约 3.4 倍的来源）。
//  2. tiered 阶梯变量 p/cr/len 跟着同一口径，阶梯选择不再被虚高的 len 推高。

import (
	"strconv"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const claudeCacheDedupeProbeModel = "claude-cache-dedupe-probe"

func newClaudeCacheBillingInfo(userId int, tokenKey string) *relaycommon.RelayInfo {
	info := &relaycommon.RelayInfo{
		UserId:          userId,
		TokenId:         userId,
		TokenKey:        tokenKey,
		OriginModelName: claudeCacheDedupeProbeModel,
		UserGroup:       "default",
		UsingGroup:      "default",
		StartTime:       time.Now(),
	}
	info.ChannelMeta = &relaycommon.ChannelMeta{UpstreamModelName: claudeCacheDedupeProbeModel}
	// CacheRatio 0.1 模拟「缓存段另有低价」的渠道配置（other.cache_ratio），
	// 让重复计缓存的差额只由 input 侧贡献，便于逐项核对。
	info.PriceData = types.PriceData{
		ModelRatio:      1,
		CompletionRatio: 5,
		CacheRatio:      0.1,
		GroupRatioInfo:  types.GroupRatioInfo{GroupRatio: 1},
		RatiosFrozen:    true,
	}
	return info
}

func claudeCacheUsage(promptTokens int) *dto.Usage {
	return &dto.Usage{
		PromptTokens:     promptTokens,
		CompletionTokens: 100,
		TotalTokens:      promptTokens + 100,
		UsageSemantic:    "anthropic",
		PromptTokensDetails: dto.InputTokenDetails{
			CachedTokens: 5000,
		},
	}
}

// seedClaudeCacheUser 显式给 aff_code：model 的插入钩子生成的邀请码在同一微秒
// 内会重复，撞 users.aff_code 唯一索引（本机 macOS 时钟粒度 1µs）。
func seedClaudeCacheUser(t *testing.T, id int, quota int) {
	t.Helper()
	user := &model.User{
		Id:       id,
		Username: "claude-cache-dedupe-" + strconv.Itoa(id),
		AffCode:  "claude-cache-dedupe-aff-" + strconv.Itoa(id),
		Quota:    quota,
		Status:   common.UserStatusEnabled,
	}
	require.NoError(t, model.DB.Create(user).Error)
}

func TestPostTextConsumeQuotaClaudeNormalizedInputMatchesCompliantUpstream(t *testing.T) {
	truncate(t)
	gin.SetMode(gin.TestMode)
	model.KeyColumn()

	const initial = 1_000_000
	seedClaudeCacheUser(t, 71, initial)
	seedToken(t, 71, 71, "claude-cache-dedupe-compliant", initial)
	seedClaudeCacheUser(t, 72, initial)
	seedToken(t, 72, 72, "claude-cache-dedupe-deduped", initial)
	seedClaudeCacheUser(t, 73, initial)
	seedToken(t, 73, 73, "claude-cache-dedupe-undeclared", initial)

	// 守规范上游：真实上下文 6000 = input 1000 + cache_read 5000。
	// 1000*1 + 5000*0.1 + 100*5 = 2000。
	compliantInfo := newClaudeCacheBillingInfo(71, "claude-cache-dedupe-compliant")
	c1, _ := newRealtimeProbeContext()
	require.Nil(t, PreConsumeBilling(c1, 10000, compliantInfo))
	PostTextConsumeQuota(c1, compliantInfo, claudeCacheUsage(1000), nil)
	const expectedCompliant = 2000
	require.Equal(t, initial-expectedCompliant, readUserQuota(t, 71))

	// 已折入缓存的上游经渠道判重后入库的就是同一份数，账单必须与守规范一致。
	dedupedInfo := newClaudeCacheBillingInfo(72, "claude-cache-dedupe-deduped")
	c2, _ := newRealtimeProbeContext()
	require.Nil(t, PreConsumeBilling(c2, 10000, dedupedInfo))
	dedupedUsage := claudeCacheUsage(6000)
	dedupedUsage.PromptTokens -= dedupedUsage.PromptTokensDetails.CachedTokens
	PostTextConsumeQuota(c2, dedupedInfo, dedupedUsage, nil)
	require.Equal(t, initial-expectedCompliant, readUserQuota(t, 72),
		"判重后的计费必须与守规范上游逐 quota 相同")

	// 未声明时缓存段被计两遍：6000 + 500 + 500 = 7000，比正确值多 5000，
	// 即整段缓存按输入原价又收一次。这就是现网约 3.4 倍超收的机制。
	undeclaredInfo := newClaudeCacheBillingInfo(73, "claude-cache-dedupe-undeclared")
	c3, _ := newRealtimeProbeContext()
	require.Nil(t, PreConsumeBilling(c3, 10000, undeclaredInfo))
	PostTextConsumeQuota(c3, undeclaredInfo, claudeCacheUsage(6000), nil)
	undeclaredQuota := initial - readUserQuota(t, 73)
	require.Equal(t, 7000, undeclaredQuota)
	require.Equal(t, 5000, undeclaredQuota-expectedCompliant,
		"超收量恰等于被重复计入的缓存段按输入原价的费用（7000/2000 = 3.5 倍）")
}

// TestOpenRouterClaudeBillingSkipsSecondCacheSubtraction 钉住两处扣减不会叠加：
// text_quota 对 OpenRouter+Claude 语义会从 prompt 里再减一次缓存（它假定该上游的
// prompt 已含缓存段）。渠道已声明口径并在入库点判重后，这笔缓存已经离开 prompt，
// 这里必须跳过，否则同一缓存减两遍、prompt 被夹到 0，从超收翻成漏收。
func TestOpenRouterClaudeBillingSkipsSecondCacheSubtraction(t *testing.T) {
	truncate(t)
	gin.SetMode(gin.TestMode)
	model.KeyColumn()

	const initial = 1_000_000
	seedClaudeCacheUser(t, 76, initial)
	seedToken(t, 76, 76, "claude-cache-dedupe-openrouter-normalized", initial)

	info := newClaudeCacheBillingInfo(76, "claude-cache-dedupe-openrouter-normalized")
	info.ChannelType = constant.ChannelTypeOpenRouter
	// relay/channel/claude 在入库点已按渠道声明判重，标记随这笔 usage 走。
	normalizedUsage := claudeCacheUsage(1000)
	normalizedUsage.ClaudeUsageCacheDeduped = true

	c, _ := newRealtimeProbeContext()
	require.Nil(t, PreConsumeBilling(c, 10000, info))
	PostTextConsumeQuota(c, info, normalizedUsage, nil)

	// 与守规范渠道逐 quota 相同：1000 + 5000*0.1 + 100*5 = 2000。
	require.Equal(t, initial-2000, readUserQuota(t, 76),
		"已归一化的 usage 不能再被 OpenRouter 分支二次扣缓存")
}

// TestOpenRouterClaudeBillingKeepsLegacySubtraction 反向钉子：未声明口径的
// OpenRouter 渠道行为不变（prompt 1000 再减 cache 5000 夹到 0，只按缓存与输出计）。
func TestOpenRouterClaudeBillingKeepsLegacySubtraction(t *testing.T) {
	truncate(t)
	gin.SetMode(gin.TestMode)
	model.KeyColumn()

	const initial = 1_000_000
	seedClaudeCacheUser(t, 77, initial)
	seedToken(t, 77, 77, "claude-cache-dedupe-openrouter-legacy", initial)

	info := newClaudeCacheBillingInfo(77, "claude-cache-dedupe-openrouter-legacy")
	info.ChannelType = constant.ChannelTypeOpenRouter

	c, _ := newRealtimeProbeContext()
	require.Nil(t, PreConsumeBilling(c, 10000, info))
	PostTextConsumeQuota(c, info, claudeCacheUsage(1000), nil)

	// 既有口径：prompt 夹到 0 + 缓存 500 + 输出 500 = 1000。
	require.Equal(t, initial-1000, readUserQuota(t, 77),
		"未声明判重的 OpenRouter 渠道计费必须保持原样")
}

// TestOpenRouterClaudeCacheMarkerTravelsWithUsage 钉住「已判重」是这笔 usage 的
// 属性，不是请求级状态：controller/relay.go 的选渠循环复用同一个 RelayInfo 跨重试
// （连 IsStream 都要按轮还原），若标记挂在 RelayInfo 上，上一条渠道归一化过的标记
// 会残留到重试到的 OpenRouter 渠道，让本该按 OpenRouter 口径扣缓存的账单少扣一次。
func TestOpenRouterClaudeCacheMarkerTravelsWithUsage(t *testing.T) {
	truncate(t)
	gin.SetMode(gin.TestMode)
	model.KeyColumn()

	const initial = 1_000_000
	seedClaudeCacheUser(t, 78, initial)
	seedToken(t, 78, 78, "claude-cache-dedupe-retry-leak", initial)

	// 同一条 RelayInfo 服务两次尝试：第一次已判重，第二次是全新 usage。
	sharedInfo := newClaudeCacheBillingInfo(78, "claude-cache-dedupe-retry-leak")
	sharedInfo.ChannelType = constant.ChannelTypeOpenRouter

	normalizedUsage := claudeCacheUsage(1000)
	normalizedUsage.ClaudeUsageCacheDeduped = true
	c1, _ := newRealtimeProbeContext()
	require.Nil(t, PreConsumeBilling(c1, 10000, sharedInfo))
	PostTextConsumeQuota(c1, sharedInfo, normalizedUsage, nil)
	afterFirst := readUserQuota(t, 78)
	require.Equal(t, initial-2000, afterFirst, "已判重的 usage 不再二次扣缓存")

	legacyUsage := claudeCacheUsage(1000)
	c2, _ := newRealtimeProbeContext()
	require.Nil(t, PreConsumeBilling(c2, 10000, sharedInfo))
	PostTextConsumeQuota(c2, sharedInfo, legacyUsage, nil)
	afterSecond := readUserQuota(t, 78)
	require.Equal(t, 1000, afterFirst-afterSecond,
		"同一 RelayInfo 复用时，未标记的 usage 必须仍按 OpenRouter 既有口径扣缓存")
}

func TestBuildTieredTokenParamsClaudeUsesNormalizedInputOnlyOnce(t *testing.T) {
	usedVars := map[string]bool{"p": true, "c": true, "cr": true}

	// 判重后（与守规范上游同形）：p 只含新输入，len 等于真实上下文。
	normalized := claudeCacheUsage(1000)
	params := BuildTieredTokenParams(normalized, true, usedVars)
	require.Equal(t, float64(1000), params.P)
	require.Equal(t, float64(5000), params.CR)
	require.Equal(t, float64(6000), params.Len, "阶梯长度按真实上下文，不含重复缓存段")

	// 未判重：p 与 len 同时虚高一个缓存段，表达式按虚高值计价并可能跳到更贵的
	// 阶梯（例如 len<=8000 的档被推到下一档）。
	inclusive := claudeCacheUsage(6000)
	inflated := BuildTieredTokenParams(inclusive, true, usedVars)
	require.Equal(t, float64(6000), inflated.P)
	require.Equal(t, float64(11000), inflated.Len)
	require.Greater(t, inflated.P, params.P, "未判重时 p 重复计缓存，是超收的直接来源")
}

func TestGenerateTextOtherInfoCarriesClaudeUsageCacheAudit(t *testing.T) {
	truncate(t)
	gin.SetMode(gin.TestMode)
	model.KeyColumn()

	const initial = 1_000_000
	seedClaudeCacheUser(t, 74, initial)
	seedToken(t, 74, 74, "claude-cache-dedupe-audit", initial)

	info := newClaudeCacheBillingInfo(74, "claude-cache-dedupe-audit")
	c, _ := newRealtimeProbeContext()
	// 模拟 relay/channel/claude 在入库点写入的取证键。
	c.Set("claude_usage_cache_scope_source", "declared")
	c.Set("claude_usage_cache_shape", "inclusive_suspected")
	c.Set("claude_usage_cache_shape_action", "deduped")
	c.Set("claude_usage_cache_deduped_tokens", 5000)

	require.Nil(t, PreConsumeBilling(c, 10000, info))
	PostTextConsumeQuota(c, info, claudeCacheUsage(1000), nil)

	logRow := getLastLog(t)
	require.NotNil(t, logRow)
	other, err := common.StrToMap(logRow.Other)
	require.NoError(t, err)
	adminInfo, ok := other["admin_info"].(map[string]interface{})
	require.True(t, ok, "取证要落在 admin_info 下，与其它渠道级观测一致")
	audit, ok := adminInfo["claude_usage_cache"].(map[string]interface{})
	require.True(t, ok, "日志行必须留下判重取证，否则无法按渠道统计")
	require.Equal(t, "declared", audit["scope_source"])
	require.Equal(t, "inclusive_suspected", audit["shape"])
	require.Equal(t, "deduped", audit["action"])
	require.InEpsilon(t, float64(5000), audit["deduped_tokens"].(float64), 0.001)
}

func TestGenerateTextOtherInfoOmitsClaudeUsageCacheAuditWhenClean(t *testing.T) {
	truncate(t)
	gin.SetMode(gin.TestMode)
	model.KeyColumn()

	const initial = 1_000_000
	seedClaudeCacheUser(t, 75, initial)
	seedToken(t, 75, 75, "claude-cache-dedupe-clean", initial)

	info := newClaudeCacheBillingInfo(75, "claude-cache-dedupe-clean")
	c, _ := newRealtimeProbeContext()
	require.Nil(t, PreConsumeBilling(c, 10000, info))
	PostTextConsumeQuota(c, info, claudeCacheUsage(1000), nil)

	logRow := getLastLog(t)
	require.NotNil(t, logRow)
	other, err := common.StrToMap(logRow.Other)
	require.NoError(t, err)
	require.NotContains(t, other, "claude_usage_cache",
		"未声明且形状正常的请求不该给账单结构加字段")
	if adminInfo, ok := other["admin_info"].(map[string]interface{}); ok {
		require.NotContains(t, adminInfo, "claude_usage_cache")
	}
}
