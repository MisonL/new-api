package common

import (
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/stretchr/testify/require"
)

// TestChannelType2APITypeCoversEveryRegisteredChannelType pins the mapping for
// every channel type the system knows. A channel type that is neither mapped to
// a relay protocol nor listed as intentionally unregistered would silently fall
// back to the OpenAI protocol on the chat relay path, which is the defect this
// registry now rules out.
func TestChannelType2APITypeCoversEveryRegisteredChannelType(t *testing.T) {
	openAICompatible := []int{
		constant.ChannelTypeOpenAI,
		constant.ChannelTypeAzure,
		constant.ChannelTypeOpenAIMax,
		constant.ChannelTypeOhMyGPT,
		constant.ChannelTypeCustom,
		constant.ChannelTypeAILS,
		constant.ChannelTypeAIProxy,
		constant.ChannelTypeAPI2GPT,
		constant.ChannelTypeAIGC2D,
		constant.ChannelType360,
		constant.ChannelTypeFastGPT,
		constant.ChannelTypeLingYiWanWu,
	}
	expected := map[int]int{
		constant.ChannelTypeAnthropic:      constant.APITypeAnthropic,
		constant.ChannelTypeBaidu:          constant.APITypeBaidu,
		constant.ChannelTypePaLM:           constant.APITypePaLM,
		constant.ChannelTypeZhipu:          constant.APITypeZhipu,
		constant.ChannelTypeAli:            constant.APITypeAli,
		constant.ChannelTypeXunfei:         constant.APITypeXunfei,
		constant.ChannelTypeTencent:        constant.APITypeTencent,
		constant.ChannelTypeGemini:         constant.APITypeGemini,
		constant.ChannelTypeZhipu_v4:       constant.APITypeZhipuV4,
		constant.ChannelTypeOllama:         constant.APITypeOllama,
		constant.ChannelTypePerplexity:     constant.APITypePerplexity,
		constant.ChannelTypeAws:            constant.APITypeAws,
		constant.ChannelTypeCohere:         constant.APITypeCohere,
		constant.ChannelTypeDify:           constant.APITypeDify,
		constant.ChannelTypeJina:           constant.APITypeJina,
		constant.ChannelCloudflare:         constant.APITypeCloudflare,
		constant.ChannelTypeSiliconFlow:    constant.APITypeSiliconFlow,
		constant.ChannelTypeVertexAi:       constant.APITypeVertexAi,
		constant.ChannelTypeMistral:        constant.APITypeMistral,
		constant.ChannelTypeDeepSeek:       constant.APITypeDeepSeek,
		constant.ChannelTypeMokaAI:         constant.APITypeMokaAI,
		constant.ChannelTypeVolcEngine:     constant.APITypeVolcEngine,
		constant.ChannelTypeBaiduV2:        constant.APITypeBaiduV2,
		constant.ChannelTypeOpenRouter:     constant.APITypeOpenRouter,
		constant.ChannelTypeXinference:     constant.APITypeXinference,
		constant.ChannelTypeXai:            constant.APITypeXai,
		constant.ChannelTypeCoze:           constant.APITypeCoze,
		constant.ChannelTypeJimeng:         constant.APITypeJimeng,
		constant.ChannelTypeMoonshot:       constant.APITypeMoonshot,
		constant.ChannelTypeSubmodel:       constant.APITypeSubmodel,
		constant.ChannelTypeMiniMax:        constant.APITypeMiniMax,
		constant.ChannelTypeReplicate:      constant.APITypeReplicate,
		constant.ChannelTypeCodex:          constant.APITypeCodex,
		constant.ChannelTypeAgnes:          constant.APITypeAgnes,
	}
	for _, channelType := range openAICompatible {
		expected[channelType] = constant.APITypeOpenAI
	}
	// Task and Midjourney platforms are valid channel types with no chat relay
	// protocol: they are dispatched through GetTaskAdaptor or the Midjourney
	// proxy. AIProxyLibrary likewise has no adaptor any more (the aiproxy
	// package was removed; even controller/model.go skips it explicitly).
	// All must report ok=false rather than being treated as OpenAI.
	unregistered := map[int]bool{
		constant.ChannelTypeUnknown:        true,
		constant.ChannelTypeAIProxyLibrary: true,
		constant.ChannelTypeMidjourney:     true,
		constant.ChannelTypeMidjourneyPlus: true,
		constant.ChannelTypeSunoAPI:        true,
		constant.ChannelTypeKling:          true,
		constant.ChannelTypeVidu:           true,
		constant.ChannelTypeDoubaoVideo:    true,
		constant.ChannelTypeSora:           true,
	}

	require.Len(t, constant.ChannelTypeNames, 55, "update this table when a channel type is added")
	require.Len(t, expected, 46)

	for channelType := range constant.ChannelTypeNames {
		want, mapped := expected[channelType]
		got, ok := ChannelType2APIType(channelType)
		if mapped {
			require.True(t, ok, "channel type %d (%s) must map to an API type", channelType, constant.GetChannelTypeName(channelType))
			require.Equal(t, want, got, "channel type %d (%s)", channelType, constant.GetChannelTypeName(channelType))
			continue
		}
		require.True(t, unregistered[channelType], "channel type %d (%s) is neither mapped nor explicitly unregistered", channelType, constant.GetChannelTypeName(channelType))
		require.False(t, ok, "channel type %d (%s) has no chat relay protocol", channelType, constant.GetChannelTypeName(channelType))
		require.Equal(t, -1, got)
	}
}

// TestChannelType2APITypeUnknownValuesNeverFallBackToOpenAI pins the
// fail-closed contract: an unmapped value must not borrow the OpenAI protocol.
func TestChannelType2APITypeUnknownValuesNeverFallBackToOpenAI(t *testing.T) {
	for _, channelType := range []int{-1, 28, 29, 30, 32, constant.ChannelTypeDummy, 99, 1000} {
		apiType, ok := ChannelType2APIType(channelType)
		require.False(t, ok, "channel type %d must not be accepted", channelType)
		require.Equal(t, -1, apiType, "channel type %d must not map to a usable API type", channelType)
		require.NotEqual(t, constant.APITypeOpenAI, apiType)
	}
}
