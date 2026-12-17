package common

import "github.com/QuantumNous/new-api/relaykit/dto"

// ObservedUsageOrNil 只把真正累计过用量的 usage 随错误上抛：外层 handler
// 会按已观测 usage 结算，nil 表示没有可结算的观测值（沿用旧行为，整笔退款）。
// 零值 usage 若原样上抛，会让「未产生任何费用」的失败走一次 0 结算，改变
// 重试门禁语义，因此这里收敛为 nil。
func ObservedUsageOrNil(usage *dto.Usage) *dto.Usage {
	if usage == nil {
		return nil
	}
	if usage.TotalTokens > 0 || usage.PromptTokens > 0 || usage.CompletionTokens > 0 {
		return usage
	}
	return nil
}
