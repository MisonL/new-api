package controller

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestParseChannelTestOptionsRuntimeOffDisablesSubOptions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/channel/test/1?runtime_config=false&header_config=true&proxy=true", nil)

	options := parseChannelTestOptions(ctx)

	require.False(t, options.UseRuntimeConfig)
	require.False(t, options.UseHeaderConfig)
	require.False(t, options.UseParamOverride)
	require.False(t, options.UseProxy)
	require.False(t, options.UseModelMapping)
}

func TestOpenAICompatibleUnlimitedBalanceDetection(t *testing.T) {
	require.False(t, isOpenAICompatibleUnlimitedBalance(OpenAISubscriptionResponse{
		HardLimitUSD: openAICompatibleUnlimitedBalanceThreshold - 1,
	}))
	require.True(t, isOpenAICompatibleUnlimitedBalance(OpenAISubscriptionResponse{
		HardLimitUSD: openAICompatibleUnlimitedBalanceThreshold,
	}))
}

func TestBuildOpenAISBBalanceURLEncodesAPIKey(t *testing.T) {
	statusURL, err := buildOpenAISBBalanceURL("key+a&b=c?d/汉字")
	require.NoError(t, err)

	parsed, err := url.Parse(statusURL)
	require.NoError(t, err)
	require.Equal(t, "key+a&b=c?d/汉字", parsed.Query().Get("api_key"))
	require.Equal(t, "https://api.openai-sb.com/sb-api/user/status", parsed.Scheme+"://"+parsed.Host+parsed.Path)
}

func TestParseChannelTestOptionsParsesProtocolAndRequestParams(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/channel/test/1?response_protocol=chat_completions&test_prompt=explain%20compact&max_tokens=64", nil)
	ctx.Request.Header.Set("User-Agent", "Codex/1.0")
	ctx.Request.Header.Set("X-Codex-Beta-Features", "compact-edit")
	ctx.Request.Header.Set("Cookie", "session=secret")
	ctx.Request.Header.Set("New-Api-User", "12")

	options := parseChannelTestOptions(ctx)

	require.Equal(t, channelTestResponseProtocolChatCompletions, options.ResponseProtocol)
	require.Equal(t, "explain compact", options.TestPrompt)
	require.NotNil(t, options.MaxTokens)
	require.Equal(t, uint(64), *options.MaxTokens)
	require.Equal(t, "Codex/1.0", options.SourceHeaders["User-Agent"])
	require.Equal(t, "compact-edit", options.SourceHeaders["X-Codex-Beta-Features"])
	_, hasCookie := options.SourceHeaders["Cookie"]
	require.False(t, hasCookie)
	_, hasUser := options.SourceHeaders["New-Api-User"]
	require.False(t, hasUser)
}

func TestBuildTestRequestAppliesResponsesPromptAndMaxTokens(t *testing.T) {
	maxTokens := uint(64)
	options := defaultChannelTestOptions()
	options.TestPrompt = "explain compact"
	options.MaxTokens = &maxTokens

	request := buildTestRequest("gpt-5.5", string(constant.EndpointTypeOpenAIResponse), nil, false, options)

	responsesReq, ok := request.(*dto.OpenAIResponsesRequest)
	require.True(t, ok)
	require.JSONEq(t, `[{"role":"user","content":"explain compact"}]`, string(responsesReq.Input))
	require.NotNil(t, responsesReq.MaxOutputTokens)
	require.Equal(t, uint(64), *responsesReq.MaxOutputTokens)
}

func TestBuildTestRequestAppliesImageGenerationPrompt(t *testing.T) {
	options := defaultChannelTestOptions()
	options.TestPrompt = "draw a compact robot"

	request := buildTestRequest("gpt-image-2", string(constant.EndpointTypeImageGeneration), nil, false, options)

	imageReq, ok := request.(*dto.ImageRequest)
	require.True(t, ok)
	require.Equal(t, "gpt-image-2", imageReq.Model)
	require.Equal(t, "draw a compact robot", imageReq.Prompt)
	require.Equal(t, "1024x1024", imageReq.Size)
	require.NotNil(t, imageReq.N)
	require.Equal(t, uint(1), *imageReq.N)
}

func TestSettleTestQuotaAppliesCacheReadAndWriteRatios(t *testing.T) {
	usage := &dto.Usage{
		PromptTokens:     1000,
		CompletionTokens: 10,
		PromptTokensDetails: dto.InputTokenDetails{
			CachedTokens:         300,
			CachedCreationTokens: 200,
		},
	}
	priceData := hosttypes.PriceData{
		ModelRatio:         2.5,
		CompletionRatio:    6,
		CacheRatio:         0.1,
		CacheCreationRatio: 1.25,
		GroupRatioInfo: hosttypes.GroupRatioInfo{
			GroupRatio: 1,
		},
	}

	quota, tieredResult := settleTestQuota(&relaycommon.RelayInfo{}, priceData, usage)

	require.Nil(t, tieredResult)
	require.Equal(t, 2100, quota)
}

func TestSettleTestQuotaAppliesAnthropicCacheReadAndWriteRatios(t *testing.T) {
	usage := &dto.Usage{
		PromptTokens:     100,
		CompletionTokens: 10,
		UsageSemantic:    "anthropic",
		PromptTokensDetails: dto.InputTokenDetails{
			CachedTokens:         30,
			CachedCreationTokens: 50,
		},
		ClaudeCacheCreation5mTokens: 10,
		ClaudeCacheCreation1hTokens: 20,
	}
	priceData := hosttypes.PriceData{
		ModelRatio:           2,
		CompletionRatio:      3,
		CacheRatio:           0.1,
		CacheCreationRatio:   1.25,
		CacheCreation5mRatio: 1.25,
		CacheCreation1hRatio: 2,
		GroupRatioInfo: hosttypes.GroupRatioInfo{
			GroupRatio: 1,
		},
	}

	quota, tieredResult := settleTestQuota(&relaycommon.RelayInfo{}, priceData, usage)

	require.Nil(t, tieredResult)
	require.Equal(t, 421, quota)
}

// 渠道测试的预估额度与实际结算同口径：openai 语义带 TTL 拆分时也要按
// 5m/1h 各自倍率，不能整体按 5m 倍率算（Bedrock Converse / Claude 转 OpenAI）。
func TestSettleTestQuotaAppliesSplitCacheCreationUnderOpenAISemantic(t *testing.T) {
	usage := &dto.Usage{
		PromptTokens:     1000,
		CompletionTokens: 0,
		UsageSemantic:    "openai",
		PromptTokensDetails: dto.InputTokenDetails{
			CachedCreationTokens: 100,
		},
		ClaudeCacheCreation5mTokens: 60,
		ClaudeCacheCreation1hTokens: 40,
	}
	priceData := hosttypes.PriceData{
		ModelRatio:           1,
		CompletionRatio:      1,
		CacheCreationRatio:   1.25,
		CacheCreation5mRatio: 1.25,
		CacheCreation1hRatio: 2,
		GroupRatioInfo:       hosttypes.GroupRatioInfo{GroupRatio: 1},
	}

	quota, tieredResult := settleTestQuota(&relaycommon.RelayInfo{}, priceData, usage)

	require.Nil(t, tieredResult)
	// 900 非缓存 + 60*1.25 + 40*2 = 1055。
	require.Equal(t, 1055, quota)
}

