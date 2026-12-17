package controller

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay"
	"github.com/QuantumNous/new-api/relay/channel/openai"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const responsesProtocolGateModel = "responses-protocol-gate-model"

func disableResponsesProtocolConversionPolicy(t *testing.T) {
	t.Helper()
	settings := model_setting.GetGlobalSettings()
	oldPolicy := settings.ChatCompletionsToResponsesPolicy
	oldPassThrough := settings.PassThroughRequestEnabled
	t.Cleanup(func() {
		settings.ChatCompletionsToResponsesPolicy = oldPolicy
		settings.PassThroughRequestEnabled = oldPassThrough
	})
	settings.PassThroughRequestEnabled = false
	settings.ChatCompletionsToResponsesPolicy = model_setting.ChatCompletionsToResponsesPolicy{Enabled: false}
}

func newResponsesProtocolGateContext(t *testing.T, relayMode int) (*gin.Context, *relaycommon.RelayInfo) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	info := &relaycommon.RelayInfo{
		RelayMode:       relayMode,
		OriginModelName: responsesProtocolGateModel,
		Request: &dto.OpenAIResponsesRequest{
			Model: responsesProtocolGateModel,
			Input: common.RawMessage(`[{"type":"message","role":"user","content":[{"type":"input_text","text":"ping"}]}]`),
		},
	}
	return ctx, info
}

func newProtocolGateChannel(id int, channelType int) *model.Channel {
	priority := int64(10)
	weight := uint(1)
	return &model.Channel{
		Id:       id,
		Name:     "protocol-gate",
		Key:      "sk-protocol-gate",
		Type:     channelType,
		Status:   common.ChannelStatusEnabled,
		Group:    "default",
		Models:   responsesProtocolGateModel,
		Priority: &priority,
		Weight:   &weight,
	}
}

func TestResponsesPreflightSkipsNonNativeProtocolChannelWithoutBridge(t *testing.T) {
	disableResponsesProtocolConversionPolicy(t)
	ctx, info := newResponsesProtocolGateContext(t, relayconstant.RelayModeResponses)

	skipped, err := shouldSkipChannelForResponsesToChatCompatibility(ctx, info, newProtocolGateChannel(1001, constant.ChannelTypeAnthropic))
	require.NoError(t, err)
	require.True(t, skipped)
	require.NotNil(t, info.LastError)
	require.Equal(t, types.ErrorCodeChannelModelMappedError, info.LastError.GetErrorCode())
	require.Equal(t, http.StatusServiceUnavailable, info.LastError.StatusCode)
	require.True(t, errors.Is(info.LastError, errResponsesProtocolUnsupported))
	require.True(t, isProtocolIncompatibleSkip(info.LastError))

	skipped, err = shouldSkipChannelForResponsesToChatCompatibility(ctx, info, newProtocolGateChannel(1002, constant.ChannelTypeOpenAI))
	require.NoError(t, err)
	require.False(t, skipped, "native Responses channels must stay eligible regardless of the conversion policy")
}

func TestResponsesPreflightIgnoresProtocolGateForChatRelayMode(t *testing.T) {
	disableResponsesProtocolConversionPolicy(t)
	ctx, info := newResponsesProtocolGateContext(t, relayconstant.RelayModeChatCompletions)

	skipped, err := shouldSkipChannelForResponsesToChatCompatibility(ctx, info, newProtocolGateChannel(1003, constant.ChannelTypeAnthropic))
	require.NoError(t, err)
	require.False(t, skipped, "chat completions must never be filtered by the Responses protocol gate")
	require.Nil(t, info.LastError)
}

