package claude

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
)

// decodeChatRequestFromJSON 按生产路径解码请求体：HTTP 层的 common.Unmarshal
// 把 tools[].function.parameters 落成 map[string]any，而不是 RawMessage/[]byte。
// 测试必须用这个形态，才能证明补丁覆盖的是生产输入。
func decodeChatRequestFromJSON(t *testing.T, parameters string) dto.GeneralOpenAIRequest {
	t.Helper()
	body := fmt.Sprintf(`{
		"model": "claude-3-5-sonnet",
		"max_tokens": 64,
		"messages": [{"role": "user", "content": "hi"}],
		"tools": [{"type": "function", "function": {"name": "probe", "parameters": %s}}]
	}`, parameters)
	var request dto.GeneralOpenAIRequest
	require.NoError(t, common.Unmarshal([]byte(body), &request))
	require.Len(t, request.Tools, 1)
	_, isMap := request.Tools[0].Function.Parameters.(map[string]any)
	require.True(t, isMap, "production decode must yield map[string]any, got %T", request.Tools[0].Function.Parameters)
	return request
}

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
			request := decodeChatRequestFromJSON(t, tc.in)
			out, err := convertOpenAIRequestToClaude(nil, request)
			require.Error(t, err, "must reject %s", tc.in)
			require.Nil(t, out)
		})
	}
}

// TestConvertOpenAIRequestToClaudeInjectsMissingSchemaType 覆盖补 type 的路径：
// 补出来的文档必须只有一个 type 键，且解码后的 type 值为 "object"。
func TestConvertOpenAIRequestToClaudeInjectsMissingSchemaType(t *testing.T) {
	request := decodeChatRequestFromJSON(t, `{"properties":{"a":{"type":"string"}}}`)
	claudeRequest, err := convertOpenAIRequestToClaude(nil, request)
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
	require.Equal(t, 1, countTopLevelJSONKey(t, out, "type"), "injected schema must have exactly one top-level type key")
}

// countTopLevelJSONKey 在原始 JSON 字节上统计顶层键出现的次数，能发现
// map 解码看不到的重复键。
func countTopLevelJSONKey(t *testing.T, raw []byte, key string) int {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	token, err := decoder.Token()
	require.NoError(t, err)
	delim, ok := token.(json.Delim)
	require.True(t, ok)
	require.Equal(t, json.Delim('{'), delim)
	count := 0
	depth := 0
	for decoder.More() || depth > 0 {
		token, err := decoder.Token()
		require.NoError(t, err)
		switch value := token.(type) {
		case json.Delim:
			if value == '{' || value == '[' {
				depth++
			} else {
				depth--
			}
		case string:
			if depth == 0 && value == key {
				count++
				var skip json.RawMessage
				require.NoError(t, decoder.Decode(&skip))
			}
		}
	}
	return count
}
