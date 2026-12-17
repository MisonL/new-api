package service

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
)

// Claude 历史里带 tool_use 的 assistant 轮次常常完全没有 thinking 块：客户端
// 只在部分轮次保留它，而 DeepSeek 系上游在 thinking 模式下要求所有带
// tool_calls 的 assistant 消息回传 reasoning_content（空串合法，缺失或 null
// 报 400 "The `reasoning_content` in the thinking mode must be passed back to
// the API."）。转换层必须为这种轮次补一个空串字段。
func deepSeekToolCallHistoryRequest(model string) dto.ClaudeRequest {
	return dto.ClaudeRequest{
		Model: model,
		Messages: []dto.ClaudeMessage{
			{Role: "user", Content: "run the tests"},
			{
				Role: "assistant",
				Content: []any{
					map[string]any{"type": "text", "text": "Running the tests now."},
					map[string]any{
						"type": "tool_use",
						"id":   "toolu_echo",
						"name": "Bash",
						"input": map[string]any{
							"command": "go test ./...",
						},
					},
				},
			},
			{
				Role: "user",
				Content: []any{
					map[string]any{
						"type":        "tool_result",
						"tool_use_id": "toolu_echo",
						"content":     "ok",
					},
				},
			},
		},
	}
}

func TestClaudeToOpenAIRequestFillsEmptyReasoningForDeepSeekToolCallsWithoutThinking(t *testing.T) {
	openAIRequest, err := ClaudeToOpenAIRequest(deepSeekToolCallHistoryRequest("deepseek-v4.1-flash"), &relaycommon.RelayInfo{
		OriginModelName: "deepseek-v4.1-flash",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: constant.ChannelTypeOpenAI,
		},
	})
	require.NoError(t, err)
	require.Len(t, openAIRequest.Messages, 3)

	assistant := openAIRequest.Messages[1]
	require.NotNil(t, assistant.ReasoningContent,
		"带 tool_calls 且无 thinking 块的 assistant 轮次必须补 reasoning_content")
	require.Empty(t, *assistant.ReasoningContent)

	body, err := common.Marshal(openAIRequest)
	require.NoError(t, err)
	require.Contains(t, string(body), `"reasoning_content":""`)
}

// 路由把客户端模型名映射成 DeepSeek 上游模型名时，门控必须看映射后的名字，
// 不能用客户端公共名决定是否补字段。这里 OriginModelName 是 Claude 名，
// 请求体与 UpstreamModelName 已是映射后的 DeepSeek 名。
func TestClaudeToOpenAIRequestFillsReasoningAfterModelMappingToDeepSeek(t *testing.T) {
	openAIRequest, err := ClaudeToOpenAIRequest(deepSeekToolCallHistoryRequest("deepseek-v4.1-flash"), &relaycommon.RelayInfo{
		OriginModelName: "claude-sonnet-4-5-20250929",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:       constant.ChannelTypeOpenAI,
			UpstreamModelName: "deepseek-v4.1-flash",
		},
	})
	require.NoError(t, err)
	require.Len(t, openAIRequest.Messages, 3)

	assistant := openAIRequest.Messages[1]
	require.NotNil(t, assistant.ReasoningContent,
		"映射到 DeepSeek 上游后必须补 reasoning_content，即使客户端模型名不是 DeepSeek")
	require.Empty(t, *assistant.ReasoningContent)
}

// 即使调用方尚未把 Model 重写成映射后的名字，只要 RelayInfo 已带上游模型名，
// 门控也必须命中：补字段的依据是最终发给上游的模型。
func TestClaudeToOpenAIRequestUsesUpstreamModelNameForReasoningFill(t *testing.T) {
	openAIRequest, err := ClaudeToOpenAIRequest(deepSeekToolCallHistoryRequest("claude-sonnet-4-5-20250929"), &relaycommon.RelayInfo{
		OriginModelName: "claude-sonnet-4-5-20250929",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:       constant.ChannelTypeOpenAI,
			UpstreamModelName: "deepseek-v4.1-flash",
		},
	})
	require.NoError(t, err)
	require.Len(t, openAIRequest.Messages, 3)

	assistant := openAIRequest.Messages[1]
	require.NotNil(t, assistant.ReasoningContent)
	require.Empty(t, *assistant.ReasoningContent)
}

// 非 DeepSeek 上游不接受 reasoning_content 语义，补字段属于污染，必须保持原样。
func TestClaudeToOpenAIRequestDoesNotFillReasoningForNonDeepSeekToolCalls(t *testing.T) {
	openAIRequest, err := ClaudeToOpenAIRequest(deepSeekToolCallHistoryRequest("gpt-5.6-luna"), &relaycommon.RelayInfo{
		OriginModelName: "gpt-5.6-luna",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: constant.ChannelTypeOpenAI,
		},
	})
	require.NoError(t, err)
	require.Len(t, openAIRequest.Messages, 3)

	assistant := openAIRequest.Messages[1]
	require.Nil(t, assistant.ReasoningContent)

	body, err := common.Marshal(openAIRequest)
	require.NoError(t, err)
	require.NotContains(t, string(body), `"reasoning_content"`)
}

// 客户端声明 thinking.type=disabled 不会改变通用 OpenAI 兼容渠道的上游状态：
// 这个字段在线上没有表示，上游仍在 thinking 模式，缺 reasoning_content 照样
// 400，所以这里仍要补空串。真正向上游传达 disabled 的适配器（SenseNova）在
// 自己的归一化里清掉这个补出来的空字段。
func TestClaudeToOpenAIRequestFillsReasoningForDisabledThinkingOnGenericUpstream(t *testing.T) {
	claudeRequest := deepSeekToolCallHistoryRequest("deepseek-v4.1-flash")
	claudeRequest.Thinking = &dto.Thinking{Type: "disabled"}

	openAIRequest, err := ClaudeToOpenAIRequest(claudeRequest, &relaycommon.RelayInfo{
		OriginModelName: "deepseek-v4.1-flash",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: constant.ChannelTypeOpenAI,
		},
	})
	require.NoError(t, err)
	require.Len(t, openAIRequest.Messages, 3)
	require.NotNil(t, openAIRequest.Messages[1].ReasoningContent,
		"thinking.type=disabled 在通用渠道没有线上语义，仍须补 reasoning_content")
	require.Empty(t, *openAIRequest.Messages[1].ReasoningContent)
}

// 上游只拒绝"带 tool_calls 的 assistant 缺 reasoning_content"（声明 tools 但
// 消息里没有 tool_calls 的纯文本轮是 200），所以纯文本轮不补字段。
func TestClaudeToOpenAIRequestDoesNotFillReasoningForTextOnlyTurns(t *testing.T) {
	claudeRequest := dto.ClaudeRequest{
		Model: "deepseek-v4.1-flash",
		Tools: []any{map[string]any{
			"name":         "Bash",
			"description":  "run shell commands",
			"input_schema": map[string]any{"type": "object"},
		}},
		Messages: []dto.ClaudeMessage{
			{Role: "user", Content: "hello"},
			{
				Role: "assistant",
				Content: []any{
					map[string]any{"type": "text", "text": "hi"},
				},
			},
			{Role: "user", Content: "again"},
		},
	}

	openAIRequest, err := ClaudeToOpenAIRequest(claudeRequest, &relaycommon.RelayInfo{
		OriginModelName: "deepseek-v4.1-flash",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: constant.ChannelTypeOpenAI,
		},
	})
	require.NoError(t, err)
	require.Len(t, openAIRequest.Messages, 3)
	require.Nil(t, openAIRequest.Messages[1].ReasoningContent)
}
