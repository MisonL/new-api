package volcengine

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/stretchr/testify/require"
)

// 思考等级黑名单命中的模型名（含映射后的上游模型名）不得被当作
// -thinking 后缀从 UpstreamModelName 上裁掉。上游同形判定同时查
// OriginModelName 与 UpstreamModelName。
func setVolcengineTestThinkingBlacklist(t *testing.T, entries string) {
	t.Helper()
	previous := model_setting.GetGlobalSettings().ThinkingModelBlacklist
	t.Cleanup(func() {
		raw, err := common.Marshal(previous)
		require.NoError(t, err)
		require.NoError(t, config.GlobalConfig.Update("global", map[string]string{
			"thinking_model_blacklist": string(raw),
		}))
	})
	require.NoError(t, config.GlobalConfig.Update("global", map[string]string{
		"thinking_model_blacklist": entries,
	}))
}

func TestConvertOpenAIRequestKeepsBlacklistedUpstreamThinkingModel(t *testing.T) {
	setVolcengineTestThinkingBlacklist(t, `["deepseek-v3-thinking"]`)

	info := &relaycommon.RelayInfo{
		OriginModelName: "mapped-alias",
		ChannelMeta:     &relaycommon.ChannelMeta{UpstreamModelName: "deepseek-v3-thinking"},
	}
	request := &dto.GeneralOpenAIRequest{Model: "deepseek-v3-thinking"}
	converted, err := (&Adaptor{}).ConvertOpenAIRequest(nil, info, request)
	require.NoError(t, err)
	got := converted.(*dto.GeneralOpenAIRequest)
	require.Equal(t, "deepseek-v3-thinking", info.UpstreamModelName, "黑名单登记的上游模型名不得被裁掉 -thinking 后缀")
	require.Equal(t, "deepseek-v3-thinking", got.Model)
	require.Empty(t, got.THINKING, "保留模型名时不得注入 thinking 启用对象")
}
