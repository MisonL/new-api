package gemini

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/stretchr/testify/require"
)

// 思考等级黑名单（global.thinking_model_blacklist）登记的模型名是真实模型 ID：
// 填充器已经保留完整模型名、不解析后缀；ThinkingAdaptor 也必须同样跳过，
// 否则同一个名字仍会被当作等级/思考后缀注入 generationConfig.thinkingConfig。
func setGeminiTestThinkingBlacklist(t *testing.T, entries string) {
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

func geminiThinkingAdaptorInfo(model string) *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		OriginModelName: model,
		ChannelMeta:     &relaycommon.ChannelMeta{UpstreamModelName: model},
	}
}

func newGeminiThinkingAdaptorRequest() *dto.GeminiChatRequest {
	return &dto.GeminiChatRequest{
		Contents: []dto.GeminiChatContent{{Role: "user", Parts: []dto.GeminiPart{{Text: "hi"}}}},
	}
}

func TestThinkingAdaptorSkipsBlacklistedEffortSuffixModel(t *testing.T) {
	enableGeminiThinkingAdapter(t)
	setGeminiTestThinkingBlacklist(t, `["gemini-2.5-flash-high"]`)

	request := newGeminiThinkingAdaptorRequest()
	info := geminiThinkingAdaptorInfo("gemini-2.5-flash-high")
	ThinkingAdaptor(request, info)

	require.Nil(t, request.GenerationConfig.ThinkingConfig, "黑名单登记的模型名不得被当作等级后缀注入 thinkingConfig")
	require.Empty(t, info.ReasoningEffort, "黑名单登记的模型名不得推导出思考等级")
}

func TestThinkingAdaptorStillAppliesUnlistedEffortSuffixModel(t *testing.T) {
	enableGeminiThinkingAdapter(t)
	setGeminiTestThinkingBlacklist(t, `["gemini-2.5-flash-high"]`)

	request := newGeminiThinkingAdaptorRequest()
	info := geminiThinkingAdaptorInfo("gemini-3-pro-high")
	ThinkingAdaptor(request, info)

	require.NotNil(t, request.GenerationConfig.ThinkingConfig, "未登记进黑名单的等级后缀仍要注入 thinkingConfig")
	require.Equal(t, "high", request.GenerationConfig.ThinkingConfig.ThinkingLevel)
	require.Equal(t, "high", info.ReasoningEffort)
}

// 钉住守卫的 UpstreamModelName 臂：模型映射把别名指到黑名单模型名时（Origin
// 未登记、Upstream 登记），ThinkingAdaptor 必须跳过；只查 Origin 的实现会在
// 「gemini-2.5-flash-high」上注入 thinkingConfig，与 GetRequestURL 的两臂判定
// 分叉。
func TestThinkingAdaptorSkipsBlacklistedUpstreamModelWithUnlistedOrigin(t *testing.T) {
	enableGeminiThinkingAdapter(t)
	setGeminiTestThinkingBlacklist(t, `["gemini-2.5-flash-high"]`)

	request := newGeminiThinkingAdaptorRequest()
	info := &relaycommon.RelayInfo{
		OriginModelName: "mapped-alias",
		ChannelMeta:     &relaycommon.ChannelMeta{UpstreamModelName: "gemini-2.5-flash-high"},
	}
	ThinkingAdaptor(request, info)

	require.Nil(t, request.GenerationConfig.ThinkingConfig,
		"映射后的上游模型名命中黑名单时不得注入 thinkingConfig")
	require.Empty(t, info.ReasoningEffort)
}

// GetRequestURL 的等级/思考后缀裁剪与 ThinkingAdaptor 同口径：黑名单命中的
// 模型名（含映射后的上游模型名）不得被裁掉后缀。
func TestGenerateContentURLKeepsBlacklistedUpstreamModels(t *testing.T) {
	enableGeminiThinkingAdapter(t)
	setGeminiTestThinkingBlacklist(t, `["gemini-2.5-flash-high"]`)

	info := &relaycommon.RelayInfo{
		OriginModelName: "mapped-alias",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "gemini-2.5-flash-high",
			ChannelBaseUrl:    "https://generativelanguage.googleapis.com",
		},
	}
	_, err := (&Adaptor{}).GetRequestURL(info)
	require.NoError(t, err)
	require.Equal(t, "gemini-2.5-flash-high", info.UpstreamModelName, "黑名单命中的上游模型名不得被裁掉后缀")

	// 对照：未登记进黑名单的同形状后缀仍按等级裁剪。
	control := &relaycommon.RelayInfo{
		OriginModelName: "mapped-alias",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "gemini-3-pro-high",
			ChannelBaseUrl:    "https://generativelanguage.googleapis.com",
		},
	}
	_, err = (&Adaptor{}).GetRequestURL(control)
	require.NoError(t, err)
	require.Equal(t, "gemini-3-pro", control.UpstreamModelName)
}
