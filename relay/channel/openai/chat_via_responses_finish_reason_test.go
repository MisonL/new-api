package openai

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
)

// Responses 上游以 incomplete 结束表示输出被截断（max_output_tokens 或
// content_filter）。若同一响应里已经有 function_call，旧实现直接返回
// tool_calls，截断原因被工具调用遮蔽，客户端会把被截断的结果当成正常工具轮次。
func TestResponsesChatFinishReasonKeepsIncompleteWithToolCall(t *testing.T) {
	incomplete := &dto.OpenAIResponsesResponse{
		Status:            common.RawMessage(`"incomplete"`),
		IncompleteDetails: &dto.IncompleteDetails{Reason: "max_output_tokens"},
	}
	require.Equal(t, "length", responsesChatFinishReason(incomplete, true))

	filtered := &dto.OpenAIResponsesResponse{
		Status:            common.RawMessage(`"incomplete"`),
		IncompleteDetails: &dto.IncompleteDetails{Reason: "content_filter"},
	}
	require.Equal(t, "content_filter", responsesChatFinishReason(filtered, true))

	completed := &dto.OpenAIResponsesResponse{Status: common.RawMessage(`"completed"`)}
	require.Equal(t, "tool_calls", responsesChatFinishReason(completed, true))
	require.Equal(t, "stop", responsesChatFinishReason(completed, false))
	require.Equal(t, "stop", responsesChatFinishReason(nil, false))
}
