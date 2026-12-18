package service

import (
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
)

// 第 16 项（12.20.1）：buildClaudeUsageFromOpenAIUsage 已随 C1 收敛进
// relaykit（sharedclaude.UsageFromOpenAI），缓存扣减与 5m/1h 拆分语义改由
// 非 streaming facade 的输出钉住。
func TestBuildClaudeUsageFromOpenAIUsageExcludesCachedTokens(t *testing.T) {
	t.Run("subtracts cache read", func(t *testing.T) {
		resp := &dto.OpenAITextResponse{
			Model: "claude-test",
			Choices: []dto.OpenAITextResponseChoice{{
				Message:      dto.Message{Role: "assistant", Content: "answer"},
				FinishReason: "stop",
			}},
			Usage: dto.Usage{
				PromptTokens:     123106,
				CompletionTokens: 53,
				PromptTokensDetails: dto.InputTokenDetails{
					CachedTokens: 121984,
				},
			},
		}
		usage := ResponseOpenAI2Claude(resp, &relaycommon.RelayInfo{}).Usage
		require.NotNil(t, usage)
		require.Equal(t, 1122, usage.InputTokens)
		require.Equal(t, 121984, usage.CacheReadInputTokens)
		require.Equal(t, 0, usage.CacheCreationInputTokens)
		require.Equal(t, 53, usage.OutputTokens)
	})

	t.Run("subtracts cache creation too", func(t *testing.T) {
		resp := &dto.OpenAITextResponse{
			Model: "claude-test",
			Choices: []dto.OpenAITextResponseChoice{{
				Message:      dto.Message{Role: "assistant", Content: "answer"},
				FinishReason: "stop",
			}},
			Usage: dto.Usage{
				PromptTokens:     1000,
				CompletionTokens: 7,
				PromptTokensDetails: dto.InputTokenDetails{
					CachedTokens:         600,
					CachedCreationTokens: 100,
				},
				ClaudeCacheCreation5mTokens: 40,
				ClaudeCacheCreation1hTokens: 60,
			},
		}
		usage := ResponseOpenAI2Claude(resp, &relaycommon.RelayInfo{}).Usage
		require.NotNil(t, usage)
		require.Equal(t, 300, usage.InputTokens)
		require.Equal(t, 600, usage.CacheReadInputTokens)
		require.Equal(t, 100, usage.CacheCreationInputTokens)
		require.NotNil(t, usage.CacheCreation)
		require.Equal(t, 40, usage.CacheCreation.Ephemeral5mInputTokens)
		require.Equal(t, 60, usage.CacheCreation.Ephemeral1hInputTokens)
	})

	t.Run("clamps negative input to zero", func(t *testing.T) {
		resp := &dto.OpenAITextResponse{
			Model: "claude-test",
			Choices: []dto.OpenAITextResponseChoice{{
				Message:      dto.Message{Role: "assistant", Content: "answer"},
				FinishReason: "stop",
			}},
			Usage: dto.Usage{
				PromptTokens: 50,
				PromptTokensDetails: dto.InputTokenDetails{
					CachedTokens: 60,
				},
			},
		}
		usage := ResponseOpenAI2Claude(resp, &relaycommon.RelayInfo{}).Usage
		require.NotNil(t, usage)
		require.Zero(t, usage.InputTokens)
		require.Equal(t, 60, usage.CacheReadInputTokens)
	})
}

func TestStreamResponseOpenAI2ClaudeMessageStartDoesNotPreCountInput(t *testing.T) {
	info := newClaudeStreamInfo(1)
	info.SetEstimatePromptTokens(100)
	firstText := "hello"
	responses := StreamResponseOpenAI2Claude(&dto.ChatCompletionsStreamResponse{
		Id:    "chatcmpl-test",
		Model: "claude-test",
		Choices: []dto.ChatCompletionsStreamResponseChoice{{
			Delta: dto.ChatCompletionsStreamResponseChoiceDelta{Content: &firstText},
		}},
	}, info)

	var start *dto.ClaudeResponse
	for _, response := range responses {
		if response.Type == "message_start" {
			start = response
			break
		}
	}
	require.NotNil(t, start)
	require.NotNil(t, start.Message)
	require.NotNil(t, start.Message.Usage)
	require.Zero(t, start.Message.Usage.InputTokens,
		"the first frame cannot know cache hits; it must not send the cache-inclusive estimate")

	info.SendResponseCount = 2
	final := StreamResponseOpenAI2Claude(&dto.ChatCompletionsStreamResponse{
		Id:    "chatcmpl-test",
		Model: "claude-test",
		Usage: &dto.Usage{
			PromptTokens:     100,
			CompletionTokens: 5,
			PromptTokensDetails: dto.InputTokenDetails{
				CachedTokens: 80,
			},
		},
	}, info)
	var delta *dto.ClaudeResponse
	for _, response := range final {
		if response.Type == "message_delta" {
			delta = response
			break
		}
	}
	require.NotNil(t, delta)
	require.NotNil(t, delta.Usage)
	require.Equal(t, 20, delta.Usage.InputTokens)
	require.Equal(t, 80, delta.Usage.CacheReadInputTokens)
}

func TestStreamResponseOpenAI2ClaudeUsageUsesAnthropicInputSemantics(t *testing.T) {
	info := newClaudeStreamInfo(1)
	responses := StreamResponseOpenAI2Claude(&dto.ChatCompletionsStreamResponse{
		Id:    "chatcmpl-test",
		Model: "claude-test",
		Usage: &dto.Usage{
			PromptTokens:     123106,
			CompletionTokens: 53,
			TotalTokens:      123159,
			PromptTokensDetails: dto.InputTokenDetails{
				CachedTokens: 121984,
			},
		},
	}, info)

	var delta *dto.ClaudeResponse
	for _, response := range responses {
		if response.Type == "message_delta" {
			delta = response
			break
		}
	}
	require.NotNil(t, delta, "usage-only chunk must emit message_delta")
	require.NotNil(t, delta.Usage)
	require.Equal(t, 1122, delta.Usage.InputTokens)
	require.Equal(t, 121984, delta.Usage.CacheReadInputTokens)
	require.Equal(t, 0, delta.Usage.CacheCreationInputTokens)
	require.Equal(t, 53, delta.Usage.OutputTokens)
}