func TestBuildTestLogOtherIncludesCacheWriteSnapshot(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	usage := &dto.Usage{
		PromptTokensDetails: dto.InputTokenDetails{
			CachedTokens:         300,
			CachedCreationTokens: 200,
		},
	}
	priceData := hosttypes.PriceData{
		ModelRatio:         2.5,
		CompletionRatio:    6,
		CacheRatio:         0.1,
		CacheCreationRatio: 1.25,
		ModelPrice:         -1,
		GroupRatioInfo: hosttypes.GroupRatioInfo{
			GroupRatio: 1,
		},
	}

	other := buildTestLogOther(ctx, &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{}}, priceData, usage, nil)

	require.Equal(t, 300, other["cache_tokens"])
	require.Equal(t, 0.1, other["cache_ratio"])
	require.Equal(t, 200, other["cache_creation_tokens"])
	require.Equal(t, 1.25, other["cache_creation_ratio"])
	require.Equal(t, 200, other["cache_write_tokens"])
}

func TestApplyChannelTestProtocolStrategyConvertsResponsesCompactToChat(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses/compact", nil)
	maxTokens := uint(64)
	options := defaultChannelTestOptions()
	options.ResponseProtocol = channelTestResponseProtocolChatCompletions
	options.MaxTokens = &maxTokens
	info := &relaycommon.RelayInfo{
		RelayMode:              relayconstant.RelayModeResponsesCompact,
		RequestURLPath:         "/v1/responses/compact",
		RelayFormat:            types.RelayFormatOpenAIResponsesCompaction,
		RequestConversionChain: []types.RelayFormat{types.RelayFormatOpenAIResponsesCompaction},
	}
	request := &dto.OpenAIResponsesCompactionRequest{
		Model: "gpt-5.5-openai-compact",
		Input: json.RawMessage(`[{"role":"user","content":"summarize"}]`),
	}

	converted, err := applyChannelTestProtocolStrategy(ctx, info, request, options)

	require.NoError(t, err)
	chatReq, ok := converted.(*dto.GeneralOpenAIRequest)
	require.True(t, ok)
	require.Equal(t, "gpt-5.5-openai-compact", chatReq.Model)
	require.NotNil(t, chatReq.MaxTokens)
	require.Equal(t, uint(64), *chatReq.MaxTokens)
	require.Equal(t, relayconstant.RelayModeChatCompletions, info.RelayMode)
	require.Equal(t, "/v1/chat/completions", info.RequestURLPath)
	require.Equal(t, "/v1/chat/completions", ctx.Request.URL.Path)
	require.Equal(t, []types.RelayFormat{types.RelayFormatOpenAIResponsesCompaction, types.RelayFormatOpenAI}, info.RequestConversionChain)
}

func TestApplyChannelTestProtocolStrategyRejectsOpaqueReplayForExplicitChat(t *testing.T) {
	tests := []struct {
		name        string
		relayMode   int
		requestPath string
		request     dto.Request
	}{
		{
			name:        "responses",
			relayMode:   relayconstant.RelayModeResponses,
			requestPath: "/v1/responses",
			request: &dto.OpenAIResponsesRequest{
				Model: "gpt-5.6-sol",
				Input: json.RawMessage(`[{"type":"reasoning","encrypted_content":"opaque-reasoning-state"}]`),
			},
		},
		{
			name:        "responses compact",
			relayMode:   relayconstant.RelayModeResponsesCompact,
			requestPath: "/v1/responses/compact",
			request: &dto.OpenAIResponsesCompactionRequest{
				Model: "gpt-5.6-sol",
				Input: json.RawMessage(`[{"type":"reasoning","encrypted_content":"opaque-reasoning-state"}]`),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest(http.MethodPost, tt.requestPath, nil)
			options := defaultChannelTestOptions()
			options.ResponseProtocol = channelTestResponseProtocolChatCompletions
			info := &relaycommon.RelayInfo{
				RelayMode:      tt.relayMode,
				RequestURLPath: tt.requestPath,
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelId:   206,
					ChannelType: constant.ChannelTypeOpenAI,
				},
			}

			converted, err := applyChannelTestProtocolStrategy(ctx, info, tt.request, options)

			require.Error(t, err)
			require.ErrorIs(t, err, relaycommon.ErrResponsesEncryptedReasoningReplayUnsupported)
			require.Same(t, tt.request, converted)
			require.Equal(t, tt.relayMode, info.RelayMode)
			require.Equal(t, tt.requestPath, info.RequestURLPath)
		})
	}
}

func TestApplyChannelTestProtocolStrategyRejectsOpaqueReplayBeforeImplicitChatConversion(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	withGlobalProtocolPolicyForTest(t, model_setting.ChatCompletionsToResponsesPolicy{
		Enabled: true,
		Rules: []model_setting.ProtocolConversionRule{{
			Name:           "force-responses-to-chat",
			Enabled:        true,
			SourceEndpoint: model_setting.ProtocolEndpointResponses,
			TargetEndpoint: model_setting.ProtocolEndpointChatCompletions,
			AllChannels:    true,
			ModelPatterns:  []string{"^gpt-5\\.6-sol$"},
		}},
	}, false)
	info := &relaycommon.RelayInfo{
		RelayMode:       relayconstant.RelayModeResponses,
		OriginModelName: "gpt-5.6-sol",
		RequestURLPath:  "/v1/responses",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelId:   206,
			ChannelType: constant.ChannelTypeOpenAI,
		},
	}
	request := &dto.OpenAIResponsesRequest{
		Model: "gpt-5.6-sol",
		Input: json.RawMessage(`[{"type":"reasoning","encrypted_content":"opaque-reasoning-state"}]`),
	}

	converted, err := applyChannelTestProtocolStrategy(ctx, info, request, defaultChannelTestOptions())

	require.ErrorIs(t, err, relaycommon.ErrResponsesEncryptedReasoningReplayUnsupported)
	require.Same(t, request, converted)
	require.Equal(t, relayconstant.RelayModeResponses, info.RelayMode)
	require.Equal(t, "/v1/responses", info.RequestURLPath)
}

