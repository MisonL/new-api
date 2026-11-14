package dto

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// 启动帧只为 choice 0 复制了工具调用身份；其余 choice 的身份必须留在后续
// 增量帧里。ClearToolCallsAt 的边界语义是"只清指定 choice"。
func TestClearToolCallsAtOnlyClearsTheSelectedChoice(t *testing.T) {
	response := &ChatCompletionsStreamResponse{
		Choices: []ChatCompletionsStreamResponseChoice{
			{Index: 0, Delta: ChatCompletionsStreamResponseChoiceDelta{
				ToolCalls: []ToolCallResponse{{ID: "call_0", Function: FunctionResponse{Name: "a"}}},
			}},
			{Index: 1, Delta: ChatCompletionsStreamResponseChoiceDelta{
				ToolCalls: []ToolCallResponse{{ID: "call_1", Function: FunctionResponse{Name: "b"}}},
			}},
		},
	}

	response.ClearToolCallsAt(0)

	require.Empty(t, response.Choices[0].Delta.ToolCalls[0].ID)
	require.Empty(t, response.Choices[0].Delta.ToolCalls[0].Function.Name)
	require.Equal(t, "call_1", response.Choices[1].Delta.ToolCalls[0].ID,
		"未下发过身份的 choice 不能被一并清理")
	require.Equal(t, "b", response.Choices[1].Delta.ToolCalls[0].Function.Name)

	// 越界下标是空操作，不 panic。
	response.ClearToolCallsAt(9)
	response.ClearToolCallsAt(-1)
}
