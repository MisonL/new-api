package gemini

import (
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// runNativeGeminiThinkingPipeline mirrors GeminiHelper's production order:
// the reasoning suffix filler runs first (it strips the model suffix and
// attaches the intent to RelayInfo), then the gemini adaptor converts the
// request and must render that intent into generationConfig.thinkingConfig.
func runNativeGeminiThinkingPipeline(t *testing.T, model string, maxOutputTokens *uint) (*dto.GeminiChatRequest, *relaycommon.RelayInfo) {
	t.Helper()
	request := &dto.GeminiChatRequest{
		Contents:         []dto.GeminiChatContent{{Role: "user", Parts: []dto.GeminiPart{{Text: "hi"}}}},
		GenerationConfig: dto.GeminiChatGenerationConfig{MaxOutputTokens: maxOutputTokens},
	}
	info := &relaycommon.RelayInfo{
		OriginModelName: model,
		Request:         request,
		ChannelMeta:     &relaycommon.ChannelMeta{UpstreamModelName: model},
	}
	require.NoError(t, helper.ApplyReasoningModelSuffix(nil, info, request))
	converted, err := (&Adaptor{}).ConvertGeminiRequest(nil, info, request)
	require.NoError(t, err)
	return converted.(*dto.GeminiChatRequest), info
}

func enableGeminiThinkingAdapter(t *testing.T) {
	t.Helper()
	settings := model_setting.GetGeminiSettings()
	original := settings.ThinkingAdapterEnabled
	t.Cleanup(func() { settings.ThinkingAdapterEnabled = original })
	settings.ThinkingAdapterEnabled = true
}

func TestConvertGeminiRequestRendersThinkingSuffixWithMaxOutputBudget(t *testing.T) {
	enableGeminiThinkingAdapter(t)
	maxTokens := uint(1000)

	request, info := runNativeGeminiThinkingPipeline(t, "gemini-2.5-flash-thinking", &maxTokens)

	require.NotNil(t, info.ReasoningConversion)
	assert.Equal(t, "gemini-2.5-flash", info.UpstreamModelName)
	require.NotNil(t, request.GenerationConfig.ThinkingConfig, "thinking suffix must render generationConfig.thinkingConfig")
	require.NotNil(t, request.GenerationConfig.ThinkingConfig.ThinkingBudget)
	assert.Equal(t, 600, *request.GenerationConfig.ThinkingConfig.ThinkingBudget)
	require.NotNil(t, request.GenerationConfig.ThinkingConfig.IncludeThoughts)
	assert.True(t, *request.GenerationConfig.ThinkingConfig.IncludeThoughts)
}

func TestConvertGeminiRequestRendersExplicitThinkingBudgetSuffix(t *testing.T) {
	enableGeminiThinkingAdapter(t)

	request, _ := runNativeGeminiThinkingPipeline(t, "gemini-2.5-flash-thinking-2000", nil)

	require.NotNil(t, request.GenerationConfig.ThinkingConfig)
	require.NotNil(t, request.GenerationConfig.ThinkingConfig.ThinkingBudget)
	assert.Equal(t, 2000, *request.GenerationConfig.ThinkingConfig.ThinkingBudget)
	require.NotNil(t, request.GenerationConfig.ThinkingConfig.IncludeThoughts)
	assert.True(t, *request.GenerationConfig.ThinkingConfig.IncludeThoughts)
}

func TestConvertGeminiRequestRendersNoThinkingSuffix(t *testing.T) {
	enableGeminiThinkingAdapter(t)

	request, _ := runNativeGeminiThinkingPipeline(t, "gemini-2.5-flash-nothinking", nil)

	require.NotNil(t, request.GenerationConfig.ThinkingConfig)
	require.NotNil(t, request.GenerationConfig.ThinkingConfig.ThinkingBudget)
	assert.Equal(t, 0, *request.GenerationConfig.ThinkingConfig.ThinkingBudget)
}

func TestConvertGeminiRequestRendersEffortSuffixAsThinkingLevel(t *testing.T) {
	enableGeminiThinkingAdapter(t)

	request, _ := runNativeGeminiThinkingPipeline(t, "gemini-3-pro-high", nil)

	require.NotNil(t, request.GenerationConfig.ThinkingConfig)
	assert.Equal(t, "high", request.GenerationConfig.ThinkingConfig.ThinkingLevel)
	require.NotNil(t, request.GenerationConfig.ThinkingConfig.IncludeThoughts)
	assert.True(t, *request.GenerationConfig.ThinkingConfig.IncludeThoughts)
}

func TestConvertGeminiRequestRendersEffortSuffixWithoutThinkingAdapterFlag(t *testing.T) {
	settings := model_setting.GetGeminiSettings()
	original := settings.ThinkingAdapterEnabled
	t.Cleanup(func() { settings.ThinkingAdapterEnabled = original })
	settings.ThinkingAdapterEnabled = false

	request, info := runNativeGeminiThinkingPipeline(t, "gemini-3-pro-high", nil)

	assert.Equal(t, "gemini-3-pro", info.UpstreamModelName)
	require.NotNil(t, request.GenerationConfig.ThinkingConfig)
	assert.Equal(t, "high", request.GenerationConfig.ThinkingConfig.ThinkingLevel)
}
