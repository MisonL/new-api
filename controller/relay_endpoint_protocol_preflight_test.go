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
	relaychannel "github.com/QuantumNous/new-api/relay/channel"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	system_setting "github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func protocolGateEmbeddingBody() string {
	return `{"model":"` + responsesProtocolGateModel + `","input":["hello"]}`
}

func protocolGateEmbeddingResponse() string {
	return `{"object":"list","data":[{"object":"embedding","index":0,"embedding":[0.1,0.2],"model":"` + responsesProtocolGateModel + `"}],"model":"` + responsesProtocolGateModel + `","usage":{"prompt_tokens":1,"total_tokens":1}}`
}

func newProtocolGateRelayContext(t *testing.T, path string, body string, initialChannel *model.Channel, relayMode int) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set("relay_mode", relayMode)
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
	require.Nil(t, middleware.SetupContextForSelectedChannel(ctx, initialChannel, responsesProtocolGateModel))
	return ctx, recorder
}

func newEmbeddingUpstream(t *testing.T, calls *atomic.Int32) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(protocolGateEmbeddingResponse()))
	}))
	t.Cleanup(server.Close)
	return server
}

func configureEndpointProtocolRelay(t *testing.T) {
	t.Helper()
	previousErrorLogEnabled := constant.ErrorLogEnabled
	previousCountToken := constant.CountToken
	constant.ErrorLogEnabled = false
	constant.CountToken = false
	previousFetchSetting := *system_setting.GetFetchSetting()
	system_setting.GetFetchSetting().EnableSSRFProtection = false
	service.InitHttpClient()
	t.Cleanup(func() {
		constant.ErrorLogEnabled = previousErrorLogEnabled
		constant.CountToken = previousCountToken
		*system_setting.GetFetchSetting() = previousFetchSetting
		service.InitHttpClient()
	})
}

func seedProtocolGateChannelAtPriority(t *testing.T, db *gorm.DB, id int, channelType int, priority int64, baseURL string) *model.Channel {
	t.Helper()
	channel := newProtocolGateChannel(id, channelType)
	channel.Priority = &priority
	if baseURL != "" {
		channel.BaseURL = &baseURL
	}
	seedProtocolGateChannel(t, db, channel)
	return channel
}

// TestEmbeddingFailoverSkipsProtocolIncompatibleChannel pins the whole chain:
// a channel whose protocol cannot convert the endpoint fails locally, the
// request moves to a compatible channel, and the client receives a normal
// embedding response. The incompatible upstream must never be called.
func TestEmbeddingFailoverSkipsProtocolIncompatibleChannel(t *testing.T) {
	db := setupChannelControllerTestDB(t)
	disableResponsesProtocolConversionPolicy(t)
	configureEndpointProtocolRelay(t)
	seedProtocolGateBilling(t, db)

	var anthropicCalls atomic.Int32
	anthropicUpstream := newEmbeddingUpstream(t, &anthropicCalls)
	var openaiCalls atomic.Int32
	openaiUpstream := newEmbeddingUpstream(t, &openaiCalls)

	anthropic := seedProtocolGateChannelAtPriority(t, db, 6101, constant.ChannelTypeAnthropic, 20, anthropicUpstream.URL)
	openaiChannel := seedProtocolGateChannelAtPriority(t, db, 6102, constant.ChannelTypeOpenAI, 10, openaiUpstream.URL)

	ctx, recorder := newProtocolGateRelayContext(t, "/v1/embeddings", protocolGateEmbeddingBody(), anthropic, relayconstant.RelayModeEmbeddings)
	Relay(ctx, types.RelayFormatEmbedding)

	require.Equal(t, http.StatusOK, recorder.Code)
	require.Zero(t, anthropicCalls.Load(), "the protocol-incompatible channel must never receive the request")
	require.Equal(t, int32(1), openaiCalls.Load(), "the compatible channel must serve the request")
	require.Equal(t, []string{"6101", "6102"}, ctx.GetStringSlice("use_channel"))
	require.Equal(t, openaiChannel.Id, 6102)
}

