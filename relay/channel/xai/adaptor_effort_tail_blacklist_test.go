package xai

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/stretchr/testify/require"
)

// grok-3-mini 的等级尾缀裁剪必须让位于思考等级黑名单
// （global.thinking_model_blacklist）：上游在裁之前先查同一份黑名单，宿主
// 此前没有这层判定——同一个模型名在 xAI 路径上被裁、在 OpenAI 路径上被保留，
// 上游只认完整名字时裁出的基础名会 404。
func setThinkingBlacklist(t *testing.T, entries string) {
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

func TestConvertOpenAIRequestKeepsBlacklistedGrokEffortTail(t *testing.T) {
	setThinkingBlacklist(t, `["grok-3-mini-high"]`)

	info := &relaycommon.RelayInfo{
		OriginModelName: "grok-3-mini-high",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:       constant.ChannelTypeXai,
			UpstreamModelName: "grok-3-mini-high",
		},
	}
	request := &dto.GeneralOpenAIRequest{
		Model:    "grok-3-mini-high",
		Messages: []dto.Message{{Role: "user", Content: "hi"}},
	}

	converted, err := (&Adaptor{}).ConvertOpenAIRequest(nil, info, request)
	require.NoError(t, err)
	got := converted.(*dto.GeneralOpenAIRequest)
	require.Equal(t, "grok-3-mini-high", got.Model, "黑名单登记的模型名不得被裁成基础名")
	require.Equal(t, "", got.ReasoningEffort, "保留后缀时不得注入 reasoning_effort")
	require.Equal(t, "grok-3-mini-high", info.UpstreamModelName, "上游模型名不得被裁")
}

// 未登记进黑名单的模型名仍按等级尾缀裁剪。
func TestConvertOpenAIRequestStillTrimsUnlistedGrokEffortTail(t *testing.T) {
	setThinkingBlacklist(t, `["grok-3-mini-high"]`)

	info := &relaycommon.RelayInfo{
		OriginModelName: "grok-3-mini-low",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:       constant.ChannelTypeXai,
			UpstreamModelName: "grok-3-mini-low",
		},
	}
	request := &dto.GeneralOpenAIRequest{
		Model:    "grok-3-mini-low",
		Messages: []dto.Message{{Role: "user", Content: "hi"}},
	}

	converted, err := (&Adaptor{}).ConvertOpenAIRequest(nil, info, request)
	require.NoError(t, err)
	got := converted.(*dto.GeneralOpenAIRequest)
	require.Equal(t, "grok-3-mini", got.Model)
	require.Equal(t, "low", got.ReasoningEffort)
}
