package claude

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
)

// LOCAL_PATCHES P-4.39：宿主基线把 Chat 的 web_search_options.search_context_size
// 映射成 Claude web_search 工具的 max_uses（low/medium/high → 1/5/10）。该选项在
// 生产管线里先被 toolconv.ExtractRequest 摘出并置空，映射必须落在挂载侧。
func TestConvertOpenAIRequestToClaudeMapsSearchContextSizeToMaxUses(t *testing.T) {
	cases := []struct {
		size string
		want int
	}{
		{"low", 1},
		{"medium", 5},
		{"high", 10},
	}
	for _, tc := range cases {
		t.Run(tc.size, func(t *testing.T) {
			request := dto.GeneralOpenAIRequest{
				Model:            "claude-test",
				Messages:         []dto.Message{{Role: "user", Content: "hi"}},
				WebSearchOptions: &dto.WebSearchOptions{SearchContextSize: tc.size},
			}
			claudeRequest, err := convertOpenAIRequestToClaude(nil, request)
			require.NoError(t, err)
			tools, ok := claudeRequest.Tools.([]any)
			require.True(t, ok)
			require.Len(t, tools, 1)
			encoded, err := common.Marshal(tools[0])
			require.NoError(t, err)
			var tool map[string]any
			require.NoError(t, common.Unmarshal(encoded, &tool))
			require.Equal(t, "web_search_20250305", tool["type"])
			require.EqualValues(t, tc.want, tool["max_uses"])
		})
	}
}

func TestConvertOpenAIRequestToClaudeMapsSearchUserLocation(t *testing.T) {
	request := dto.GeneralOpenAIRequest{
		Model:    "claude-test",
		Messages: []dto.Message{{Role: "user", Content: "hi"}},
		WebSearchOptions: &dto.WebSearchOptions{
			SearchContextSize: "low",
			UserLocation:      []byte(`{"approximate":{"city":"Shenzhen","country":"CN"}}`),
		},
	}
	claudeRequest, err := convertOpenAIRequestToClaude(nil, request)
	require.NoError(t, err)
	tools, ok := claudeRequest.Tools.([]any)
	require.True(t, ok)
	require.Len(t, tools, 1)
	encoded, err := common.Marshal(tools[0])
	require.NoError(t, err)
	var tool map[string]any
	require.NoError(t, common.Unmarshal(encoded, &tool))
	location, ok := tool["user_location"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "approximate", location["type"])
	require.Equal(t, "Shenzhen", location["city"])
	require.Equal(t, "CN", location["country"])
}
