package toolconv

import (
	"encoding/json"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/require"
)

// Chat 请求的 web_search_options 在生产管线里被 ExtractRequest 摘成
// KindWebSearch 定义（并把 WebSearchOptions 置 nil），所以宿主基线的
// search_context_size → max_uses 映射必须落在 attach 侧才可达
// （LOCAL_PATCHES P-4.39）。这里刻意用 ExtractRequest + AttachRequest 的
// 管线组合，而不是直调 converter。

func TestAttachClaudeRequestMapsChatWebSearchOptions(t *testing.T) {
	cases := []struct {
		name     string
		size     string
		location string
		wantUses any
	}{
		{"low", "low", "", 1},
		{"medium", "medium", "", 5},
		{"high", "high", "", 10},
		{"with user location", "low", `{"approximate":{"city":"Shenzhen","country":"CN"}}`, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request := &dto.GeneralOpenAIRequest{
				Model: "claude-test",
				WebSearchOptions: &dto.WebSearchOptions{
					SearchContextSize: tc.size,
					UserLocation:      json.RawMessage(tc.location),
				},
			}
			_, set, err := ExtractRequest(types.RelayFormatOpenAI, request)
			require.NoError(t, err)

			value, diagnostics, err := AttachRequest(types.RelayFormatClaude, claudeAttachRequest(), set, &convmeta.Options{})
			require.NoError(t, err)
			require.NotContains(t, codeList(diagnostics), "unsupported_search_context_size")

			target, ok := value.(*dto.ClaudeRequest)
			require.True(t, ok)
			tools, ok := target.Tools.([]any)
			require.True(t, ok)
			require.Len(t, tools, 1)
			tool, ok := tools[0].(map[string]any)
			require.True(t, ok)
			require.Equal(t, "web_search_20250305", tool["type"])
			require.Equal(t, tc.wantUses, tool["max_uses"])
			if tc.location != "" {
				location, ok := tool["user_location"].(map[string]any)
				require.True(t, ok)
				require.Equal(t, "approximate", location["type"])
				require.Equal(t, "Shenzhen", location["city"])
				require.Equal(t, "CN", location["country"])
			}
		})
	}
}

func TestAttachClaudeRequestKeepsLossDiagnosticForUnmappedContextSize(t *testing.T) {
	// 词表外的取值不猜测上限，保留上游的损失诊断。
	request := &dto.GeneralOpenAIRequest{
		Model:            "claude-test",
		WebSearchOptions: &dto.WebSearchOptions{SearchContextSize: "huge"},
	}
	_, set, err := ExtractRequest(types.RelayFormatOpenAI, request)
	require.NoError(t, err)
	value, diagnostics, err := AttachRequest(types.RelayFormatClaude, claudeAttachRequest(), set, &convmeta.Options{})
	require.NoError(t, err)
	require.Contains(t, codeList(diagnostics), "unsupported_search_context_size")
	target, ok := value.(*dto.ClaudeRequest)
	require.True(t, ok)
	tools, ok := target.Tools.([]any)
	require.True(t, ok)
	tool, ok := tools[0].(map[string]any)
	require.True(t, ok)
	require.NotContains(t, tool, "max_uses")
}