func TestApplyChannelTestProtocolStrategyPropagatesMalformedResponsesInput(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	options := defaultChannelTestOptions()
	options.ResponseProtocol = channelTestResponseProtocolChatCompletions
	info := &relaycommon.RelayInfo{
		RelayMode:      relayconstant.RelayModeResponses,
		RequestURLPath: "/v1/responses",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelId:   206,
			ChannelType: constant.ChannelTypeOpenAI,
		},
	}
	request := &dto.OpenAIResponsesRequest{
		Input: json.RawMessage(`[{"type":"reasoning","encrypted_content":"opaque-reasoning-state"}`),
	}

	converted, err := applyChannelTestProtocolStrategy(ctx, info, request, options)

	require.Error(t, err)
	require.NotErrorIs(t, err, relaycommon.ErrResponsesEncryptedReasoningReplayUnsupported)
	require.Same(t, request, converted)
	require.Equal(t, relayconstant.RelayModeResponses, info.RelayMode)
}

func TestValidateChannelTestOpaqueReplayUsesNativeCapabilityGate(t *testing.T) {
	tests := []struct {
		name        string
		relayMode   int
		channelType int
		settings    dto.ChannelOtherSettings
		request     dto.Request
		wantErr     bool
	}{
		{
			name:        "native openai responses",
			relayMode:   relayconstant.RelayModeResponses,
			channelType: constant.ChannelTypeOpenAI,
			request: &dto.OpenAIResponsesRequest{
				Input: json.RawMessage(`[{"type":"reasoning","encrypted_content":"opaque-reasoning-state"}]`),
			},
		},
		{
			name:        "unsupported sub2api responses",
			relayMode:   relayconstant.RelayModeResponses,
			channelType: constant.ChannelTypeOpenAI,
			settings: dto.ChannelOtherSettings{
				ResponsesUpstreamProfile: dto.ResponsesUpstreamProfileSub2APIHTTP,
			},
			request: &dto.OpenAIResponsesRequest{
				Input: json.RawMessage(`[{"type":"reasoning","encrypted_content":"opaque-reasoning-state"}]`),
			},
			wantErr: true,
		},
		{
			name:        "synthetic compact",
			relayMode:   relayconstant.RelayModeResponsesCompact,
			channelType: constant.ChannelTypeOpenAI,
			settings: dto.ChannelOtherSettings{
				ResponsesCompactMode:     dto.ResponsesCompactModeSynthetic,
				ResponsesUpstreamProfile: dto.ResponsesUpstreamProfileOfficialOpenAI,
			},
			request: &dto.OpenAIResponsesCompactionRequest{
				Input: json.RawMessage(`[{"type":"reasoning","encrypted_content":"opaque-reasoning-state"}]`),
			},
			wantErr: true,
		},
		{
			name:        "native codex compact",
			relayMode:   relayconstant.RelayModeResponsesCompact,
			channelType: constant.ChannelTypeCodex,
			request: &dto.OpenAIResponsesCompactionRequest{
				Input: json.RawMessage(`[{"type":"reasoning","encrypted_content":"opaque-reasoning-state"}]`),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := &relaycommon.RelayInfo{
				RelayMode: tt.relayMode,
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelId:            206,
					ChannelType:          tt.channelType,
					ChannelOtherSettings: tt.settings,
				},
			}

			err := validateChannelTestOpaqueReplay(info, tt.request)

			if tt.wantErr {
				require.ErrorIs(t, err, relaycommon.ErrResponsesEncryptedReasoningReplayUnsupported)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestResponsesCompactionRequestToResponsesRequestPreservesSub2APIFields(t *testing.T) {
	req := &dto.OpenAIResponsesCompactionRequest{
		Model:              "gpt-5.5-openai-compact",
		Input:              json.RawMessage(`[{"type":"message","role":"user","content":[{"type":"input_text","text":"continue"}]}]`),
		Instructions:       json.RawMessage(`"keep context"`),
		Tools:              json.RawMessage(`[{"type":"namespace","name":"codex_app","tools":[]}]`),
		ParallelToolCalls:  json.RawMessage(`false`),
		Reasoning:          &dto.Reasoning{Effort: "high"},
		ServiceTier:        "default",
		Text:               json.RawMessage(`{"format":{"type":"text"}}`),
		PromptCacheKey:     json.RawMessage(`"cache-key"`),
		PreviousResponseID: "resp_previous",
	}

	responsesReq := req.ToResponsesRequest()

	require.NotNil(t, responsesReq)
	require.Equal(t, req.Model, responsesReq.Model)
	require.JSONEq(t, string(req.Input), string(responsesReq.Input))
	require.JSONEq(t, string(req.Instructions), string(responsesReq.Instructions))
	require.JSONEq(t, string(req.Tools), string(responsesReq.Tools))
	require.JSONEq(t, string(req.ParallelToolCalls), string(responsesReq.ParallelToolCalls))
	require.Equal(t, req.Reasoning, responsesReq.Reasoning)
	require.Equal(t, req.ServiceTier, responsesReq.ServiceTier)
	require.JSONEq(t, string(req.Text), string(responsesReq.Text))
	require.JSONEq(t, string(req.PromptCacheKey), string(responsesReq.PromptCacheKey))
	require.Equal(t, req.PreviousResponseID, responsesReq.PreviousResponseID)
}

func TestResponsesCompactionRequestToResponsesRequestKeepsNilOptionalFields(t *testing.T) {
	req := &dto.OpenAIResponsesCompactionRequest{
		Model: "gpt-5.5-openai-compact",
		Input: json.RawMessage(`[{"type":"message","role":"user","content":[{"type":"input_text","text":"continue"}]}]`),
	}

	responsesReq := req.ToResponsesRequest()

	require.NotNil(t, responsesReq)
	require.Equal(t, req.Model, responsesReq.Model)
	require.JSONEq(t, string(req.Input), string(responsesReq.Input))
	require.Nil(t, responsesReq.Reasoning)
	require.Empty(t, responsesReq.PreviousResponseID)
	require.Empty(t, responsesReq.Text)
	require.Empty(t, responsesReq.Tools)
}

func TestResponsesCompactionRequestToResponsesRequestPreservesRawNullFields(t *testing.T) {
	req := &dto.OpenAIResponsesCompactionRequest{
		Model:             "gpt-5.5-openai-compact",
		Input:             json.RawMessage(`null`),
		Instructions:      json.RawMessage(`null`),
		Tools:             json.RawMessage(`null`),
		ParallelToolCalls: json.RawMessage(`null`),
		Text:              json.RawMessage(`null`),
		PromptCacheKey:    json.RawMessage(`null`),
	}

	responsesReq := req.ToResponsesRequest()

	require.NotNil(t, responsesReq)
	require.JSONEq(t, "null", string(responsesReq.Input))
	require.JSONEq(t, "null", string(responsesReq.Instructions))
	require.JSONEq(t, "null", string(responsesReq.Tools))
	require.JSONEq(t, "null", string(responsesReq.ParallelToolCalls))
	require.JSONEq(t, "null", string(responsesReq.Text))
	require.JSONEq(t, "null", string(responsesReq.PromptCacheKey))
}

func TestApplyChannelTestProtocolStrategyUsesGlobalResponsesToChatRuleByDefault(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	withGlobalProtocolPolicyForTest(t, model_setting.ChatCompletionsToResponsesPolicy{
		Enabled: true,
		Rules: []model_setting.ProtocolConversionRule{
			{
				Name:           "channel-146-all-models",
				Enabled:        true,
				SourceEndpoint: model_setting.ProtocolEndpointResponses,
				TargetEndpoint: model_setting.ProtocolEndpointChatCompletions,
				ChannelIDs:     []int{146},
			},
		},
	}, false)
	info := &relaycommon.RelayInfo{
		RelayMode:              relayconstant.RelayModeResponses,
		OriginModelName:        "deepseek-v4-flash",
		RequestURLPath:         "/v1/responses",
		RelayFormat:            types.RelayFormatOpenAIResponses,
		RequestConversionChain: []types.RelayFormat{types.RelayFormatOpenAIResponses},
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelId:   146,
			ChannelType: constant.ChannelTypeOpenAI,
		},
	}
	request := &dto.OpenAIResponsesRequest{
		Model: "deepseek-v4-flash",
		Input: json.RawMessage(`[{"role":"user","content":"ping"}]`),
	}

	converted, err := applyChannelTestProtocolStrategy(ctx, info, request, defaultChannelTestOptions())

	require.NoError(t, err)
	chatReq, ok := converted.(*dto.GeneralOpenAIRequest)
	require.True(t, ok)
	require.Equal(t, "deepseek-v4-flash", chatReq.Model)
	require.Equal(t, relayconstant.RelayModeChatCompletions, info.RelayMode)
	require.Equal(t, "/v1/chat/completions", info.RequestURLPath)
	require.Equal(t, "/v1/chat/completions", ctx.Request.URL.Path)
	require.Equal(t, []types.RelayFormat{types.RelayFormatOpenAIResponses, types.RelayFormatOpenAI}, info.RequestConversionChain)
}

func TestApplyChannelTestProtocolStrategySkipsConditionalToolBridgeForOrdinaryRequest(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	withGlobalProtocolPolicyForTest(t, model_setting.ChatCompletionsToResponsesPolicy{
		Enabled: true,
		Rules: []model_setting.ProtocolConversionRule{{
			Name:           "channel-205-custom-tools-only",
			Enabled:        true,
			SourceEndpoint: model_setting.ProtocolEndpointResponses,
			TargetEndpoint: model_setting.ProtocolEndpointChatCompletions,
			ChannelIDs:     []int{205},
			Options: &model_setting.ProtocolConversionOptions{
				EnableCustomToolBridge:     true,
				OnlyWhenToolBridgeRequired: true,
			},
		}},
	}, false)
	info := &relaycommon.RelayInfo{
		RelayMode:       relayconstant.RelayModeResponses,
		OriginModelName: "gpt-5.5",
		RequestURLPath:  "/v1/responses",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelId:   205,
			ChannelType: constant.ChannelTypeOpenAI,
		},
	}
	request := &dto.OpenAIResponsesRequest{
		Model: "gpt-5.5",
		Input: json.RawMessage(`[{"role":"user","content":"ping"}]`),
	}

	converted, err := applyChannelTestProtocolStrategy(ctx, info, request, defaultChannelTestOptions())

	require.NoError(t, err)
	require.Same(t, request, converted)
	require.Equal(t, relayconstant.RelayModeResponses, info.RelayMode)
	require.Equal(t, "/v1/responses", info.RequestURLPath)
}

func TestApplyChannelTestProtocolStrategyUsesConditionalToolBridgeForCustomAdditionalTools(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	withGlobalProtocolPolicyForTest(t, model_setting.ChatCompletionsToResponsesPolicy{
		Enabled: true,
		Rules: []model_setting.ProtocolConversionRule{{
			Name:           "channel-205-custom-tools-only",
			Enabled:        true,
			SourceEndpoint: model_setting.ProtocolEndpointResponses,
			TargetEndpoint: model_setting.ProtocolEndpointChatCompletions,
			ChannelIDs:     []int{205},
			Options: &model_setting.ProtocolConversionOptions{
				EnableCustomToolBridge:     true,
				OnlyWhenToolBridgeRequired: true,
			},
		}},
	}, false)
	supportsCustomTools := false
	info := &relaycommon.RelayInfo{
		RelayMode:       relayconstant.RelayModeResponses,
		OriginModelName: "gpt-5.5",
		RequestURLPath:  "/v1/responses",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelId:   205,
			ChannelType: constant.ChannelTypeOpenAI,
			ChannelOtherSettings: dto.ChannelOtherSettings{
				ResponsesCapabilityRegistry: &dto.ResponsesChannelCapabilityRegistry{
					SupportsCustomTools: &supportsCustomTools,
				},
			},
		},
	}
	request := &dto.OpenAIResponsesRequest{
		Model: "gpt-5.5",
		Input: json.RawMessage(`[
			{"type":"additional_tools","tools":[{"type":"custom","name":"exec"}]},
			{"type":"message","role":"user","content":"run pwd"}
		]`),
	}

	converted, err := applyChannelTestProtocolStrategy(ctx, info, request, defaultChannelTestOptions())

	require.NoError(t, err)
	chatReq, ok := converted.(*dto.GeneralOpenAIRequest)
	require.True(t, ok)
	require.NotEmpty(t, chatReq.Tools)
	require.Equal(t, relayconstant.RelayModeChatCompletions, info.RelayMode)
	require.Equal(t, "/v1/chat/completions", info.RequestURLPath)
	require.Equal(t, "/v1/chat/completions", ctx.Request.URL.Path)
}

func TestResetResponsesCompactAutoFallbackNormalizesNonOpenAISettings(t *testing.T) {
	channel := &model.Channel{
		Type: constant.ChannelTypeAnthropic,
	}
	channel.SetOtherSettings(dto.ChannelOtherSettings{
		AzureResponsesVersion:                            "preview",
		ResponsesCompactMode:                             dto.ResponsesCompactModeAuto,
		ResponsesUpstreamProfile:                         dto.ResponsesUpstreamProfileGenericProxy,
		ResponsesCompactAutoFallbackDate:                 20260526,
		ResponsesCompactAutoFallbackAt:                   1780000000,
		ResponsesCompactAutoFallbackReason:               "status_code=404",
		ResponsesCompactAutoFallbackRetryIntervalHours:   6,
		ResponsesRemoteCompactionFirstDataTimeoutSeconds: 30,
	})
	originChannel := &model.Channel{Type: constant.ChannelTypeOpenAI}

	resetResponsesCompactAutoFallbackOnModeChange(channel, originChannel, false)

	settings := channel.GetOtherSettings()
	require.Equal(t, "preview", settings.AzureResponsesVersion)
	require.Equal(t, dto.ResponsesCompactModeAuto, settings.ResponsesCompactMode)
	require.Empty(t, settings.ResponsesUpstreamProfile)
	require.Zero(t, settings.ResponsesCompactAutoFallbackDate)
	require.Zero(t, settings.ResponsesCompactAutoFallbackAt)
	require.Empty(t, settings.ResponsesCompactAutoFallbackReason)
	require.Zero(t, settings.ResponsesCompactAutoFallbackRetryIntervalHours)
	require.Zero(t, settings.ResponsesRemoteCompactionFirstDataTimeoutSeconds)
}

func TestValidateChannelOtherSettingsNormalizesCompactMetadataForNonOpenAI(t *testing.T) {
	channel := &model.Channel{
		Type: constant.ChannelTypeAnthropic,
		OtherSettings: `{
				"azure_responses_version":"preview",
				"responses_compact_mode":"auto",
				"responses_upstream_profile":"generic_proxy",
				"responses_compact_auto_fallback_date":20260526,
				"responses_compact_auto_fallback_at":1780000000,
				"responses_compact_auto_fallback_reason":"status_code=404",
				"responses_compact_auto_fallback_retry_interval_hours":6,
				"responses_remote_compaction_first_data_timeout_seconds":30
		}`,
	}

	require.NoError(t, validateChannelOtherSettings(channel, map[string]struct{}{}))

	settings := channel.GetOtherSettings()
	require.Equal(t, "preview", settings.AzureResponsesVersion)
	require.Equal(t, dto.ResponsesCompactModeAuto, settings.ResponsesCompactMode)
	require.Empty(t, settings.ResponsesUpstreamProfile)
	require.Zero(t, settings.ResponsesCompactAutoFallbackDate)
	require.Zero(t, settings.ResponsesCompactAutoFallbackAt)
	require.Empty(t, settings.ResponsesCompactAutoFallbackReason)
	require.Zero(t, settings.ResponsesCompactAutoFallbackRetryIntervalHours)
	require.Zero(t, settings.ResponsesRemoteCompactionFirstDataTimeoutSeconds)
}

func TestValidateChannelOtherSettingsDefaultsCompactModeForEmptySettings(t *testing.T) {
	channel := &model.Channel{
		Type: constant.ChannelTypeOpenAI,
	}

	require.NoError(t, validateChannelOtherSettings(channel, map[string]struct{}{}))

	settings := channel.GetOtherSettings()
	require.Equal(t, dto.ResponsesCompactModeAuto, settings.ResponsesCompactMode)
}

func TestValidateChannelOtherSettingsPreservesDisabledProxyProfileForOpenAI(t *testing.T) {
	channel := &model.Channel{
		Type: constant.ChannelTypeOpenAI,
		OtherSettings: `{
			"responses_compact_mode":"disabled",
			"responses_upstream_profile":"generic_proxy"
		}`,
	}

	require.NoError(t, validateChannelOtherSettings(channel, map[string]struct{}{}))

	settings := channel.GetOtherSettings()
	require.Equal(t, dto.ResponsesCompactModeDisabled, settings.ResponsesCompactMode)
	require.Equal(t, dto.ResponsesUpstreamProfileGenericProxy, settings.ResponsesUpstreamProfile)
}

func TestValidateChannelOtherSettingsRejectsInvalidCompactRetryInterval(t *testing.T) {
	channel := &model.Channel{
		Type: constant.ChannelTypeOpenAI,
		OtherSettings: `{
			"responses_compact_mode":"auto",
			"responses_compact_auto_fallback_retry_interval_hours":0
		}`,
	}
	require.NoError(t, validateChannelOtherSettings(channel, map[string]struct{}{}))

	channel.OtherSettings = `{
		"responses_compact_mode":"auto",
		"responses_compact_auto_fallback_retry_interval_hours":169
	}`
	require.ErrorContains(t, validateChannelOtherSettings(channel, map[string]struct{}{}), "responses compact 自动回退重试间隔必须在 1 到 168 小时之间")
}

func TestValidateChannelOtherSettingsValidatesRemoteCompactionFirstDataTimeout(t *testing.T) {
	channel := &model.Channel{
		Type: constant.ChannelTypeOpenAI,
		OtherSettings: `{
			"responses_remote_compaction_first_data_timeout_seconds":0
		}`,
	}
	require.NoError(t, validateChannelOtherSettings(channel, map[string]struct{}{}))

	channel.OtherSettings = `{
		"responses_remote_compaction_first_data_timeout_seconds":1
	}`
	require.NoError(t, validateChannelOtherSettings(channel, map[string]struct{}{}))

	channel.OtherSettings = `{
		"responses_remote_compaction_first_data_timeout_seconds":301
	}`
	require.ErrorContains(t, validateChannelOtherSettings(channel, map[string]struct{}{}), "remote compaction 首个 data 事件超时必须在 1 到 300 秒之间")

	channel.OtherSettings = `{
		"responses_remote_compaction_first_data_timeout_seconds":1.5
	}`
	require.ErrorContains(t, validateChannelOtherSettings(channel, map[string]struct{}{}), "渠道其他设置[settings] 格式错误")
}

func TestResetResponsesCompactAutoFallbackClearsWhenModeChanges(t *testing.T) {
	channel := &model.Channel{Type: constant.ChannelTypeOpenAI}
	channel.SetOtherSettings(dto.ChannelOtherSettings{
		ResponsesCompactMode:                           dto.ResponsesCompactModeNative,
		ResponsesCompactAutoFallbackDate:               20260526,
		ResponsesCompactAutoFallbackAt:                 1780000000,
		ResponsesCompactAutoFallbackReason:             "status_code=404",
		ResponsesCompactAutoFallbackRetryIntervalHours: 6,
	})
	originChannel := &model.Channel{Type: constant.ChannelTypeOpenAI}
	originChannel.SetOtherSettings(dto.ChannelOtherSettings{
		ResponsesCompactMode:                           dto.ResponsesCompactModeAuto,
		ResponsesCompactAutoFallbackDate:               20260526,
		ResponsesCompactAutoFallbackAt:                 1780000000,
		ResponsesCompactAutoFallbackReason:             "status_code=404",
		ResponsesCompactAutoFallbackRetryIntervalHours: 6,
	})

	resetResponsesCompactAutoFallbackOnModeChange(channel, originChannel, false)

	settings := channel.GetOtherSettings()
	require.Equal(t, dto.ResponsesCompactModeNative, settings.ResponsesCompactMode)
	require.Zero(t, settings.ResponsesCompactAutoFallbackDate)
	require.Zero(t, settings.ResponsesCompactAutoFallbackAt)
	require.Empty(t, settings.ResponsesCompactAutoFallbackReason)
	require.Equal(t, 6, settings.ResponsesCompactAutoFallbackRetryIntervalHours)
}

func TestResetResponsesCompactAutoFallbackPreservesWhenModeUnchanged(t *testing.T) {
	channel := &model.Channel{Type: constant.ChannelTypeOpenAI}
	channel.SetOtherSettings(dto.ChannelOtherSettings{
		ResponsesCompactMode: dto.ResponsesCompactModeAuto,
	})
	originChannel := &model.Channel{Type: constant.ChannelTypeOpenAI}
	originChannel.SetOtherSettings(dto.ChannelOtherSettings{
		ResponsesCompactMode:                           dto.ResponsesCompactModeAuto,
		ResponsesCompactAutoFallbackDate:               20260526,
		ResponsesCompactAutoFallbackAt:                 1780000000,
		ResponsesCompactAutoFallbackReason:             "status_code=404",
		ResponsesCompactAutoFallbackRetryIntervalHours: 6,
	})

	resetResponsesCompactAutoFallbackOnModeChange(channel, originChannel, false)

	settings := channel.GetOtherSettings()
	require.Equal(t, dto.ResponsesCompactModeAuto, settings.ResponsesCompactMode)
	require.Equal(t, 20260526, settings.ResponsesCompactAutoFallbackDate)
	require.Equal(t, int64(1780000000), settings.ResponsesCompactAutoFallbackAt)
	require.Equal(t, "status_code=404", settings.ResponsesCompactAutoFallbackReason)
	require.Equal(t, 6, settings.ResponsesCompactAutoFallbackRetryIntervalHours)
}

func TestResetResponsesCompactAutoFallbackAllowsExplicitClearWhenModeUnchanged(t *testing.T) {
	channel := &model.Channel{Type: constant.ChannelTypeOpenAI}
	channel.SetOtherSettings(dto.ChannelOtherSettings{
		ResponsesCompactMode:                           dto.ResponsesCompactModeAuto,
		ResponsesCompactAutoFallbackRetryIntervalHours: 6,
	})
	originChannel := &model.Channel{Type: constant.ChannelTypeOpenAI}
	originChannel.SetOtherSettings(dto.ChannelOtherSettings{
		ResponsesCompactMode:                           dto.ResponsesCompactModeAuto,
		ResponsesCompactAutoFallbackDate:               20260526,
		ResponsesCompactAutoFallbackAt:                 1780000000,
		ResponsesCompactAutoFallbackReason:             "status_code=404",
		ResponsesCompactAutoFallbackRetryIntervalHours: 6,
	})

	resetResponsesCompactAutoFallbackOnModeChange(channel, originChannel, true)

	settings := channel.GetOtherSettings()
	require.Equal(t, dto.ResponsesCompactModeAuto, settings.ResponsesCompactMode)
	require.Zero(t, settings.ResponsesCompactAutoFallbackDate)
	require.Zero(t, settings.ResponsesCompactAutoFallbackAt)
	require.Empty(t, settings.ResponsesCompactAutoFallbackReason)
	require.Equal(t, 6, settings.ResponsesCompactAutoFallbackRetryIntervalHours)
}

func TestResponsesCompactAutoFallbackMetadataExplicitlySet(t *testing.T) {
	require.False(t, responsesCompactAutoFallbackMetadataExplicitlySet(""))
	require.False(t, responsesCompactAutoFallbackMetadataExplicitlySet(`{"responses_compact_mode":"auto"}`))
	require.True(t, responsesCompactAutoFallbackMetadataExplicitlySet(`{"responses_compact_auto_fallback_date":0}`))
	require.True(t, responsesCompactAutoFallbackMetadataExplicitlySet(`{"responses_compact_auto_fallback_at":0}`))
	require.True(t, responsesCompactAutoFallbackMetadataExplicitlySet(`{"responses_compact_auto_fallback_reason":""}`))
	require.False(t, responsesCompactAutoFallbackMetadataExplicitlySet(`{"responses_compact_auto_fallback_retry_interval_hours":6}`))
}

func withGlobalProtocolPolicyForTest(t *testing.T, policy model_setting.ChatCompletionsToResponsesPolicy, passThrough bool) {
	t.Helper()
	settings := model_setting.GetGlobalSettings()
	oldPolicy := settings.ChatCompletionsToResponsesPolicy
	oldPassThrough := settings.PassThroughRequestEnabled
	settings.ChatCompletionsToResponsesPolicy = policy
	settings.PassThroughRequestEnabled = passThrough
	t.Cleanup(func() {
		settings.ChatCompletionsToResponsesPolicy = oldPolicy
		settings.PassThroughRequestEnabled = oldPassThrough
	})
}

func TestDiagnoseChannelTestErrorDetectsCompactUnavailable(t *testing.T) {
	summary := &channelTestRuntimeSummary{
		RequestPath:      "/v1/responses/compact",
		FinalRequestPath: "/v1/responses/compact",
	}

	diagnosis := diagnoseChannelTestError(
		errors.New("No available channel for model gpt-5.5-openai-compact under group test"),
		nil,
		summary,
	)

	require.Equal(t, "compact_unavailable", diagnosis.Category)
	require.Contains(t, diagnosis.Suggestion, "Chat Completions")
}

func TestBuildChannelForTestOptionsDisablesRuntimeSettingsWithoutMutatingChannel(t *testing.T) {
	headerOverride := `{"User-Agent":"Codex/1.0"}`
	paramOverride := `{"operations":[{"mode":"pass_headers","value":["User-Agent"]}]}`
	modelMapping := `{"gpt-5.5":"gpt-5.4"}`
	setting := `{"proxy":"http://user:pass@127.0.0.1:7890"}`
	otherSettings := marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
		HeaderProfileStrategy: &dto.HeaderProfileStrategy{
			Enabled:            true,
			Mode:               dto.HeaderProfileModeFixed,
			SelectedProfileIDs: []string{"codex-cli"},
		},
		OverrideHeaderUserAgent: true,
		UserAgentStrategy: &dto.UserAgentStrategy{
			Enabled:    true,
			Mode:       "fixed",
			UserAgents: []string{"Codex/1.0"},
		},
	})
	channel := &model.Channel{
		Setting:        &setting,
		HeaderOverride: &headerOverride,
		ParamOverride:  &paramOverride,
		ModelMapping:   &modelMapping,
		OtherSettings:  otherSettings,
	}

	cloned, err := buildChannelForTestOptions(channel, channelTestOptions{
		UseRuntimeConfig: true,
		UseHeaderConfig:  false,
		UseParamOverride: false,
		UseProxy:         false,
		UseModelMapping:  false,
	})

	require.NoError(t, err)
	require.NotNil(t, cloned)
	require.Equal(t, setting, *channel.Setting)
	require.Equal(t, headerOverride, *channel.HeaderOverride)
	require.Equal(t, paramOverride, *channel.ParamOverride)
	require.Equal(t, modelMapping, *channel.ModelMapping)
	require.Equal(t, otherSettings, channel.OtherSettings)
	require.Nil(t, cloned.HeaderOverride)
	require.Nil(t, cloned.ParamOverride)
	require.Nil(t, cloned.ModelMapping)

	clonedSetting, err := parseChannelTestSetting(cloned)
	require.NoError(t, err)
	require.Empty(t, clonedSetting.Proxy)

	clonedOtherSettings, err := parseChannelTestOtherSettings(cloned)
	require.NoError(t, err)
	require.Nil(t, clonedOtherSettings.HeaderProfileStrategy)
	require.False(t, clonedOtherSettings.OverrideHeaderUserAgent)
	require.Nil(t, clonedOtherSettings.UserAgentStrategy)
}