func TestResponsesPreflightKeepsNonNativeChannelEligibleWhenBridgeEnabled(t *testing.T) {
	disableResponsesProtocolConversionPolicy(t)
	settings := model_setting.GetGlobalSettings()
	settings.ChatCompletionsToResponsesPolicy = model_setting.ChatCompletionsToResponsesPolicy{
		Enabled: true,
		Rules: []model_setting.ProtocolConversionRule{
			{
				Name:           "responses-to-chat-all",
				Enabled:        true,
				SourceEndpoint: model_setting.ProtocolEndpointResponses,
				TargetEndpoint: model_setting.ProtocolEndpointChatCompletions,
				AllChannels:    true,
			},
		},
	}
	ctx, info := newResponsesProtocolGateContext(t, relayconstant.RelayModeResponses)

	skipped, err := shouldSkipChannelForResponsesToChatCompatibility(ctx, info, newProtocolGateChannel(1004, constant.ChannelTypeAnthropic))
	require.NoError(t, err)
	require.False(t, skipped, "an enabled responses-to-chat bridge must keep the channel eligible")
}

func TestResponsesPreflightSkipsNonNativeChannelWhenBridgeRequiresToolBridgeButRequestDoesNot(t *testing.T) {
	disableResponsesProtocolConversionPolicy(t)
	settings := model_setting.GetGlobalSettings()
	settings.ChatCompletionsToResponsesPolicy = model_setting.ChatCompletionsToResponsesPolicy{
		Enabled: true,
		Rules: []model_setting.ProtocolConversionRule{
			{
				Name:           "responses-to-chat-tools-only",
				Enabled:        true,
				SourceEndpoint: model_setting.ProtocolEndpointResponses,
				TargetEndpoint: model_setting.ProtocolEndpointChatCompletions,
				AllChannels:    true,
				Options: &model_setting.ProtocolConversionOptions{
					EnableCustomToolBridge:     true,
					OnlyWhenToolBridgeRequired: true,
				},
			},
		},
	}
	ctx, info := newResponsesProtocolGateContext(t, relayconstant.RelayModeResponses)

	skipped, err := shouldSkipChannelForResponsesToChatCompatibility(ctx, info, newProtocolGateChannel(1005, constant.ChannelTypeAnthropic))
	require.NoError(t, err)
	require.True(t, skipped, "a tool-bridge-only rule does not apply to a request without bridgeable tools")
	require.True(t, errors.Is(info.LastError, errResponsesProtocolUnsupported))
}

// The capability default must include every channel type whose adaptor
// implements the Responses protocol; otherwise channel selection rejects a
// channel that can serve the request.
func TestResponsesPreflightKeepsNativeResponsesChannelTypesEligible(t *testing.T) {
	disableResponsesProtocolConversionPolicy(t)
	ctx, info := newResponsesProtocolGateContext(t, relayconstant.RelayModeResponses)

	extendedTypes := []int{
		constant.ChannelTypeAli,
		constant.ChannelTypePerplexity,
		constant.ChannelCloudflare,
		constant.ChannelTypeDeepSeek,
		constant.ChannelTypeVolcEngine,
		constant.ChannelTypeXai,
		constant.ChannelTypeOpenRouter,
		constant.ChannelTypeXinference,
		constant.ChannelTypeAgnes,
		constant.ChannelTypeCustom,
	}
	settings := dto.ChannelOtherSettings{}
	for _, channelType := range extendedTypes {
		channel := newProtocolGateChannel(7100+channelType, channelType)
		require.True(t, settings.ResolveResponsesChannelCapability(channelType).SupportsResponses,
			"channel type %d must be treated as Responses-capable", channelType)
		skipped, err := shouldSkipChannelForResponsesToChatCompatibility(ctx, info, channel)
		require.NoError(t, err)
		require.False(t, skipped, "channel type %d natively implements the Responses protocol and must stay eligible", channelType)
	}
}

