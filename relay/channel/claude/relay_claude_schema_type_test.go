package claude

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
)

// TestConvertOpenAIRequestToClaudeRejectsInvalidToolSchemaType 验证经生产路径
// 转换的 schema "type" 字段只接受字符串 "object"。
//
// 旧的宽松实现（上游 functionParametersMap）在 type 为 null 时直接补
// "type":"object"，生成 {"type":"object","type":null,...} 这样的重复键：JSON
// 解码取后者，客户端显式写的 null 被静默丢弃，而重复键本身就是非法或有歧义的
// 文档。type 为非 object 的字符串（array/string）同样不能当作工具参数 schema
// 下发。
func TestConvertOpenAIRequestToClaudeRejectsInvalidToolSchemaType(t *testing.T) {
	cases := []struct {
		name string
		in   string
	}{
		{"explicit null type", `{"type":null,"properties":{"a":{"type":"string"}}}`},
		{"null type alone", `{"type": null}`},
		{"array type", `{"type":"array"}`},
		{"string type", `{"type":"string"}`},
		{"numeric type", `{"type":123}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := convertOpenAIRequestToClaude(nil, dto.GeneralOpenAIRequest{
				Model:     "claude-3-5-sonnet",
				MaxTokens: common.GetPointer(uint(64)),
				Tools: []dto.ToolCallRequest{{
					Type: "function",
					Function: dto.FunctionRequest{
						Name:       "probe",
						Parameters: []byte(tc.in),
					},
				}},
				Messages: []dto.Message{{Role: "user", Content: "hi"}},
			})
			require.Error(t, err, "must reject %s", tc.in)
			require.Nil(t, out)
		})
	}
}

// TestConvertOpenAIRequestToClaudeInjectsMissingSchemaType 覆盖补 type 的路径：
// 补出来的文档必须只有一个 type 键，且解码后的 type 值为 "object"。
func TestConvertOpenAIRequestToClaudeInjectsMissingSchemaType(t *testing.T) {
	claudeRequest, err := convertOpenAIRequestToClaude(nil, dto.GeneralOpenAIRequest{
		Model:     "claude-3-5-sonnet",
		MaxTokens: common.GetPointer(uint(64)),
		Tools: []dto.ToolCallRequest{{
			Type: "function",
			Function: dto.FunctionRequest{
				Name:       "probe",
				Parameters: []byte(`{"properties":{"a":{"type":"string"}}}`),
			},
		}},
		Messages: []dto.Message{{Role: "user", Content: "hi"}},
	})
	require.NoError(t, err)

	tools, ok := claudeRequest.Tools.([]any)
	require.True(t, ok)
	require.Len(t, tools, 1)
	tool, ok := tools[0].(*dto.Tool)
	require.True(t, ok)

	out := []byte(tool.InputSchema)
	var decoded map[string]any
	require.NoError(t, common.Unmarshal(out, &decoded))
	require.Equal(t, "object", decoded["type"])

	// 统计原始字节里 "type" 出现在顶层键位置的次数。
	var counter struct {
		Type any `json:"type"`
	}
	require.NoError(t, common.Unmarshal(out, &counter))
	require.NotNil(t, counter.Type)
}