func TestPrepareChannelTestRequestHeadersSeedsAndFreezesHeaderProfile(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	channel := &model.Channel{
		OtherSettings: marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
			HeaderProfileStrategy: &dto.HeaderProfileStrategy{
				Enabled:            true,
				Mode:               dto.HeaderProfileModeFixed,
				SelectedProfileIDs: []string{"codex-cli"},
			},
		}),
	}

	profileID, err := prepareChannelTestRequestHeaders(ctx, channel)

	require.NoError(t, err)
	require.Equal(t, "codex-cli", profileID)
	require.Equal(t, dto.BuiltinCodexCLIUserAgent, ctx.Request.Header.Get("User-Agent"))
	require.Equal(t, dto.BuiltinCodexCLIOriginator, ctx.Request.Header.Get("Originator"))

	settings, err := parseChannelTestOtherSettings(channel)
	require.NoError(t, err)
	require.NotNil(t, settings.HeaderProfileStrategy)
	require.Equal(t, dto.HeaderProfileModeFixed, settings.HeaderProfileStrategy.Mode)
	require.Equal(t, []string{"codex-cli"}, settings.HeaderProfileStrategy.SelectedProfileIDs)
	require.Len(t, settings.HeaderProfileStrategy.Profiles, 1)
	require.Equal(t, "codex-cli", settings.HeaderProfileStrategy.Profiles[0].ID)
}