// TestResponsesCapabilityDefaultCoversEveryOpenAIAdaptorChannelType pins the
// invariant behind the capability default: any channel type served by the
// OpenAI adaptor speaks the Responses protocol through that adaptor, so the
// preflight gate must not treat it as protocol-incompatible. A future channel
// type registered to the OpenAI adaptor without a capability entry fails here
// instead of silently regressing at runtime.
func TestResponsesCapabilityDefaultCoversEveryOpenAIAdaptorChannelType(t *testing.T) {
	settings := dto.ChannelOtherSettings{}
	checked := 0
	for channelType := range constant.ChannelTypeNames {
		apiType, ok := common.ChannelType2APIType(channelType)
		if !ok {
			continue
		}
		adaptor := relay.GetAdaptor(apiType)
		if _, isOpenAI := adaptor.(*openai.Adaptor); !isOpenAI {
			continue
		}
		checked++
		require.True(t, settings.ResolveResponsesChannelCapability(channelType).SupportsResponses,
			"channel type %d (%s) is served by the OpenAI adaptor and must be Responses-capable by default",
			channelType, constant.GetChannelTypeName(channelType))
	}
	require.GreaterOrEqual(t, checked, 15, "the OpenAI adaptor covers the base types plus the compatible relays")
}

// Extended Responses-capable types are in the SupportsResponses default but not
// in the compact default, exactly like Azure. Compact mode must therefore treat
// them the same way instead of skipping them as protocol-incompatible.
func TestResponsesPreflightCompactTreatsExtendedResponsesTypesLikeAzure(t *testing.T) {
	disableResponsesProtocolConversionPolicy(t)
	settings := dto.ChannelOtherSettings{}
	azureCapability := settings.ResolveResponsesChannelCapability(constant.ChannelTypeAzure)
	aliCapability := settings.ResolveResponsesChannelCapability(constant.ChannelTypeAli)
	require.True(t, azureCapability.SupportsResponses)
	require.True(t, aliCapability.SupportsResponses)
	require.False(t, azureCapability.SupportsResponsesCompact)
	require.False(t, aliCapability.SupportsResponsesCompact)

	ctx, info := newResponsesProtocolGateContext(t, relayconstant.RelayModeResponsesCompact)
	azureSkipped, err := shouldSkipChannelForResponsesToChatCompatibility(ctx, info, newProtocolGateChannel(5501, constant.ChannelTypeAzure))
	require.NoError(t, err)
	aliSkipped, err := shouldSkipChannelForResponsesToChatCompatibility(ctx, info, newProtocolGateChannel(5502, constant.ChannelTypeAli))
	require.NoError(t, err)
	require.False(t, azureSkipped, "Azure must stay eligible in compact mode")
	require.Equal(t, azureSkipped, aliSkipped, "extended Responses types must follow the same compact path as Azure")
}

func seedProtocolGateChannel(t *testing.T, db *gorm.DB, channel *model.Channel) {
	t.Helper()
	require.NoError(t, db.Create(channel).Error)
	require.NoError(t, db.Create(&model.Ability{
		Group:     "default",
		Model:     responsesProtocolGateModel,
		ChannelId: channel.Id,
		Enabled:   true,
		Priority:  channel.Priority,
		Weight:    *channel.Weight,
	}).Error)
}

func seedProtocolGateChannels(t *testing.T, db *gorm.DB, anthropicPriority int64, openaiPriority int64, anthropicBaseURL string) (*model.Channel, *model.Channel) {
	t.Helper()
	anthropic := newProtocolGateChannel(5101, constant.ChannelTypeAnthropic)
	anthropic.Priority = &anthropicPriority
	if anthropicBaseURL != "" {
		anthropic.BaseURL = &anthropicBaseURL
	}
	openaiChannel := newProtocolGateChannel(5102, constant.ChannelTypeOpenAI)
	openaiChannel.Priority = &openaiPriority
	for _, channel := range []*model.Channel{anthropic, openaiChannel} {
		seedProtocolGateChannel(t, db, channel)
	}
	return anthropic, openaiChannel
}

func newProtocolGateInitialChannelContext(t *testing.T, initialChannel *model.Channel) (*gin.Context, *relaycommon.RelayInfo) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	require.Nil(t, middleware.SetupContextForSelectedChannel(ctx, initialChannel, responsesProtocolGateModel))
	info := &relaycommon.RelayInfo{
		RelayMode:       relayconstant.RelayModeResponses,
		OriginModelName: responsesProtocolGateModel,
		Request: &dto.OpenAIResponsesRequest{
			Model: responsesProtocolGateModel,
			Input: common.RawMessage(`[{"type":"message","role":"user","content":[{"type":"input_text","text":"ping"}]}]`),
		},
	}
	return ctx, info
}

