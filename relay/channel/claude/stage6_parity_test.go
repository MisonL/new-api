package claude

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
)

// 阶段 6 评审补丁与采用上游行为在生产入口
// （Adaptor.ConvertOpenAIRequest → service.ConvertRequest → relaykit toolconv）
// 上钉住的 Claude 方向语义。工具与 tool_choice 在生产里先被 ExtractRequest 摘出、
// 再由 AttachRequest 挂载，因此断言必须走这条入口而不是转换器直调。

func TestConvertOpenAIRequestToClaudeMapsToolChoice(t *testing.T) {
	cases := []struct {
		name       string
		toolChoice any
		parallel   *bool
		wantChoice any
		wantAbsent bool
	}{
		{name: "auto", toolChoice: "auto", wantChoice: map[string]any{"type": "auto"}},
		{name: "required", toolChoice: "required", wantChoice: map[string]any{"type": "any"}},
		{name: "none", toolChoice: "none", wantChoice: map[string]any{"type": "none"}},
		{
			name:       "named function",
			toolChoice: map[string]any{"type": "function", "function": map[string]any{"name": "lookup"}},
			wantChoice: map[string]any{"type": "tool", "name": "lookup"},
		},
		{
			name:       "大小写与空白变体按上游宽松解析",
			toolChoice: " ReQuIrEd ",
			wantChoice: map[string]any{"type": "any"},
		},
		{
			name:       "any 作为 required 别名",
			toolChoice: "any",
			wantChoice: map[string]any{"type": "any"},
		},
		{
			name:       "parallel_tool_calls 关闭写入 disable_parallel_tool_use",
			toolChoice: "auto",
			parallel:   common.GetPointer(false),
			wantChoice: map[string]any{"type": "auto", "disable_parallel_tool_use": true},
		},
		{
			name:       "tool_choice none 时并行开关不再叠加",
			toolChoice: "none",
			parallel:   common.GetPointer(false),
			wantChoice: map[string]any{"type": "none"},
		},
		{
			name:       "仅并行开关时按 auto 处理",
			parallel:   common.GetPointer(false),
			wantChoice: map[string]any{"type": "auto", "disable_parallel_tool_use": true},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request := dto.GeneralOpenAIRequest{
				Model:            "claude-test",
				ParallelTooCalls: tc.parallel,
				Tools: []dto.ToolCallRequest{{
					Type:     "function",
					Function: dto.FunctionRequest{Name: "lookup", Parameters: map[string]any{"type": "object"}},
				}},
				Messages: []dto.Message{{Role: "user", Content: "hi"}},
			}
			if tc.toolChoice != nil {
				request.ToolChoice = tc.toolChoice
			}
			got, err := convertOpenAIRequestToClaude(nil, request)
			require.NoError(t, err)
			require.Equal(t, tc.wantChoice, got.ToolChoice)
		})
	}
}

func TestConvertOpenAIRequestToClaudeRejectsOpaqueChatToolChoice(t *testing.T) {
	cases := []struct {
		name       string
		toolChoice any
	}{
		{"unknown string", "sometimes"},
		{"非 function 对象", map[string]any{"type": "allowed_tools", "allowed_tools": []any{"lookup"}}},
		{"缺 type 的函数对象（旧基线接受，新按 fail-closed 拒绝）", map[string]any{"function": map[string]any{"name": "lookup"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request := dto.GeneralOpenAIRequest{
				Model:      "claude-test",
				ToolChoice: tc.toolChoice,
				Tools: []dto.ToolCallRequest{{
					Type:     "function",
					Function: dto.FunctionRequest{Name: "lookup", Parameters: map[string]any{"type": "object"}},
				}},
				Messages: []dto.Message{{Role: "user", Content: "hi"}},
			}
			_, err := convertOpenAIRequestToClaude(nil, request)
			require.Error(t, err)
			require.Contains(t, err.Error(), "tool_choice")
		})
	}
}

func TestConvertOpenAIRequestToClaudeRejectsUnsupportedToolType(t *testing.T) {
	request := dto.GeneralOpenAIRequest{
		Model: "claude-test",
		Tools: []dto.ToolCallRequest{{
			Type:     "custom",
			Function: dto.FunctionRequest{Name: "lookup"},
		}},
		Messages: []dto.Message{{Role: "user", Content: "hi"}},
	}
	_, err := convertOpenAIRequestToClaude(nil, request)
	require.Error(t, err)
	require.Contains(t, err.Error(), `tools[0] has unsupported type "custom" without a native payload`)
}

func TestConvertOpenAIRequestToClaudeRejectsInvalidSearchUserLocation(t *testing.T) {
	request := dto.GeneralOpenAIRequest{
		Model: "claude-test",
		WebSearchOptions: &dto.WebSearchOptions{
			SearchContextSize: "low",
			UserLocation:      []byte(`"Shenzhen"`),
		},
		Messages: []dto.Message{{Role: "user", Content: "hi"}},
	}
	_, err := convertOpenAIRequestToClaude(nil, request)
	require.Error(t, err)
	require.Contains(t, err.Error(), "invalid web_search_options.user_location")
}

func TestConvertOpenAIRequestToClaudeHostedToolsKeepLossDiagnostics(t *testing.T) {
	request := dto.GeneralOpenAIRequest{
		Model: "claude-test",
		Tools: []dto.ToolCallRequest{{
			Type:     "function",
			Function: dto.FunctionRequest{Name: "codeExecution"},
		}},
		Messages: []dto.Message{{Role: "user", Content: "hi"}},
	}
	// 默认 ToolLossPolicy 为 Allow：宿主托管工具在 Claude 侧没有等价形态时按诊断放行。
	got, err := convertOpenAIRequestToClaude(nil, request)
	require.NoError(t, err)
	require.Nil(t, got.Tools)
}
