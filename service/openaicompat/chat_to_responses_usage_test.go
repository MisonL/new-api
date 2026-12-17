package openaicompat

import (
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
)

// The bridged usage must carry output_tokens_details, the spelling a Responses
// client reads. A chat upstream reports those numbers under
// completion_tokens_details, and leaving the Responses field absent made the
// bridged body differ in shape from a native Responses one.
func TestBuildResponsesUsageFromChatFillsOutputTokenDetails(t *testing.T) {
	resp := &dto.OpenAITextResponse{
		Usage: dto.Usage{
			PromptTokens:     10,
			CompletionTokens: 40,
			TotalTokens:      50,
			CompletionTokenDetails: dto.OutputTokenDetails{
				TextTokens:      30,
				ReasoningTokens: 10,
			},
		},
	}

	usage := buildResponsesUsageFromChat(resp)

	require.NotNil(t, usage.OutputTokensDetails)
	require.Equal(t, 30, usage.OutputTokensDetails.TextTokens)
	require.Equal(t, 10, usage.OutputTokensDetails.ReasoningTokens)
	require.NotNil(t, usage.InputTokensDetails)
	require.Equal(t, 10, usage.InputTokens)
	require.Equal(t, 40, usage.OutputTokens)
}

func TestBuildResponsesUsageFromChatKeepsExistingOutputTokenDetails(t *testing.T) {
	existing := &dto.OutputTokenDetails{TextTokens: 7, ReasoningTokens: 3}
	resp := &dto.OpenAITextResponse{
		Usage: dto.Usage{
			PromptTokens:        10,
			CompletionTokens:    40,
			TotalTokens:         50,
			OutputTokensDetails: existing,
			CompletionTokenDetails: dto.OutputTokenDetails{
				TextTokens: 999,
			},
		},
	}

	usage := buildResponsesUsageFromChat(resp)

	require.Same(t, existing, usage.OutputTokensDetails)
	require.Equal(t, 7, usage.OutputTokensDetails.TextTokens)
}

// chat 兼容层按 Responses 拼写回报 usage 时，结算侧读的必然是
// prompt_tokens/completion_tokens 与 prompt_tokens_details。若只补反向
// （prompt → input），这类上游整笔请求会按 0 输入 0 输出计费。
func TestBuildResponsesUsageFromChatMapsInputSpellingBackToPrompt(t *testing.T) {
	resp := &dto.OpenAITextResponse{
		Usage: dto.Usage{
			InputTokens:  1000,
			OutputTokens: 700,
			TotalTokens:  1700,
			InputTokensDetails: &dto.InputTokenDetails{
				CachedTokens: 800,
				AudioTokens:  100,
			},
			OutputTokensDetails: &dto.OutputTokenDetails{
				TextTokens:      700,
				ReasoningTokens: 500,
			},
		},
	}

	usage := buildResponsesUsageFromChat(resp)

	require.Equal(t, 1000, usage.PromptTokens, "input_tokens 拼写必须补到 prompt_tokens")
	require.Equal(t, 700, usage.CompletionTokens, "output_tokens 拼写必须补到 completion_tokens")
	require.Equal(t, 1700, usage.TotalTokens)
	require.Equal(t, 800, usage.PromptTokensDetails.CachedTokens, "缓存命中必须进入结算读取的详情字段")
	require.Equal(t, 100, usage.PromptTokensDetails.AudioTokens)
}
