package claude

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
)

// 网关在 web_search_options 存在时会自行注入 web_search 工具。上游按该工具
// 返回的 server_tool_use / web_search_tool_result 块必须被容忍，否则客户端
// 带着已生成答案一起收到 502。
func TestClaudeWebSearchBlocksAreToleratedInNonStreamConversion(t *testing.T) {
	text := "Tokyo is rainy today."
	response := &dto.ClaudeResponse{
		Type:       "message",
		Id:         "msg_1",
		Role:       "assistant",
		StopReason: "end_turn",
		Content: []dto.ClaudeMediaMessage{
			{Type: "server_tool_use", Id: "srvtoolu_1", Name: "web_search", Input: map[string]any{"query": "tokyo weather"}},
			{Type: "web_search_tool_result", ToolUseId: "srvtoolu_1", Content: []any{map[string]any{"type": "web_search_result", "url": "https://example.com"}}},
			{Type: "text", Text: &text},
		},
	}
	converted, err := ResponseClaude2OpenAIWithError(response)
	require.NoError(t, err)
	require.NotNil(t, converted)
	require.Len(t, converted.Choices, 1)
	require.Equal(t, text, converted.Choices[0].Message.Content)
	require.Empty(t, converted.Choices[0].Message.ToolCalls, "server-side web search must not surface as client tool calls")
}

func TestClaudeWebSearchBlocksAreToleratedInStreamConversion(t *testing.T) {
	state := &ClaudeResponseInfo{}
	// server_tool_use 块开始：不应报错，也不应产生客户端 tool call。
	_, err := StreamResponseClaude2OpenAIWithState(&dto.ClaudeResponse{
		Type:  "content_block_start",
		Index: common.GetPointer(0),
		ContentBlock: &dto.ClaudeMediaMessage{
			Type: "server_tool_use",
			Id:   "srvtoolu_1",
			Name: "web_search",
		},
	}, state)
	require.NoError(t, err)

	text := "partial"
	chunk, err := StreamResponseClaude2OpenAIWithState(&dto.ClaudeResponse{
		Type:  "content_block_delta",
		Index: common.GetPointer(2),
		Delta: &dto.ClaudeMediaMessage{Type: "text_delta", Text: &text},
	}, state)
	require.NoError(t, err)
	require.NotNil(t, chunk)
	require.Len(t, chunk.Choices, 1)
	require.NotNil(t, chunk.Choices[0].Delta.Content)
	require.Equal(t, text, *chunk.Choices[0].Delta.Content)
}

// 内容块下标只在同一条流内唯一：state 为 nil 时无法识别服务端工具块，
// 会产出没有 id/name 的伪 tool_calls（上游这类帧本身不携带 id/name，
// 调用方先更新信息结构；这里断言带状态时整帧被丢弃）。
func TestClaudeServerToolInputJsonDeltaIsSkippedWithStreamState(t *testing.T) {
	state := &ClaudeResponseInfo{}
	_, err := StreamResponseClaude2OpenAIWithState(&dto.ClaudeResponse{
		Type:         "content_block_start",
		Index:        common.GetPointer(0),
		ContentBlock: &dto.ClaudeMediaMessage{Type: "server_tool_use", Id: "srvtoolu_1", Name: "web_search"},
	}, state)
	require.NoError(t, err)

	partial := `{"query":"tokyo"}`
	chunk, err := StreamResponseClaude2OpenAIWithState(&dto.ClaudeResponse{
		Type:  "content_block_delta",
		Index: common.GetPointer(0),
		Delta: &dto.ClaudeMediaMessage{Type: "input_json_delta", PartialJson: &partial},
	}, state)
	require.NoError(t, err)
	require.Nil(t, chunk, "deltas of a server tool block must not become client tool calls")

	// 客户端自己的工具块（另一个下标）照常转换。
	_, err = StreamResponseClaude2OpenAIWithState(&dto.ClaudeResponse{
		Type:         "content_block_start",
		Index:        common.GetPointer(1),
		ContentBlock: &dto.ClaudeMediaMessage{Type: "tool_use", Id: "toolu_2", Name: "get_weather"},
	}, state)
	require.NoError(t, err)
	chunk, err = StreamResponseClaude2OpenAIWithState(&dto.ClaudeResponse{
		Type:  "content_block_delta",
		Index: common.GetPointer(1),
		Delta: &dto.ClaudeMediaMessage{Type: "input_json_delta", PartialJson: &partial},
	}, state)
	require.NoError(t, err)
	require.NotNil(t, chunk)
	require.Len(t, chunk.Choices[0].Delta.ToolCalls, 1)
	require.Equal(t, 1, *chunk.Choices[0].Delta.ToolCalls[0].Index)
}
