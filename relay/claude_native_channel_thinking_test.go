package relay

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// claudeNativeChannelCases lists the channels that accept the native Claude
// Messages protocol but do not route through relay/channel/claude.
func claudeNativeChannelCases() []struct {
	name    string
	apiType int
	model   string
} {
	return []struct {
		name    string
		apiType int
		model   string
	}{
		{name: "aws", apiType: constant.APITypeAws, model: "claude-opus-4-7-high"},
		{name: "vertex", apiType: constant.APITypeVertexAi, model: "claude-opus-4-7-high"},
		{name: "zhipu_4v", apiType: constant.APITypeZhipuV4, model: "claude-opus-4-7-high"},
	}
}

// TestClaudeNativeChannelsRenderSuffixIntentAndDefaultMaxTokens covers the
// production order of ClaudeHelper: the reasoning suffix filler attaches the
// intent to RelayInfo, then the channel adaptor must render that intent and
// supply the default max_tokens every Anthropic-schema upstream requires.
func TestClaudeNativeChannelsRenderSuffixIntentAndDefaultMaxTokens(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, testCase := range claudeNativeChannelCases() {
		t.Run(testCase.name, func(t *testing.T) {
			request := &dto.ClaudeRequest{
				Model: testCase.model,
				Messages: []dto.ClaudeMessage{
					{Role: "user", Content: "hello"},
				},
			}
			info := &relaycommon.RelayInfo{
				OriginModelName: testCase.model,
				Request:         request,
				ChannelMeta: &relaycommon.ChannelMeta{
					UpstreamModelName: testCase.model,
				},
			}
			require.NoError(t, helper.ApplyReasoningModelSuffix(nil, info, request))
			require.NotNil(t, info.ReasoningConversion, "the filler must attach the suffix intent")

			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			adaptor := GetAdaptor(testCase.apiType)
			require.NotNil(t, adaptor)
			_, err := adaptor.ConvertClaudeRequest(c, info, request)
			require.NoError(t, err)

			assert.NotNil(t, request.MaxTokens, "native Claude upstreams require max_tokens")
			require.NotNil(t, request.Thinking, "the suffix intent must render request.thinking")
			assert.Equal(t, "adaptive", request.Thinking.Type)
			assert.Equal(t, "high", gjson.GetBytes(request.OutputConfig, "effort").String())
		})
	}
}

// TestClaudeNativeChannelsInjectDefaultMaxTokensWithoutSuffix keeps the
// schema requirement independent from the reasoning suffix: a request without
// max_tokens still has to carry one when it reaches an Anthropic-schema
// upstream.
func TestClaudeNativeChannelsInjectDefaultMaxTokensWithoutSuffix(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, testCase := range claudeNativeChannelCases() {
		t.Run(testCase.name, func(t *testing.T) {
			request := &dto.ClaudeRequest{
				Model: "claude-opus-4-7",
				Messages: []dto.ClaudeMessage{
					{Role: "user", Content: "hello"},
				},
			}
			info := &relaycommon.RelayInfo{
				OriginModelName: "claude-opus-4-7",
				Request:         request,
				ChannelMeta: &relaycommon.ChannelMeta{
					UpstreamModelName: "claude-opus-4-7",
				},
			}
			require.NoError(t, helper.ApplyReasoningModelSuffix(nil, info, request))

			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			adaptor := GetAdaptor(testCase.apiType)
			require.NotNil(t, adaptor)
			_, err := adaptor.ConvertClaudeRequest(c, info, request)
			require.NoError(t, err)

			require.NotNil(t, request.MaxTokens)
			claudeSettings := model_setting.ClaudeSettingsSnapshot()
			assert.Equal(t, uint(claudeSettings.GetDefaultMaxTokens("claude-opus-4-7")), *request.MaxTokens)
		})
	}
}

// TestAliAnthropicMessagesChannelInjectsDefaultMaxTokens covers DashScope's
// Anthropic-compatible endpoint: it requires max_tokens but serves non-Claude
// models, so only the schema requirement is filled in.
func TestAliAnthropicMessagesChannelInjectsDefaultMaxTokens(t *testing.T) {
	gin.SetMode(gin.TestMode)
	request := &dto.ClaudeRequest{
		Model: "qwen3-max",
		Messages: []dto.ClaudeMessage{
			{Role: "user", Content: "hello"},
		},
	}
	info := &relaycommon.RelayInfo{
		OriginModelName: "qwen3-max",
		Request:         request,
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "qwen3-max",
		},
	}
	require.NoError(t, helper.ApplyReasoningModelSuffix(nil, info, request))

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	adaptor := GetAdaptor(constant.APITypeAli)
	require.NotNil(t, adaptor)
	_, err := adaptor.ConvertClaudeRequest(c, info, request)
	require.NoError(t, err)

	require.NotNil(t, request.MaxTokens)
	claudeSettings := model_setting.ClaudeSettingsSnapshot()
	assert.Equal(t, uint(claudeSettings.GetDefaultMaxTokens("qwen3-max")), *request.MaxTokens)
	assert.Nil(t, request.Thinking, "non-Claude models must not get Claude thinking rules")
}