// TestEmbeddingFailoverAdvancesPastIncompatiblePriorityLayers proves the retry
// budget is not consumed by protocol-incompatible layers: four incompatible
// priority layers sit above the compatible channel while RetryTimes is 3.
func TestEmbeddingFailoverAdvancesPastIncompatiblePriorityLayers(t *testing.T) {
	db := setupChannelControllerTestDB(t)
	disableResponsesProtocolConversionPolicy(t)
	configureEndpointProtocolRelay(t)
	seedProtocolGateBilling(t, db)

	var anthropicCalls atomic.Int32
	anthropicUpstream := newEmbeddingUpstream(t, &anthropicCalls)
	var openaiCalls atomic.Int32
	openaiUpstream := newEmbeddingUpstream(t, &openaiCalls)

	priorities := []int64{40, 30, 20, 10}
	var incompatible []*model.Channel
	for index, priority := range priorities {
		incompatible = append(incompatible, seedProtocolGateChannelAtPriority(t, db, 6201+index, constant.ChannelTypeAnthropic, priority, anthropicUpstream.URL))
	}
	compatible := seedProtocolGateChannelAtPriority(t, db, 6210, constant.ChannelTypeOpenAI, 0, openaiUpstream.URL)

	ctx, recorder := newProtocolGateRelayContext(t, "/v1/embeddings", protocolGateEmbeddingBody(), incompatible[0], relayconstant.RelayModeEmbeddings)
	Relay(ctx, types.RelayFormatEmbedding)

	require.Equal(t, http.StatusOK, recorder.Code, "four incompatible layers must not exhaust the retry budget")
	require.Zero(t, anthropicCalls.Load())
	require.Equal(t, int32(1), openaiCalls.Load())
	require.Len(t, ctx.GetStringSlice("use_channel"), 5)
	require.Contains(t, ctx.GetStringSlice("use_channel"), "6210")
	require.Equal(t, compatible.Id, 6210)
}

// TestEmbeddingAllIncompatibleChannelsTerminateWithProtocolError pins the
// terminal error: no compatible channel exists, so the client gets the
// explicit protocol error instead of a generic "no available channel" text.
func TestEmbeddingAllIncompatibleChannelsTerminateWithProtocolError(t *testing.T) {
	db := setupChannelControllerTestDB(t)
	disableResponsesProtocolConversionPolicy(t)
	configureEndpointProtocolRelay(t)
	seedProtocolGateBilling(t, db)

	var anthropicCalls atomic.Int32
	anthropicUpstream := newEmbeddingUpstream(t, &anthropicCalls)
	first := seedProtocolGateChannelAtPriority(t, db, 6301, constant.ChannelTypeAnthropic, 20, anthropicUpstream.URL)
	seedProtocolGateChannelAtPriority(t, db, 6302, constant.ChannelTypeAnthropic, 10, anthropicUpstream.URL)

	ctx, recorder := newProtocolGateRelayContext(t, "/v1/embeddings", protocolGateEmbeddingBody(), first, relayconstant.RelayModeEmbeddings)
	Relay(ctx, types.RelayFormatEmbedding)

	require.Equal(t, http.StatusServiceUnavailable, recorder.Code)
	require.Contains(t, recorder.Body.String(), "does not support the /v1/embeddings endpoint")
	require.Zero(t, anthropicCalls.Load())
	require.Len(t, ctx.GetStringSlice("use_channel"), 2)
}

