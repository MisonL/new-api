package toolconv

import (
	"encoding/json"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/require"
)

// Gemini attach 路径与 Claude 的 P-4.32 同理：生产管线先由
// extractOpenAIChatRequest 把 tools/tool_choice 从 Chat 请求里摘出，
// 再由 attachGeminiRequest 写回。Chat 来源无法表示的 tool_choice 必须让
// 转换失败，而不是只在默认放行的策略下作为诊断被丢掉。

func geminiAttachRequest() *dto.GeminiChatRequest {
	return &dto.GeminiChatRequest{}
}

func TestAttachGeminiRequestRejectsUnknownChatToolChoice(t *testing.T) {
	for _, choice := range []any{"sometimes", map[string]any{"type": "message"}} {
		raw, err := kitutil.Marshal(choice)
		require.NoError(t, err)
		set := Set{
			Source: types.RelayFormatOpenAI,
			Definitions: []Definition{{
				Kind:      KindFunction,
				Execution: ExecutionClient,
				Function:  &Function{Name: "lookup", Parameters: json.RawMessage(`{"type":"object"}`)},
			}},
			Choice: &Choice{Mode: ChoiceOpaque, Raw: raw},
		}
		_, _, err = AttachRequest(types.RelayFormatGemini, geminiAttachRequest(), set, &convmeta.Options{})
		require.Error(t, err)
		require.Contains(t, err.Error(), "tool_choice")
	}
}

func TestAttachGeminiRequestKeepsLossDiagnosticForOtherSources(t *testing.T) {
	set := Set{
		Source:      types.RelayFormatOpenAIResponses,
		Definitions: []Definition{{Kind: KindFunction, Execution: ExecutionClient, Function: &Function{Name: "lookup", Parameters: json.RawMessage(`{"type":"object"}`)}}},
		Choice:      &Choice{Mode: ChoiceOpaque},
	}
	value, diagnostics, err := AttachRequest(types.RelayFormatGemini, geminiAttachRequest(), set, &convmeta.Options{})
	require.NoError(t, err)
	require.NotNil(t, value)
	require.Contains(t, codeList(diagnostics), "unsupported_tool_choice")
}