func TestPreparedHeaderProfileFeedsChannelTestPassHeaders(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	channel := &model.Channel{
		OtherSettings: marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
			HeaderProfileStrategy: &dto.HeaderProfileStrategy{
				Enabled:            true,
				Mode:               dto.HeaderProfileModeFixed,
				SelectedProfileIDs: []string{"codex-cli"},
			},
		}),
	}

	_, err := prepareChannelTestRequestHeaders(ctx, channel)
	require.NoError(t, err)
	settings, err := parseChannelTestOtherSettings(channel)
	require.NoError(t, err)

	info := &relaycommon.RelayInfo{
		IsChannelTest: true,
		RequestHeaders: map[string]string{
			"User-Agent": ctx.Request.Header.Get("User-Agent"),
			"Originator": ctx.Request.Header.Get("Originator"),
		},
		ChannelMeta: &relaycommon.ChannelMeta{
			ParamOverride: map[string]interface{}{
				"operations": []interface{}{
					map[string]interface{}{
						"mode":  "pass_headers",
						"value": []interface{}{"User-Agent", "Originator"},
					},
				},
			},
			ChannelOtherSettings: settings,
		},
	}

	_, err = relaycommon.ApplyParamOverrideWithRelayInfo([]byte(`{"model":"gpt-5.5"}`), info)
	require.NoError(t, err)
	headers := relaycommon.GetEffectiveHeaderOverride(info)
	require.Equal(t, dto.BuiltinCodexCLIUserAgent, headers["user-agent"])
	require.Equal(t, dto.BuiltinCodexCLIOriginator, headers["originator"])
}

