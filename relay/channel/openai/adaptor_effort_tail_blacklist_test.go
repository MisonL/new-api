package openai

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 思考等级黑名单（global.thinking_model_blacklist）登记的模型名，宿主填充器
// 路径已经保留完整模型名；OpenAI 适配器的等级尾缀解析也必须保留，否则同一个
// 模型名在两条路径上仍是两套答案——上游只认完整名字时，适配器裁出的基础名
// 会 404。上游在 chat 与 responses 两个落点都按 ShouldPreserveThinkingSuffix
// 置空 effort。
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

func blacklistedEffortTailInfo(model string) *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		OriginModelName: model,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:       constant.ChannelTypeOpenAI,
			UpstreamModelName: model,
		},
	}
}

func TestConvertOpenAIRequestKeepsBlacklistedEffortTailModel(t *testing.T) {
	setThinkingBlacklist(t, `["gpt-5.1-high"]`)

	info := blacklistedEffortTailInfo("gpt-5.1-high")
	request := &dto.GeneralOpenAIRequest{
		Model:    "gpt-5.1-high",
		Messages: []dto.Message{{Role: "user", Content: "hi"}},
	}

	converted, err := (&Adaptor{}).ConvertOpenAIRequest(nil, info, request)
	require.NoError(t, err)
	got := converted.(*dto.GeneralOpenAIRequest)
	require.Equal(t, "gpt-5.1-high", got.Model, "黑名单登记的模型名不得被裁成基础名")
	require.Equal(t, "", got.ReasoningEffort, "保留后缀时不得注入 reasoning_effort")
	require.Equal(t, "gpt-5.1-high", info.UpstreamModelName, "上游模型名不得被裁")
}

func TestConvertOpenAIResponsesRequestKeepsBlacklistedEffortTailModel(t *testing.T) {
	setThinkingBlacklist(t, `["gpt-5.1-high"]`)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)

	info := blacklistedEffortTailInfo("gpt-5.1-high")
	converted, err := (&Adaptor{}).ConvertOpenAIResponsesRequest(c, info, dto.OpenAIResponsesRequest{
		Model: "gpt-5.1-high",
		Input: common.RawMessage(`[{"role":"user","content":"hi"}]`),
	})
	require.NoError(t, err)
	got := converted.(dto.OpenAIResponsesRequest)
	require.Equal(t, "gpt-5.1-high", got.Model, "黑名单登记的模型名不得被裁成基础名")
	if got.Reasoning != nil {
		require.Equal(t, "", got.Reasoning.Effort, "保留后缀时不得注入 reasoning.effort")
	}
}

// 带命名空间前缀的模型名（openai/gpt-5.1-high）与裸名是同一个模型：黑名单
// 登记了裸名时，填充器路径经 ParseLegacyModelSuffix 拆命名空间后按裸名命中而
// 保留；OpenAI chat 适配器按完整名解析（HasPrefix "openai/…" 以 "o" 开头进入
// 该分支），若只匹配完整名就会把同一个模型裁成 openai/gpt-5.1 并注入
// reasoning_effort=high——两条路径一留一裁。黑名单按「完整名 + 裸名」两形式
// 匹配（与 EffortTailModelIDs 同口径）。
func TestConvertOpenAIRequestKeepsBlacklistedEffortTailModelForNamespacedModel(t *testing.T) {
	setThinkingBlacklist(t, `["gpt-5.1-high"]`)

	info := blacklistedEffortTailInfo("openai/gpt-5.1-high")
	request := &dto.GeneralOpenAIRequest{
		Model:    "openai/gpt-5.1-high",
		Messages: []dto.Message{{Role: "user", Content: "hi"}},
	}

	converted, err := (&Adaptor{}).ConvertOpenAIRequest(nil, info, request)
	require.NoError(t, err)
	got := converted.(*dto.GeneralOpenAIRequest)
	require.Equal(t, "openai/gpt-5.1-high", got.Model,
		"黑名单登记裸名时，带命名空间的同一模型不得被裁成基础名")
	require.Equal(t, "", got.ReasoningEffort,
		"黑名单登记裸名时，带命名空间的同一模型不得注入 reasoning_effort")
	require.Equal(t, "openai/gpt-5.1-high", info.UpstreamModelName)
}

func TestConvertOpenAIResponsesRequestKeepsBlacklistedEffortTailModelForNamespacedModel(t *testing.T) {
	setThinkingBlacklist(t, `["gpt-5.1-high"]`)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)

	info := blacklistedEffortTailInfo("openai/gpt-5.1-high")
	converted, err := (&Adaptor{}).ConvertOpenAIResponsesRequest(c, info, dto.OpenAIResponsesRequest{
		Model: "openai/gpt-5.1-high",
		Input: common.RawMessage(`[{"role":"user","content":"hi"}]`),
	})
	require.NoError(t, err)
	got := converted.(dto.OpenAIResponsesRequest)
	require.Equal(t, "openai/gpt-5.1-high", got.Model,
		"黑名单登记裸名时，带命名空间的同一模型不得被裁成基础名")
	if got.Reasoning != nil {
		require.Equal(t, "", got.Reasoning.Effort,
			"黑名单登记裸名时，带命名空间的同一模型不得注入 reasoning.effort")
	}
	require.Equal(t, "openai/gpt-5.1-high", info.UpstreamModelName)
}

// OpenRouter 的 -thinking 裁剪同样要查黑名单：上游按 OriginModelName ||
// UpstreamModelName 判定，宿主此前只查 OriginModelName——模型映射把别名
// 指到黑名单模型名时，-thinking 后缀仍会被裁掉并注入 reasoning。
func TestConvertOpenAIRequestKeepsBlacklistedOpenRouterThinkingModel(t *testing.T) {
	setThinkingBlacklist(t, `["moonshotai/kimi-k2-thinking"]`)

	info := &relaycommon.RelayInfo{
		OriginModelName: "mapped-alias",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:       constant.ChannelTypeOpenRouter,
			UpstreamModelName: "moonshotai/kimi-k2-thinking",
		},
	}
	request := &dto.GeneralOpenAIRequest{
		Model:    "moonshotai/kimi-k2-thinking",
		Messages: []dto.Message{{Role: "user", Content: "hi"}},
	}
	converted, err := (&Adaptor{}).ConvertOpenAIRequest(nil, info, request)
	require.NoError(t, err)
	got := converted.(*dto.GeneralOpenAIRequest)
	require.Equal(t, "moonshotai/kimi-k2-thinking", got.Model, "黑名单登记的上游模型名不得被裁掉 -thinking 后缀")
	require.Equal(t, "moonshotai/kimi-k2-thinking", info.UpstreamModelName)
}