func TestGetChannelSkipsNonNativeResponsesInitialChannelAndSelectsCompatibleOne(t *testing.T) {
	db := setupChannelControllerTestDB(t)
	disableResponsesProtocolConversionPolicy(t)
	anthropic, openaiChannel := seedProtocolGateChannels(t, db, 20, 10, "")

	ctx, info := newProtocolGateInitialChannelContext(t, anthropic)
	channel, err := getChannel(ctx, info, &service.RetryParam{
		Ctx:        ctx,
		TokenGroup: "default",
		ModelName:  responsesProtocolGateModel,
		Retry:      common.GetPointer(0),
	})

	require.Nil(t, err)
	require.NotNil(t, channel)
	require.Equal(t, openaiChannel.Id, channel.Id, "the initial non-native channel must be skipped in favour of the native one")
	require.Equal(t, []string{"5101"}, ctx.GetStringSlice("use_channel"))
}

func TestGetChannelExhaustsNonNativeResponsesChannelsWithProtocolError(t *testing.T) {
	db := setupChannelControllerTestDB(t)
	disableResponsesProtocolConversionPolicy(t)
	anthropic := newProtocolGateChannel(5201, constant.ChannelTypeAnthropic)
	require.NoError(t, db.Create(anthropic).Error)
	require.NoError(t, db.Create(&model.Ability{
		Group:     "default",
		Model:     responsesProtocolGateModel,
		ChannelId: anthropic.Id,
		Enabled:   true,
		Priority:  anthropic.Priority,
		Weight:    *anthropic.Weight,
	}).Error)

	ctx, info := newProtocolGateInitialChannelContext(t, anthropic)
	channel, err := getChannel(ctx, info, &service.RetryParam{
		Ctx:        ctx,
		TokenGroup: "default",
		ModelName:  responsesProtocolGateModel,
		Retry:      common.GetPointer(0),
	})

	require.Nil(t, channel)
	require.NotNil(t, err)
	require.Equal(t, types.ErrorCodeChannelModelMappedError, err.GetErrorCode())
	require.Equal(t, http.StatusServiceUnavailable, err.StatusCode)
	require.True(t, errors.Is(err, errResponsesProtocolUnsupported))
	require.Equal(t, []string{"5201"}, ctx.GetStringSlice("use_channel"))
}

// After the first-hop protocol-incompatible channel is skipped, a channel whose
// type natively implements Responses must remain selectable at a lower priority.
func TestGetChannelSelectsExtendedNativeResponsesChannelTypes(t *testing.T) {
	cases := []struct {
		name        string
		channelType int
	}{
		{name: "ali", channelType: constant.ChannelTypeAli},
		{name: "xai", channelType: constant.ChannelTypeXai},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := setupChannelControllerTestDB(t)
			disableResponsesProtocolConversionPolicy(t)
			highPriority := int64(20)
			lowPriority := int64(10)
			anthropic := newProtocolGateChannel(5401, constant.ChannelTypeAnthropic)
			anthropic.Priority = &highPriority
			native := newProtocolGateChannel(5402, tc.channelType)
			native.Priority = &lowPriority
			seedProtocolGateChannel(t, db, anthropic)
			seedProtocolGateChannel(t, db, native)

			ctx, info := newProtocolGateInitialChannelContext(t, anthropic)
			channel, err := getChannel(ctx, info, &service.RetryParam{
				Ctx:        ctx,
				TokenGroup: "default",
				ModelName:  responsesProtocolGateModel,
				Retry:      common.GetPointer(0),
			})

			require.Nil(t, err)
			require.NotNil(t, channel)
			require.Equal(t, native.Id, channel.Id, "the extended Responses-capable channel must be selectable")
			require.Equal(t, []string{"5401"}, ctx.GetStringSlice("use_channel"))
		})
	}
}

