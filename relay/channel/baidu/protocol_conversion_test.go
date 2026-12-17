package baidu

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
)

func TestRequestOpenAI2BaiduPreservesLeadingSystemMessages(t *testing.T) {
	converted, err := requestOpenAI2Baidu(dto.GeneralOpenAIRequest{Messages: []dto.Message{
		{Role: "system", Content: "Policy."},
		{Role: "developer", Content: "Tone."},
		{Role: "user", Content: "Hello"},
		{Role: "assistant", Content: "Hi"},
	}})
	require.NoError(t, err)
	require.Equal(t, "Policy.\nTone.", converted.System)
	require.Equal(t, []BaiduMessage{{Role: "user", Content: "Hello"}, {Role: "assistant", Content: "Hi"}}, converted.Messages)
}

func TestRequestOpenAI2BaiduRejectsUnrepresentableContent(t *testing.T) {
	_, err := requestOpenAI2Baidu(dto.GeneralOpenAIRequest{Messages: []dto.Message{{
		Role:    "user",
		Content: common.RawMessage(`[{"type":"input_audio","input_audio":{"data":"AA==","format":"wav"}}]`),
	}}})
	require.Error(t, err)
	require.Contains(t, err.Error(), "input_audio")
}

func TestRequestOpenAI2BaiduRejectsSystemMessageAfterConversation(t *testing.T) {
	_, err := requestOpenAI2Baidu(dto.GeneralOpenAIRequest{Messages: []dto.Message{
		{Role: "user", Content: "Hello"},
		{Role: "system", Content: "Late policy"},
	}})
	require.Error(t, err)
	require.Contains(t, err.Error(), "must precede")
}

func TestConvertClaudeRequestReturnsExplicitUnsupportedError(t *testing.T) {
	_, err := (&Adaptor{}).ConvertClaudeRequest(nil, nil, &dto.ClaudeRequest{})
	require.Error(t, err)
	require.Contains(t, err.Error(), "not supported")
}

// 客户端显式 top_p: 0 必须在发给百度的请求体里保留；标量 + omitempty 会把它
// 当成未设置而丢弃，上游改用默认采样值。
func TestRequestOpenAI2BaiduPreservesExplicitZeroTopP(t *testing.T) {
	zero := 0.0
	converted, err := requestOpenAI2Baidu(dto.GeneralOpenAIRequest{
		Messages: []dto.Message{{Role: "user", Content: "Hi"}},
		TopP:     &zero,
	})
	require.NoError(t, err)
	body, err := common.Marshal(converted)
	require.NoError(t, err)
	require.Contains(t, string(body), `"top_p":0`)

	// 未设置时不得凭空出现 top_p。
	absent, err := requestOpenAI2Baidu(dto.GeneralOpenAIRequest{
		Messages: []dto.Message{{Role: "user", Content: "Hi"}},
	})
	require.NoError(t, err)
	body, err = common.Marshal(absent)
	require.NoError(t, err)
	require.NotContains(t, string(body), `"top_p"`)
}
