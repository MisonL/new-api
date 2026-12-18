package claude

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
)

// TestConvertOpenAIRequestToClaudePreservesToolSchemaPropertyOrder 验证经生产路径
// 转换后 input_schema 保持客户端定义的属性顺序，而非 map 的字典序。工具定义在
// 生产管线里由 toolconv 重新挂载（ExtractRequest/AttachRequest），所以这条用例
// 同时钉住该路径的保序归一化。
func TestConvertOpenAIRequestToClaudePreservesToolSchemaPropertyOrder(t *testing.T) {
	// Given: 客户端按 reasoning → answer → thought 定义的 schema
	rawSchema := []byte(`{
		"type": "object",
		"properties": {
			"reasoning": {"type": "string"},
			"answer": {"type": "string"},
			"thought": {"type": "string"}
		},
		"required": ["reasoning", "answer"]
	}`)

	// When: 走生产入口
	claudeRequest, err := convertOpenAIRequestToClaude(nil, dto.GeneralOpenAIRequest{
		Model:     "claude-3-5-sonnet",
		MaxTokens: common.GetPointer(uint(64)),
		Tools: []dto.ToolCallRequest{{
			Type: "function",
			Function: dto.FunctionRequest{
				Name:       "test-tool",
				Parameters: rawSchema,
			},
		}},
		Messages: []dto.Message{{Role: "user", Content: "hi"}},
	})
	require.NoError(t, err, "convertOpenAIRequestToClaude")

	tools, ok := claudeRequest.Tools.([]any)
	require.True(t, ok)
	require.Len(t, tools, 1)
	tool, ok := tools[0].(*dto.Tool)
	require.True(t, ok)

	// Then: 属性顺序仍保持 reasoning → answer → thought，而不是字典序 answer → reasoning → thought
	str := string(tool.InputSchema)
	reasoningIdx := strings.Index(str, `"reasoning"`)
	answerIdx := strings.Index(str, `"answer"`)
	thoughtIdx := strings.Index(str, `"thought"`)

	require.NotEqual(t, -1, reasoningIdx, "reasoning key must be present")
	require.NotEqual(t, -1, answerIdx, "answer key must be present")
	require.NotEqual(t, -1, thoughtIdx, "thought key must be present")
	require.Less(t, reasoningIdx, answerIdx, "reasoning must appear before answer in marshalled JSON")
	require.Less(t, answerIdx, thoughtIdx, "answer must appear before thought in marshalled JSON")
}
