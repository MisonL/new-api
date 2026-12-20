package vertex

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/stretchr/testify/require"
)

func setVertexTestThinkingBlacklist(t *testing.T, entries string) {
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

func enableVertexTestThinkingAdapter(t *testing.T) {
	t.Helper()
	settings := model_setting.GetGeminiSettings()
	original := settings.ThinkingAdapterEnabled
	t.Cleanup(func() { settings.ThinkingAdapterEnabled = original })
	settings.ThinkingAdapterEnabled = true
}

// GetRequestURL 的等级后缀裁剪与 gemini 适配器同口径：黑名单命中的模型名
// （含映射后的上游模型名）不得被裁掉后缀。
func TestVertexGetRequestURLKeepsBlacklistedUpstreamModel(t *testing.T) {
	enableVertexTestThinkingAdapter(t)
	setVertexTestThinkingBlacklist(t, `["gemini-2.5-flash-high"]`)

	adaptor := &Adaptor{RequestMode: RequestModeGemini}
	info := &relaycommon.RelayInfo{
		OriginModelName: "mapped-alias",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName:    "gemini-2.5-flash-high",
			ChannelBaseUrl:       "https://us-central1-aiplatform.googleapis.com",
			ApiKey:               "test-key",
			ChannelOtherSettings: dto.ChannelOtherSettings{VertexKeyType: dto.VertexKeyTypeAPIKey},
		},
	}
	_, err := adaptor.GetRequestURL(info)
	require.NoError(t, err)
	require.Equal(t, "gemini-2.5-flash-high", info.UpstreamModelName, "黑名单命中的上游模型名不得被裁掉后缀")

	control := &relaycommon.RelayInfo{
		OriginModelName: "mapped-alias",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName:    "gemini-3-pro-high",
			ChannelBaseUrl:       "https://us-central1-aiplatform.googleapis.com",
			ApiKey:               "test-key",
			ChannelOtherSettings: dto.ChannelOtherSettings{VertexKeyType: dto.VertexKeyTypeAPIKey},
		},
	}
	_, err = adaptor.GetRequestURL(control)
	require.NoError(t, err)
	require.Equal(t, "gemini-3-pro", control.UpstreamModelName)
}
