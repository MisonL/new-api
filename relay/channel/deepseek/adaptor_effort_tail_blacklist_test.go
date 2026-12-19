package deepseek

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

// 思考等级黑名单（global.thinking_model_blacklist）登记的模型名不得按 DeepSeek
// 等级词表裁后缀：上游 deepSeekThinking 在裁之前先查同一份黑名单，宿主此前
// 没有这层判定——同一个模型名在 DeepSeek 路径上被裁、在 OpenAI 路径上被保留，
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

func deepSeekInfo(model string) *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		OriginModelName: model,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:       constant.ChannelTypeDeepSeek,
			UpstreamModelName: model,
		},
	}
}

func TestApplyDeepSeekV4OpenAIThinkingSuffixKeepsBlacklistedModel(t *testing.T) {
	setThinkingBlacklist(t, `["deepseek-v4-flash-max"]`)

	info := deepSeekInfo("deepseek-v4-flash-max")
	request := &dto.GeneralOpenAIRequest{
		Model:    "deepseek-v4-flash-max",
		Messages: []dto.Message{{Role: "user", Content: "hi"}},
	}

	require.NoError(t, applyDeepSeekV4OpenAIThinkingSuffix(info, request))
	require.Equal(t, "deepseek-v4-flash-max", request.Model, "黑名单登记的模型名不得被裁成基础名")
	require.Nil(t, request.THINKING, "保留后缀时不得注入 thinking")
	require.Equal(t, "", request.ReasoningEffort, "保留后缀时不得注入 reasoning_effort")
	require.Equal(t, "deepseek-v4-flash-max", info.UpstreamModelName, "上游模型名不得被裁")
}

func TestApplyDeepSeekV4ClaudeThinkingSuffixKeepsBlacklistedModel(t *testing.T) {
	setThinkingBlacklist(t, `["deepseek-v4-flash-max"]`)

	info := deepSeekInfo("deepseek-v4-flash-max")
	maxTokens := uint(1024)
	request := &dto.ClaudeRequest{
		Model:     "deepseek-v4-flash-max",
		MaxTokens: &maxTokens,
	}

	require.NoError(t, applyDeepSeekV4ClaudeThinkingSuffix(info, request))
	require.Equal(t, "deepseek-v4-flash-max", request.Model, "黑名单登记的模型名不得被裁成基础名")
	require.Nil(t, request.Thinking, "保留后缀时不得注入 thinking")
	require.Equal(t, "deepseek-v4-flash-max", info.UpstreamModelName, "上游模型名不得被裁")
}

func TestApplyDeepSeekV4ResponsesThinkingSuffixKeepsBlacklistedModel(t *testing.T) {
	setThinkingBlacklist(t, `["deepseek-v4-flash-max"]`)

	info := deepSeekInfo("deepseek-v4-flash-max")
	request := &dto.OpenAIResponsesRequest{
		Model: "deepseek-v4-flash-max",
	}

	applyDeepSeekV4ResponsesThinkingSuffix(info, request)
	require.Equal(t, "deepseek-v4-flash-max", request.Model, "黑名单登记的模型名不得被裁成基础名")
	require.Nil(t, request.Reasoning, "保留后缀时不得注入 reasoning")
	require.Equal(t, "deepseek-v4-flash-max", info.UpstreamModelName, "上游模型名不得被裁")
}

// 未登记进黑名单的模型名仍按 DeepSeek 等级词表裁后缀。
func TestApplyDeepSeekV4OpenAIThinkingSuffixStillTrimsUnlistedModel(t *testing.T) {
	setThinkingBlacklist(t, `["deepseek-v4-flash-max"]`)

	info := deepSeekInfo("deepseek-v4-flash-high")
	request := &dto.GeneralOpenAIRequest{
		Model:    "deepseek-v4-flash-high",
		Messages: []dto.Message{{Role: "user", Content: "hi"}},
	}

	require.NoError(t, applyDeepSeekV4OpenAIThinkingSuffix(info, request))
	require.Equal(t, "deepseek-v4-flash", request.Model)
	require.Equal(t, "high", request.ReasoningEffort)
}
