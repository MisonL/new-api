package service

import (
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
)

// TieredResultWrapper wraps billingexpr.TieredResult for use at the service layer.
type TieredResultWrapper = billingexpr.TieredResult

// BuildTieredTokenParams constructs billingexpr.TokenParams from a dto.Usage,
// normalizing P and C so they mean "tokens not separately priced by the
// expression". Sub-categories (cache, image, audio) are only subtracted
// when the expression references them via their own variable.
//
// GPT-format APIs report prompt_tokens / completion_tokens as totals that
// include all sub-categories (cache, image, audio). Claude-format APIs
// report them as text-only. This function normalizes to text-only when
// sub-categories are separately priced.
func BuildTieredTokenParams(usage *dto.Usage, isClaudeUsageSemantic bool, usedVars map[string]bool) billingexpr.TokenParams {
	p := float64(usage.PromptTokens)
	c := float64(usage.CompletionTokens)
	cr := float64(usage.PromptTokensDetails.CachedTokens)
	cc5m := float64(usage.PromptTokensDetails.CachedCreationTokens)
	cc1h := float64(0)

	isClaudeSemantic := usage.UsageSemantic == "anthropic"
	hasCacheCreationSplit := usage.ClaudeCacheCreation1hTokens > 0 || usage.ClaudeCacheCreation5mTokens > 0
	// 拆分只在 Anthropic 语义或表达式真正引用 cc1h 时映射：表达式没有 cc1h
	// 变量时，拆分出的 1h token 没有定价入口，若仍从 p 里扣掉就是漏计。
	// Bedrock Converse 与 Claude 转 OpenAI 响应写的是 openai 语义，但同样
	// 回报了 TTL 拆分，只看语义会让 cc1h 恒 0、1h 价格永不生效。
	if isClaudeSemantic || (hasCacheCreationSplit && usedVars["cc1h"]) {
		// Claude 的 cache_creation_input_tokens 是聚合值，cache_creation 里的
		// 5m/1h 只是拆分；上游不返回 cache_creation 对象时拆分字段为 0，
		// 直接拿 5m 字段当 cc 会把整段缓存写入按 0 计费。cc 的口径是
		// 「5 分钟 TTL / 通用」，因此取聚合值减去 1h 拆分，未归类部分归入 cc；
		// 聚合值缺失（部分代理只回拆分）时退回拆分之和。
		cc1h = float64(usage.ClaudeCacheCreation1hTokens)
		aggregate := float64(usage.PromptTokensDetails.CachedCreationTokens)
		if aggregate <= 0 {
			aggregate = float64(usage.ClaudeCacheCreation5mTokens) + cc1h
		}
		cc5m = aggregate - cc1h
		if cc5m < 0 {
			cc5m = 0
		}
	}

	img := float64(usage.PromptTokensDetails.ImageTokens)
	ai := float64(usage.PromptTokensDetails.AudioTokens)
	imgO := float64(usage.CompletionTokenDetails.ImageTokens)
	ao := float64(usage.CompletionTokenDetails.AudioTokens)

	// 上游返回的用法必须是有限非负值。负的 prompt_tokens 会让 len 变成负数，
	// 从而匹配到更便宜的阶梯（例如 len <= N 的小上下文价），而 p 在下文被夹到
	// 0，整次请求就按零输入计费。在进入任何阶梯判断前统一夹到 0。
	p = max(p, 0)
	c = max(c, 0)
	cr = max(cr, 0)
	cc5m = max(cc5m, 0)
	cc1h = max(cc1h, 0)
	img = max(img, 0)
	ai = max(ai, 0)
	imgO = max(imgO, 0)
	ao = max(ao, 0)

	// len = total input context length for tier condition evaluation.
	// Non-Claude: prompt_tokens already includes everything.
	// Claude: input_tokens is text-only, so add cache read + cache creation.
	inputLen := p
	if isClaudeUsageSemantic {
		inputLen = p + cr + cc5m + cc1h
	}

	if !isClaudeUsageSemantic {
		if usedVars["cr"] {
			p -= cr
		}
		if usedVars["cc"] {
			p -= cc5m
		}
		if usedVars["cc1h"] {
			p -= cc1h
		}
		if usedVars["img"] {
			p -= img
		}
		if usedVars["ai"] {
			p -= ai
		}
		if usedVars["img_o"] {
			c -= imgO
		}
		if usedVars["ao"] {
			c -= ao
		}
	}

	if p < 0 {
		p = 0
	}
	if c < 0 {
		c = 0
	}

	return billingexpr.TokenParams{
		P:    p,
		C:    c,
		Len:  inputLen,
		CR:   cr,
		CC:   cc5m,
		CC1h: cc1h,
		Img:  img,
		ImgO: imgO,
		AI:   ai,
		AO:   ao,
	}
}

// buildTieredTokenParamsFromRealtime maps a RealtimeUsage into the same
// TokenParams contract BuildTieredTokenParams applies to dto.Usage. Realtime
// upstreams report input_tokens/output_tokens as totals that include cached,
// audio, and image tokens, so P and C must be normalized to text-only when the
// expression prices those sub-categories separately. Without this mapping the
// tiered expression sees AI/AO/CR as zero and bills audio tokens at the text
// rate.
func buildTieredTokenParamsFromRealtime(usage *dto.RealtimeUsage, usedVars map[string]bool) billingexpr.TokenParams {
	usageDto := &dto.Usage{
		PromptTokens:     usage.InputTokens,
		CompletionTokens: usage.OutputTokens,
		PromptTokensDetails: dto.InputTokenDetails{
			CachedTokens:         usage.InputTokenDetails.CachedTokens,
			CachedCreationTokens: usage.InputTokenDetails.CachedCreationTokens,
			ImageTokens:          usage.InputTokenDetails.ImageTokens,
			AudioTokens:          usage.InputTokenDetails.AudioTokens,
		},
		CompletionTokenDetails: dto.OutputTokenDetails{
			ImageTokens: usage.OutputTokenDetails.ImageTokens,
			AudioTokens: usage.OutputTokenDetails.AudioTokens,
		},
	}
	return BuildTieredTokenParams(usageDto, false, usedVars)
}

// TryTieredSettle checks if the request uses tiered_expr billing and, if so,
// computes the actual quota using the frozen BillingSnapshot. Returns:
//   - ok=true, quota, result  when tiered billing applies
//   - ok=false, 0, nil        when it doesn't (caller should fall through to existing logic)
func TryTieredSettle(relayInfo *relaycommon.RelayInfo, params billingexpr.TokenParams) (ok bool, quota int, result *billingexpr.TieredResult) {
	snap := relayInfo.TieredBillingSnapshot
	if snap == nil || snap.BillingMode != "tiered_expr" {
		return false, 0, nil
	}

	requestInput := billingexpr.RequestInput{}
	if relayInfo.BillingRequestInput != nil {
		requestInput = *relayInfo.BillingRequestInput
	}

	tr, err := billingexpr.ComputeTieredQuotaWithRequest(snap, params, requestInput)
	if err != nil {
		// The frozen expression failed to evaluate or produced a value the quota
		// column cannot represent. Billing the pre-consumed estimate is the
		// deliberate choice: the request already ran, so failing it here would
		// hand the caller a free request, and charging the clamped maximum
		// would not represent the configured price either. TestTryTieredSettle-
		// FallsBackToFrozenPreConsumeOnExprError pins this.
		quota = relayInfo.FinalPreConsumedQuota
		if quota <= 0 {
			quota = snap.EstimatedQuotaAfterGroup
		}
		return true, quota, nil
	}

	return true, tr.ActualQuotaAfterGroup, &tr
}
