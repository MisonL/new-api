package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// A protocol-incompatible channel can be skipped even when the auto-group
// selector just reset the retry counter between attempts (cross-group retry
// with RetryTimes=0). The skip compensation must not leave a negative retry
// index or waste the only priority advance: the request must still reach the
// compatible lower-priority channel.
//
// noInitialChannelRelayContext builds a relay context without a distributor
// pre-selected channel so getChannel runs its selection loop.
func noInitialChannelRelayContext(t *testing.T, path string, body string, relayMode int) (*gin.Context, *httptest.ResponseRecorder) {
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
	common.SetContextKey(ctx, constant.ContextKeyTokenGroup, "auto")
	common.SetContextKey(ctx, constant.ContextKeyTokenCrossGroupRetry, true)
	common.SetContextKey(ctx, constant.ContextKeyTokenId, 1)
	common.SetContextKey(ctx, constant.ContextKeyTokenKey, "test-token-1")
	common.SetContextKey(ctx, constant.ContextKeyOriginalModel, responsesProtocolGateModel)
	common.SetContextKey(ctx, constant.ContextKeyUserSetting, dto.UserSetting{
		AcceptUnsetRatioModel: true,
		BillingPreference:     "wallet_only",
	})
	return ctx, recorder
}

func TestEmbeddingFailoverSurvivesCrossGroupRetryReset(t *testing.T) {
	db := setupChannelControllerTestDB(t)
	disableResponsesProtocolConversionPolicy(t)
	configureEndpointProtocolRelay(t)
	seedProtocolGateBilling(t, db)

	previousRetryTimes := common.RetryTimes
	common.RetryTimes = 0
	t.Cleanup(func() { common.RetryTimes = previousRetryTimes })

	var anthropicCalls atomic.Int32
	anthropicUpstream := newEmbeddingUpstream(t, &anthropicCalls)
	var openaiCalls atomic.Int32
	openaiUpstream := newEmbeddingUpstream(t, &openaiCalls)

	seedProtocolGateChannelAtPriority(t, db, 6901, constant.ChannelTypeAnthropic, 20, anthropicUpstream.URL)
	seedProtocolGateChannelAtPriority(t, db, 6902, constant.ChannelTypeOpenAI, 10, openaiUpstream.URL)

	ctx, recorder := noInitialChannelRelayContext(t, "/v1/embeddings", protocolGateEmbeddingBody(), relayconstant.RelayModeEmbeddings)
	Relay(ctx, types.RelayFormatEmbedding)

	require.Equal(t, http.StatusOK, recorder.Code)
	// 钉选定渠顺序：先选高优先级 6901 并因协议不兼容跳过，再转移 6902。
	require.Equal(t, []string{"6901", "6902"}, ctx.GetStringSlice("use_channel"))
	require.Zero(t, anthropicCalls.Load())
	require.Equal(t, int32(1), openaiCalls.Load())
}
