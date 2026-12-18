package claude

import (
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
)

// 设计稿 §7.1 的阶段 4 验收项：UsageSemantic=anthropic 时 PromptTokens 已按
// Claude 口径上报（不含缓存读写），UsageFromOpenAI 不得再做扣减。
func TestUsageFromOpenAIDoesNotSubtractCacheForAnthropicSemantic(t *testing.T) {
	converted := UsageFromOpenAI(&dto.Usage{
		PromptTokens:     100,
		CompletionTokens: 20,
		UsageSemantic:    dto.BillingUsageSemanticAnthropic,
		PromptTokensDetails: dto.InputTokenDetails{
			CachedTokens:         40,
			CachedCreationTokens: 10,
		},
	})
	require.NotNil(t, converted)
	require.Equal(t, 100, converted.InputTokens)
	require.Equal(t, 40, converted.CacheReadInputTokens)
	require.Equal(t, 10, converted.CacheCreationInputTokens)
}

// OpenAI 口径的 prompt 总量包含缓存读与缓存写，须扣除后才得到
// Claude input_tokens（与基线 buildClaudeUsageFromOpenAIUsage 一致）。
func TestUsageFromOpenAISubtractsCacheForOpenAISemantic(t *testing.T) {
	converted := UsageFromOpenAI(&dto.Usage{
		PromptTokens:     100,
		CompletionTokens: 20,
		PromptTokensDetails: dto.InputTokenDetails{
			CachedTokens:         40,
			CachedCreationTokens: 10,
		},
	})
	require.NotNil(t, converted)
	require.Equal(t, 50, converted.InputTokens)
}
