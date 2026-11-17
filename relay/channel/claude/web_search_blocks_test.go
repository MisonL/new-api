package claude

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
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
	// server_tool_use 块开始：不应报错，也不应产生客户端 tool call。
	_, err := StreamResponseClaude2OpenAIWithError(&dto.ClaudeResponse{
		Type:  "content_block_start",
		Index: common.GetPointer(0),
		ContentBlock: &dto.ClaudeMediaMessage{
			Type: "server_tool_use",
			Id:   "srvtoolu_1",
			Name: "web_search",
		},
	})
	require.NoError(t, err)

	text := "partial"
	chunk, err := StreamResponseClaude2OpenAIWithError(&dto.ClaudeResponse{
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
