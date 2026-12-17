package service

import (
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
)

// 分档表达式用 cc1h 变量单独定价 1h 缓存写入时，拆分字段必须进入 CC1h 与
// CC。旧实现只在 UsageSemantic=anthropic 时读拆分；Bedrock Converse 与
// Claude 转 OpenAI 响应写的是 openai，1h 写入被整体塞进 cc（5m/通用口径），
// cc1h 恒 0，表达式里的 1h 价格永远不生效。
func TestBuildTieredTokenParamsPricesSplitCacheCreationUnderOpenAISemantic(t *testing.T) {
	usage := &dto.Usage{
		PromptTokens:  1000,
		UsageSemantic: "openai",
		PromptTokensDetails: dto.InputTokenDetails{
			CachedCreationTokens: 100,
		},
		ClaudeCacheCreation5mTokens: 60,
		ClaudeCacheCreation1hTokens: 40,
	}

	params := BuildTieredTokenParams(usage, false, map[string]bool{"cc": true, "cc1h": true})

	require.EqualValues(t, 60, params.CC, "5m/未归类写入进入 cc")
	require.EqualValues(t, 40, params.CC1h, "1h 拆分必须进入 cc1h")
	require.EqualValues(t, 900, params.P, "拆分部分不能再按文本价重复计入 p")
}

// 无拆分时维持旧口径：整笔 cache creation 进 cc，cc1h 为 0。
func TestBuildTieredTokenParamsKeepsAggregateWhenNoSplit(t *testing.T) {
	usage := &dto.Usage{
		PromptTokens:  1000,
		UsageSemantic: "openai",
		PromptTokensDetails: dto.InputTokenDetails{
			CachedCreationTokens: 100,
		},
	}

	params := BuildTieredTokenParams(usage, false, map[string]bool{"cc": true, "cc1h": true})

	require.EqualValues(t, 100, params.CC)
	require.Zero(t, params.CC1h)
	require.EqualValues(t, 900, params.P)
}

// 表达式没有 cc1h 变量时，拆分出的 1h token 没有定价入口，必须整体留在 cc，
// 不能因为拆分存在就从 p 里扣掉而造成漏计。
func TestBuildTieredTokenParamsKeepsAggregateWhenExprHasNoCC1h(t *testing.T) {
	usage := &dto.Usage{
		PromptTokens:  1000,
		UsageSemantic: "openai",
		PromptTokensDetails: dto.InputTokenDetails{
			CachedCreationTokens: 100,
		},
		ClaudeCacheCreation5mTokens: 60,
		ClaudeCacheCreation1hTokens: 40,
	}

	params := BuildTieredTokenParams(usage, false, map[string]bool{"cc": true})

	require.EqualValues(t, 100, params.CC)
	require.Zero(t, params.CC1h)
	require.EqualValues(t, 900, params.P)
}
