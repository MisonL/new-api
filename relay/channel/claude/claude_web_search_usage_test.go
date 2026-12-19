// 流式 server_tool_use.web_search_requests 计数：非流式在
// HandleClaudeResponseData 里写入，流式两条格式分支（Claude 透传、OpenAI
// 转换）与 AWS Bedrock 都走 HandleStreamResponseData，必须同样写入
// context key，否则流式请求的 web search 工具费整笔漏记。
package claude

import (
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func newClaudeWebSearchStreamContext(relayFormat types.RelayFormat) (*gin.Context, *relaycommon.RelayInfo, *ClaudeResponseInfo) {
	c, info, claudeInfo := newClaudeErrorFrameInfo()
	info.RelayFormat = relayFormat
	return c, info, claudeInfo
}

func TestHandleStreamResponseDataWritesWebSearchRequestsFromMessageDelta(t *testing.T) {
	for _, relayFormat := range []types.RelayFormat{types.RelayFormatClaude, types.RelayFormatOpenAI} {
		c, info, claudeInfo := newClaudeWebSearchStreamContext(relayFormat)

		data := `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":10,"server_tool_use":{"web_search_requests":2}}}`
		apiErr := HandleStreamResponseData(c, info, claudeInfo, data)
		require.Nil(t, apiErr)
		require.Equal(t, 2, c.GetInt("claude_web_search_requests"),
			"格式 %d 的 message_delta usage 必须写入 web_search_requests", relayFormat)
	}
}

func TestHandleStreamResponseDataWritesWebSearchRequestsFromMessageStart(t *testing.T) {
	c, info, claudeInfo := newClaudeWebSearchStreamContext(types.RelayFormatClaude)

	data := `{"type":"message_start","message":{"id":"msg_1","model":"claude-sonnet-4-5","usage":{"input_tokens":3,"output_tokens":1,"server_tool_use":{"web_search_requests":1}}}}`
	apiErr := HandleStreamResponseData(c, info, claudeInfo, data)
	require.Nil(t, apiErr)
	require.Equal(t, 1, c.GetInt("claude_web_search_requests"))
}

// 同一响应多个事件都带计数时取较大值，不累加（与非流式「只取最新」口径一致）。
func TestHandleStreamResponseDataWebSearchRequestsDoesNotAccumulate(t *testing.T) {
	c, info, claudeInfo := newClaudeWebSearchStreamContext(types.RelayFormatClaude)

	start := `{"type":"message_start","message":{"id":"msg_1","model":"claude-sonnet-4-5","usage":{"server_tool_use":{"web_search_requests":1}}}}`
	delta := `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2,"server_tool_use":{"web_search_requests":2}}}`
	require.Nil(t, HandleStreamResponseData(c, info, claudeInfo, start))
	require.Nil(t, HandleStreamResponseData(c, info, claudeInfo, delta))
	require.Equal(t, 2, c.GetInt("claude_web_search_requests"),
		"多事件计数取较大值而不是累加")
}

// 没有该字段的事件不得写入计数（避免把 0 当成已计费）。
func TestHandleStreamResponseDataWithoutWebSearchRequestsLeavesCountUnset(t *testing.T) {
	c, info, claudeInfo := newClaudeWebSearchStreamContext(types.RelayFormatClaude)

	data := `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":10}}`
	require.Nil(t, HandleStreamResponseData(c, info, claudeInfo, data))
	require.Zero(t, c.GetInt("claude_web_search_requests"))
}