// TestRelayResponsesFailoverSkipsNonNativeChannel pins the whole chain: an
// upstream 4xx on the native channel triggers a retry, the retry must skip the
// non-native channel without sending it a request, and the client receives the
// protocol-unsupported sentinel instead.
func TestRelayResponsesFailoverSkipsNonNativeChannel(t *testing.T) {
	db := setupChannelControllerTestDB(t)
	configureResponsesReadBodyRetryRelay(t)
	disableResponsesProtocolConversionPolicy(t)

	var openaiCalls atomic.Int32
	var anthropicCalls atomic.Int32
	openaiUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		openaiCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":{"message":"channel quota exhausted","type":"insufficient_quota"}}`))
	}))
	defer openaiUpstream.Close()
	anthropicUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		anthropicCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":"resp_should_not_happen","object":"response","output":[],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`))
	}))
	defer anthropicUpstream.Close()

	anthropic, openaiChannel := seedProtocolGateChannels(t, db, 10, 20, anthropicUpstream.URL)
	require.Equal(t, anthropic.Id, 5101)
	openaiChannel.BaseURL = &openaiUpstream.URL
	require.NoError(t, db.Save(openaiChannel).Error)
	seedProtocolGateBilling(t, db)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(protocolGateResponsesBody()))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set("relay_mode", relayconstant.RelayModeResponses)
	common.SetContextKey(ctx, constant.ContextKeyUserId, 1)
	common.SetContextKey(ctx, constant.ContextKeyUserGroup, "default")
	common.SetContextKey(ctx, constant.ContextKeyUsingGroup, "default")
	common.SetContextKey(ctx, constant.ContextKeyTokenGroup, "default")
	common.SetContextKey(ctx, constant.ContextKeyTokenId, 1)
	common.SetContextKey(ctx, constant.ContextKeyTokenKey, "test-token-1")
	common.SetContextKey(ctx, constant.ContextKeyUserSetting, dto.UserSetting{
		AcceptUnsetRatioModel: true,
		BillingPreference:     "wallet_only",
	})
	require.Nil(t, middleware.SetupContextForSelectedChannel(ctx, openaiChannel, responsesProtocolGateModel))

	Relay(ctx, types.RelayFormatOpenAIResponses)

	require.Equal(t, http.StatusServiceUnavailable, recorder.Code)
	require.Equal(t, int32(1), openaiCalls.Load(), "the native channel must be attempted once")
	require.Zero(t, anthropicCalls.Load(), "the non-native channel must never receive the request")
	require.Equal(t, []string{"5102"}, ctx.GetStringSlice("use_channel"))
	skips, ok := common.GetContextKeyType[[]dto.ResponsesRoutingChannelSkip](ctx, constant.ContextKeyResponsesRoutingChannelSkips)
	require.True(t, ok)
	require.Contains(t, skips, dto.ResponsesRoutingChannelSkip{ChannelID: 5101, Reason: responsesRoutingChannelSkipReasonUnsupportedResponsesProtocol})
	require.Contains(t, recorder.Body.String(), "responses protocol unsupported by channel type")
	require.NotContains(t, recorder.Body.String(), "test-key")
	requireResponsesReadBodyRetryQuotaRestored(t, db)
}

func protocolGateResponsesBody() string {
	return `{"model":"` + responsesProtocolGateModel + `","input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"ping"}]}]}`
}

func seedProtocolGateBilling(t *testing.T, db *gorm.DB) {
	t.Helper()
	require.NoError(t, db.AutoMigrate(&model.Token{}))
	require.NoError(t, db.Create(&model.User{
		Id:       1,
		Username: "responses-protocol-gate-user",
		Password: "test-password",
		Quota:    1_000_000,
		Group:    "default",
		Status:   common.UserStatusEnabled,
	}).Error)
	require.NoError(t, db.Create(&model.Token{
		Id:          1,
		UserId:      1,
		Key:         "test-token-1",
		Name:        "responses-protocol-gate-token",
		Status:      common.TokenStatusEnabled,
		ExpiredTime: -1,
		RemainQuota: 1_000_000,
		Group:       "default",
	}).Error)
}