func TestApplyChannelTestSourceHeadersSkipsSensitiveHeaders(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)

	applyChannelTestSourceHeaders(ctx, map[string]string{
		"User-Agent":      "Codex/1.0",
		"X-Codex-Trace":   "trace-1",
		"Authorization":   "Bearer secret",
		"Cookie":          "session=secret",
		"New-Api-User":    "12",
		"X-Forwarded-For": "127.0.0.1",
	})

	require.Equal(t, "Codex/1.0", ctx.Request.Header.Get("User-Agent"))
	require.Equal(t, "trace-1", ctx.Request.Header.Get("X-Codex-Trace"))
	require.Equal(t, "127.0.0.1", ctx.Request.Header.Get("X-Forwarded-For"))
	require.Empty(t, ctx.Request.Header.Get("Authorization"))
	require.Empty(t, ctx.Request.Header.Get("Cookie"))
	require.Empty(t, ctx.Request.Header.Get("New-Api-User"))
}

func TestFinalizeChannelTestRuntimeSummaryMarksRuntimeHeaderParamOverrideApplied(t *testing.T) {
	summary := &channelTestRuntimeSummary{
		ParamOverrideConfigured: true,
	}
	info := &relaycommon.RelayInfo{
		UseRuntimeHeadersOverride: true,
		RuntimeHeadersOverride: map[string]interface{}{
			"user-agent": dto.BuiltinCodexCLIUserAgent,
		},
	}

	finalizeChannelTestRuntimeSummary(summary, nil, info)

	require.True(t, summary.ParamOverrideApplied)
}