// TestRerankFailoverSkipsProtocolIncompatibleChannel covers the second
// sentinel (service.ErrProtocolConversionUnsupported) through the same path.
func TestRerankFailoverSkipsProtocolIncompatibleChannel(t *testing.T) {
	db := setupChannelControllerTestDB(t)
	disableResponsesProtocolConversionPolicy(t)
	configureEndpointProtocolRelay(t)
	seedProtocolGateBilling(t, db)

	var anthropicCalls atomic.Int32
	anthropicServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		anthropicCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer anthropicServer.Close()
	var openaiCalls atomic.Int32
	openaiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		openaiCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[{"index":0,"relevance_score":0.9}],"usage":{"total_tokens":1}}`))
	}))
	defer openaiServer.Close()

	anthropic := seedProtocolGateChannelAtPriority(t, db, 6401, constant.ChannelTypeAnthropic, 20, anthropicServer.URL)
	seedProtocolGateChannelAtPriority(t, db, 6402, constant.ChannelTypeOpenAI, 10, openaiServer.URL)

	body := `{"model":"` + responsesProtocolGateModel + `","query":"q","documents":["d"]}`
	ctx, recorder := newProtocolGateRelayContext(t, "/v1/rerank", body, anthropic, relayconstant.RelayModeRerank)
	Relay(ctx, types.RelayFormatRerank)

	require.Equal(t, http.StatusOK, recorder.Code)
	require.Zero(t, anthropicCalls.Load())
	require.Equal(t, int32(1), openaiCalls.Load())
	require.Equal(t, []string{"6401", "6402"}, ctx.GetStringSlice("use_channel"))
}

// TestRerankPassThroughBypassesProtocolGate proves a channel-level
// pass-through body skips the conversion, so the raw body reaches the selected
// channel instead of the conversion sentinel.
func TestRerankPassThroughBypassesProtocolGate(t *testing.T) {
	db := setupChannelControllerTestDB(t)
	disableResponsesProtocolConversionPolicy(t)
	configureEndpointProtocolRelay(t)
	seedProtocolGateBilling(t, db)

	var anthropicCalls atomic.Int32
	anthropicServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		anthropicCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer anthropicServer.Close()
	anthropic := seedProtocolGateChannelAtPriority(t, db, 6601, constant.ChannelTypeAnthropic, 20, anthropicServer.URL)

	body := `{"model":"` + responsesProtocolGateModel + `","query":"q","documents":["d"]}`
	ctx, recorder := newProtocolGateRelayContext(t, "/v1/rerank", body, anthropic, relayconstant.RelayModeRerank)
	common.SetContextKey(ctx, constant.ContextKeyChannelSetting, dto.ChannelSettings{PassThroughBodyEnabled: true})
	Relay(ctx, types.RelayFormatRerank)

	require.Equal(t, int32(1), anthropicCalls.Load(), "pass-through must send the request to the selected channel")
	require.NotContains(t, recorder.Body.String(), "cannot be converted to the native Claude Messages API")
}

// TestEmbeddingSpecificChannelFailsExplicitly pins the pinned-channel
// boundary: a specific channel id must not be silently replaced by another
// channel, even when its protocol cannot serve the endpoint.
func TestEmbeddingSpecificChannelFailsExplicitly(t *testing.T) {
	db := setupChannelControllerTestDB(t)
	disableResponsesProtocolConversionPolicy(t)
	configureEndpointProtocolRelay(t)
	seedProtocolGateBilling(t, db)

	var anthropicCalls atomic.Int32
	anthropicUpstream := newEmbeddingUpstream(t, &anthropicCalls)
	anthropic := seedProtocolGateChannelAtPriority(t, db, 6701, constant.ChannelTypeAnthropic, 20, anthropicUpstream.URL)
	seedProtocolGateChannelAtPriority(t, db, 6702, constant.ChannelTypeOpenAI, 10, anthropicUpstream.URL)

	ctx, recorder := newProtocolGateRelayContext(t, "/v1/embeddings", protocolGateEmbeddingBody(), anthropic, relayconstant.RelayModeEmbeddings)
	ctx.Set("specific_channel_id", "6701")
	Relay(ctx, types.RelayFormatEmbedding)

	require.Equal(t, http.StatusServiceUnavailable, recorder.Code)
	require.Contains(t, recorder.Body.String(), "does not support the /v1/embeddings endpoint")
	require.Zero(t, anthropicCalls.Load())
	require.Equal(t, []string{"6701"}, ctx.GetStringSlice("use_channel"))
}
func TestEndpointProtocolUnsupportedClassification(t *testing.T) {
	channelErr := relaychannel.EndpointUnsupportedError("the native Claude Messages protocol", "/v1/embeddings")
	require.True(t, relay.IsEndpointProtocolUnsupported(channelErr))

	rerankErr := errors.New("wrapper")
	require.False(t, relay.IsEndpointProtocolUnsupported(rerankErr))

	apiErr, ok := relay.EndpointProtocolUnsupportedAPIError(channelErr)
	require.True(t, ok)
	require.Equal(t, types.ErrorCodeChannelModelMappedError, apiErr.GetErrorCode())
	require.Equal(t, http.StatusServiceUnavailable, apiErr.StatusCode)
	require.False(t, types.IsSkipRetryError(apiErr))
	require.True(t, isProtocolIncompatibleSkip(apiErr))
	require.True(t, errors.Is(apiErr, relaychannel.ErrEndpointProtocolUnsupported))

	decision := service.ClassifyChannelHealthFailure(nil, nil, apiErr)
	require.Equal(t, service.ChannelHealthFailureClassIgnore, decision.Class)
	require.Equal(t, "retry", decision.RequestRetry)
	require.Equal(t, "allow", decision.AutoBanAction)
	require.False(t, service.ShouldExcludeChannelForRetry(apiErr), "a local protocol mismatch must not exclude the channel from health selection")
}
