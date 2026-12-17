package openaicompat

import (
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
)

// 上游可能同时携带两种拼写：chat 拼写的 prompt_tokens_details 只报了
// cached_tokens，Responses 拼写的 input_tokens_details 才有 image/audio。
// 旧实现用「cached_tokens 是否为 0」作为整个对象的缺失判据，一旦 chat 拼写
// 有任何一个字段，其余字段就不再从 Responses 拼写补齐；结算侧读的是
// PromptTokensDetails，被丢掉的图像/音频 token 会按文本全价计费。
func TestBuildResponsesUsageFromChatFillsMissingDetailFieldsIndividually(t *testing.T) {
	resp := &dto.OpenAITextResponse{
		Usage: dto.Usage{
			PromptTokens:     1000,
			CompletionTokens: 100,
			TotalTokens:      1100,
			PromptTokensDetails: dto.InputTokenDetails{
				CachedTokens: 800,
			},
			InputTokensDetails: &dto.InputTokenDetails{
				CachedTokens: 800,
				ImageTokens:  100,
				AudioTokens:  50,
			},
		},
	}

	usage := buildResponsesUsageFromChat(resp)

	require.Equal(t, 800, usage.PromptTokensDetails.CachedTokens)
	require.Equal(t, 100, usage.PromptTokensDetails.ImageTokens,
		"chat 拼写缺 image_tokens 时必须从 input_tokens_details 补齐")
	require.Equal(t, 50, usage.PromptTokensDetails.AudioTokens,
		"chat 拼写缺 audio_tokens 时必须从 input_tokens_details 补齐")
}

// chat 拼写完整时不得被 Responses 拼写覆盖（同一份数据、两种写法并存时以
// 结算侧的规范字段为准）。
func TestBuildResponsesUsageFromChatKeepsCompleteChatDetails(t *testing.T) {
	resp := &dto.OpenAITextResponse{
		Usage: dto.Usage{
			PromptTokens:     1000,
			CompletionTokens: 100,
			TotalTokens:      1100,
			PromptTokensDetails: dto.InputTokenDetails{
				CachedTokens: 800,
				ImageTokens:  100,
				AudioTokens:  50,
			},
			InputTokensDetails: &dto.InputTokenDetails{
				CachedTokens: 800,
			},
		},
	}

	usage := buildResponsesUsageFromChat(resp)

	require.Equal(t, 100, usage.PromptTokensDetails.ImageTokens)
	require.Equal(t, 50, usage.PromptTokensDetails.AudioTokens)
}