func TestFinalizeChannelTestRuntimeSummaryIncludesCompactCapabilitySnapshot(t *testing.T) {
	summary := &channelTestRuntimeSummary{}
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: constant.ChannelTypeOpenAI,
			ChannelOtherSettings: dto.ChannelOtherSettings{
				ResponsesCompactMode:     dto.ResponsesCompactModeNative,
				ResponsesUpstreamProfile: dto.ResponsesUpstreamProfileSub2APIHTTP,
			},
		},
	}

	finalizeChannelTestRuntimeSummary(summary, nil, info)

	require.NotNil(t, summary.ChannelCapability)
	require.Equal(t, "sub2api_http", summary.ChannelCapability["profile"])
	require.Equal(t, "native", summary.ChannelCapability["compact_mode_effective"])
	require.Equal(t, false, summary.ChannelCapability["supports_responses_compact"])
	require.Equal(t, false, summary.ChannelCapability["supports_rest_previous_response_id"])
	require.Equal(t, false, summary.ChannelCapability["supports_compaction_item_passthrough"])
	require.Equal(t, true, summary.ChannelCapability["strips_responses_encrypted_reasoning"])
}

func TestFinalizeChannelTestRuntimeSummaryHandlesNilInfo(t *testing.T) {
	summary := &channelTestRuntimeSummary{FinalRequestPath: "/v1/responses"}

	finalizeChannelTestRuntimeSummary(summary, nil, nil)

	require.Equal(t, "/v1/responses", summary.FinalRequestPath)
	require.Nil(t, summary.ChannelCapability)
}

func TestFinalizeChannelTestRuntimeSummaryHandlesNilChannelMeta(t *testing.T) {
	summary := &channelTestRuntimeSummary{}
	info := &relaycommon.RelayInfo{
		RequestURLPath: "/v1/chat/completions",
	}

	finalizeChannelTestRuntimeSummary(summary, nil, info)

	require.Equal(t, "/v1/chat/completions", summary.FinalRequestPath)
	require.Nil(t, summary.ChannelCapability)
}

