package claude

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	relayconvert "github.com/QuantumNous/new-api/relaykit/relayconvert"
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
	converted := relayconvert.ResponseClaude2OpenAI(response)
	require.NotNil(t, converted)
	require.Len(t, converted.Choices, 1)
	require.Equal(t, text, converted.Choices[0].Message.Content)
	require.Empty(t, converted.Choices[0].Message.ToolCalls, "server-side web search must not surface as client tool calls")
}

func TestClaudeWebSearchBlocksAreToleratedInStreamConversion(t *testing.T) {
	// D3（§7.1）：本地 WithState 状态机已删除，server_tool_use 块的容忍语义
	// 由 relaykit 的 ClaudeToChatStreamState 承接。
	state := relayconvert.NewClaudeToChatStreamState()
	// server_tool_use 块开始：不应报错，也不应产生客户端 tool call。
	chunk, err := state.ConvertChunk(&dto.ClaudeResponse{
		Type:  "content_block_start",
		Index: common.GetPointer(0),
		ContentBlock: &dto.ClaudeMediaMessage{
			Type: "server_tool_use",
			Id:   "srvtoolu_1",
			Name: "web_search",
		},
	})
	require.NoError(t, err)
	require.Nil(t, chunk, "hosted tool block start must be dropped")

	text := "partial"
	chunk, err = state.ConvertChunk(&dto.ClaudeResponse{
		Type:  "content_block_delta",
		Index: common.GetPointer(2),
		Delta: &dto.ClaudeMediaMessage{Type: "text_delta", Text: &text},
	})
	require.NoError(t, err)
	require.NotNil(t, chunk)
	require.Len(t, chunk.Choices, 1)
	require.NotNil(t, chunk.Choices[0].Delta.Content)
	require.Equal(t, text, *chunk.Choices[0].Delta.Content)
}

// 内容块下标只在同一条流内唯一：服务端工具块的 input_json_delta 不得变成
// 客户端 tool call；客户端自己的工具块照常转换。
func TestClaudeServerToolInputJsonDeltaIsSkippedWithStreamState(t *testing.T) {
	state := relayconvert.NewClaudeToChatStreamState()
	chunk, err := state.ConvertChunk(&dto.ClaudeResponse{
		Type:         "content_block_start",
		Index:        common.GetPointer(0),
		ContentBlock: &dto.ClaudeMediaMessage{Type: "server_tool_use", Id: "srvtoolu_1", Name: "web_search"},
	})
	require.NoError(t, err)
	require.Nil(t, chunk)

	partial := `{"query":"tokyo"}`
	chunk, err = state.ConvertChunk(&dto.ClaudeResponse{
		Type:  "content_block_delta",
		Index: common.GetPointer(0),
		Delta: &dto.ClaudeMediaMessage{Type: "input_json_delta", PartialJson: &partial},
	})
	require.NoError(t, err)
	require.Nil(t, chunk, "deltas of a server tool block must not become client tool calls")

	// 客户端自己的工具块（另一个下标）照常转换。
	chunk, err = state.ConvertChunk(&dto.ClaudeResponse{
		Type:         "content_block_start",
		Index:        common.GetPointer(1),
		ContentBlock: &dto.ClaudeMediaMessage{Type: "tool_use", Id: "toolu_2", Name: "get_weather"},
	})
	require.NoError(t, err)
	require.NotNil(t, chunk)
	chunk, err = state.ConvertChunk(&dto.ClaudeResponse{
		Type:  "content_block_delta",
		Index: common.GetPointer(1),
		Delta: &dto.ClaudeMediaMessage{Type: "input_json_delta", PartialJson: &partial},
	})
	require.NoError(t, err)
	require.NotNil(t, chunk)
	require.Len(t, chunk.Choices[0].Delta.ToolCalls, 1)
	// D3-1：relaykit 的 tool index 是 per-stream 稠密空间，服务端工具块不占
	// 位，第一个客户端工具的 index 是 0，不再等于内容块下标 1。
	require.Equal(t, 0, *chunk.Choices[0].Delta.ToolCalls[0].Index)
}