func TestFinalizeChannelTestRuntimeSummaryShowsProxyCompactAsSyntheticOnly(t *testing.T) {
	summary := &channelTestRuntimeSummary{}
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: constant.ChannelTypeOpenAI,
			ChannelOtherSettings: dto.ChannelOtherSettings{
				ResponsesCompactMode:     dto.ResponsesCompactModeAuto,
				ResponsesUpstreamProfile: dto.ResponsesUpstreamProfileGenericProxy,
			},
		},
	}

	finalizeChannelTestRuntimeSummary(summary, nil, info)

	require.NotNil(t, summary.ChannelCapability)
	require.Equal(t, "generic_proxy", summary.ChannelCapability["profile"])
	require.Equal(t, "synthetic_summary", summary.ChannelCapability["compact_mode_effective"])
	require.Equal(t, false, summary.ChannelCapability["supports_responses_compact"])
	require.Equal(t, false, summary.ChannelCapability["supports_rest_previous_response_id"])
	require.Equal(t, false, summary.ChannelCapability["supports_compaction_item_passthrough"])
}

func TestSettleTestQuotaUsesTieredBilling(t *testing.T) {
	info := &relaycommon.RelayInfo{
		TieredBillingSnapshot: &billingexpr.BillingSnapshot{
			BillingMode:   "tiered_expr",
			ExprString:    `param("stream") == true ? tier("stream", p * 3) : tier("base", p * 2)`,
			ExprHash:      billingexpr.ExprHashString(`param("stream") == true ? tier("stream", p * 3) : tier("base", p * 2)`),
			GroupRatio:    1,
			EstimatedTier: "stream",
			QuotaPerUnit:  common.QuotaPerUnit,
			ExprVersion:   1,
		},
		BillingRequestInput: &billingexpr.RequestInput{
			Body: []byte(`{"stream":true}`),
		},
	}

	quota, result := settleTestQuota(info, hosttypes.PriceData{
		ModelRatio:      1,
		CompletionRatio: 2,
	}, &dto.Usage{
		PromptTokens: 1000,
	})

	require.Equal(t, 1500, quota)
	require.NotNil(t, result)
	require.Equal(t, "stream", result.MatchedTier)
}

func TestBuildTestLogOtherInjectsTieredInfo(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())

	info := &relaycommon.RelayInfo{
		TieredBillingSnapshot: &billingexpr.BillingSnapshot{
			BillingMode: "tiered_expr",
			ExprString:  `tier("base", p * 2)`,
		},
		ChannelMeta: &relaycommon.ChannelMeta{},
	}
	priceData := hosttypes.PriceData{
		GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1},
	}
	usage := &dto.Usage{
		PromptTokensDetails: dto.InputTokenDetails{
			CachedTokens: 12,
		},
	}

	other := buildTestLogOther(ctx, info, priceData, usage, &billingexpr.TieredResult{
		MatchedTier: "base",
	})

	require.Equal(t, "tiered_expr", other["billing_mode"])
	require.Equal(t, "base", other["matched_tier"])
	require.NotEmpty(t, other["expr_b64"])
}

func TestResolveChannelTestUserIDUsesRequestUser(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Set("id", 2)

	userID, err := resolveChannelTestUserID(ctx)

	require.NoError(t, err)
	require.Equal(t, 2, userID)
}

func TestFilterActiveGroupsKeepsConfiguredGroupsAndAuto(t *testing.T) {
	originalGroupRatio := ratio_setting.GroupRatio2JSONString()
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(originalGroupRatio))
	})
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1}`))

	filtered := filterActiveGroups([]perfmetrics.GroupResult{
		{Group: "default", RequestCount: 1},
		{Group: "legacy", RequestCount: 2},
		{Group: "auto", RequestCount: 3},
	})

	require.Equal(t, []perfmetrics.GroupResult{
		{Group: "default", RequestCount: 1},
		{Group: "auto", RequestCount: 3},
	}, filtered)
}

func TestAutomaticChannelBalanceUpdateTaskRunsOnlyOnMasterNode(t *testing.T) {
	originalIsMasterNode := common.IsMasterNode
	t.Cleanup(func() {
		common.IsMasterNode = originalIsMasterNode
	})

	common.IsMasterNode = false
	require.False(t, shouldRunAutomaticChannelBalanceUpdateTask())

	common.IsMasterNode = true
	require.True(t, shouldRunAutomaticChannelBalanceUpdateTask())
}

func TestValidateChannelOtherSettingsClearsZeroRequestBodyLimit(t *testing.T) {
	channel := &model.Channel{
		Type:          constant.ChannelTypeOpenAI,
		Key:           "test-key",
		Name:          "request-body-limit-clear",
		Models:        "gpt-5",
		Group:         "default",
		OtherSettings: `{"request_body_limit":{"max_bytes":0,"observed_at":1781660000,"source":"manual","reason":"clear"}}`,
	}

	require.NoError(t, validateChannel(channel, false))

	settings := channel.GetOtherSettings()
	require.Nil(t, settings.RequestBodyLimit)
}

func TestValidateChannelOtherSettingsRejectsNegativeRequestBodyLimit(t *testing.T) {
	channel := &model.Channel{
		Type:          constant.ChannelTypeOpenAI,
		Key:           "test-key",
		Name:          "request-body-limit-negative",
		Models:        "gpt-5",
		Group:         "default",
		OtherSettings: `{"request_body_limit":{"max_bytes":-1}}`,
	}

	err := validateChannel(channel, false)

	require.Error(t, err)
	require.Contains(t, err.Error(), "request_body_limit.max_bytes")
}

func TestValidateChannelRejectsInvalidModelMapping(t *testing.T) {
	invalidMapping := `{"model-a":""}`
	channel := &model.Channel{
		Type:         constant.ChannelTypeOpenAI,
		Key:          "test-key",
		Name:         "invalid-model-mapping",
		Models:       "model-a",
		Group:        "default",
		ModelMapping: &invalidMapping,
	}

	err := validateChannel(channel, false)
	require.Error(t, err)
	require.Contains(t, err.Error(), "model_mapping_empty_target")
}

func TestValidateChannelOtherSettingsRejectsInvalidToolLossPolicy(t *testing.T) {
	channel := &model.Channel{
		Type: constant.ChannelTypeOpenAI,
		OtherSettings: `{
			"tool_loss_policy":"bogus"
		}`,
	}

	require.ErrorContains(t, validateChannelOtherSettings(channel, map[string]struct{}{}), "tool_loss_policy")
}

func TestValidateChannelOtherSettingsAcceptsKnownToolLossPolicies(t *testing.T) {
	for _, policy := range []string{"", "allow", "safe", "strict"} {
		channel := &model.Channel{
			Type:          constant.ChannelTypeOpenAI,
			OtherSettings: fmt.Sprintf(`{"tool_loss_policy":%q}`, policy),
		}

		require.NoError(t, validateChannelOtherSettings(channel, map[string]struct{}{}))
	}
}

func TestValidateSettingsRejectsInvalidHTTPTransport(t *testing.T) {
	channel := &model.Channel{
		Type:    constant.ChannelTypeOpenAI,
		Setting: common.GetPointer[string](`{"http_protocol":"http2"}`),
	}

	require.ErrorContains(t, channel.ValidateSettings(), "http_protocol")
}
