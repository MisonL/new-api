package controller

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/sjson"
	"gorm.io/gorm"
)

const responsesReadBodyRetryModel = "responses-read-body-retry-integration-test"

func TestRelayRetriesResponsesAfterUnreadableUpstreamBodyBeforeDownstreamWrite(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := setupChannelControllerTestDB(t)
	configureResponsesReadBodyRetryRelay(t)

	var firstCalls atomic.Int32
	var secondCalls atomic.Int32
	firstUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		firstCalls.Add(1)
		writeTruncatedResponsesBody(w)
	}))
	defer firstUpstream.Close()
	secondUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		secondCalls.Add(1)
		writeSuccessfulResponsesBody(w)
	}))
	defer secondUpstream.Close()

	first, second := seedResponsesReadBodyRetryChannels(t, db, firstUpstream.URL, secondUpstream.URL)
	ctx, recorder := newResponsesReadBodyRetryContext(t, first, context.Background(), visibleResponsesReadBodyRetryRequest())

	Relay(ctx, types.RelayFormatOpenAIResponses)

	require.Equal(t, http.StatusOK, recorder.Code)
	require.Equal(t, int32(1), firstCalls.Load())
	require.Equal(t, int32(1), secondCalls.Load())
	require.Equal(t, []string{"4101", "4102"}, ctx.GetStringSlice("use_channel"))
	require.JSONEq(t, successfulResponsesBody, stripUsageDetailObjects(recorder.Body.String()))
	require.False(t, relaycommon.IsResponsesOpaqueEncryptedReplay(ctx))
	require.Equal(t, second.Id, common.GetContextKeyInt(ctx, constant.ContextKeyChannelId))
}

// An unreadable upstream body is a transport-class failure: the opaque replay
// payload never completed at the first upstream, so its sealed state was not
// consumed and a cross-channel retry is safe. This deliberately replaces the
// previous blanket no-retry invariant for opaque replay requests.
func TestRelayRetriesOpaqueResponsesAfterUnreadableUpstreamBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := setupChannelControllerTestDB(t)
	configureResponsesReadBodyRetryRelay(t)

	var firstCalls atomic.Int32
	var secondCalls atomic.Int32
	firstUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		firstCalls.Add(1)
		writeTruncatedResponsesBody(w)
	}))
	defer firstUpstream.Close()
	secondUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		secondCalls.Add(1)
		writeSuccessfulResponsesBody(w)
	}))
	defer secondUpstream.Close()

	first, second := seedResponsesReadBodyRetryChannels(t, db, firstUpstream.URL, secondUpstream.URL)
	first.SetOtherSettings(dto.ChannelOtherSettings{
		ResponsesUpstreamProfile: dto.ResponsesUpstreamProfileOfficialNewAPI,
	})
	require.NoError(t, db.Save(first).Error)
	ctx, recorder := newResponsesReadBodyRetryContext(t, first, context.Background(), opaqueResponsesReadBodyRetryRequest())

	Relay(ctx, types.RelayFormatOpenAIResponses)

	require.Equal(t, http.StatusOK, recorder.Code)
	require.Equal(t, int32(1), firstCalls.Load())
	require.Equal(t, int32(1), secondCalls.Load())
	require.Equal(t, []string{"4101", "4102"}, ctx.GetStringSlice("use_channel"))
	require.True(t, relaycommon.IsResponsesOpaqueEncryptedReplay(ctx))
	require.Empty(t, common.GetContextKeyString(ctx, constant.ContextKey("responses_encrypted_reasoning_replay_retry_action")),
		"a transport retry must not record the suppressed marker")
	require.JSONEq(t, successfulResponsesBody, stripUsageDetailObjects(recorder.Body.String()))
	require.Equal(t, second.Id, common.GetContextKeyInt(ctx, constant.ContextKeyChannelId))
}

func TestRelayDoesNotRetryOpaqueResponsesAfterContentRejection(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := setupChannelControllerTestDB(t)
	configureResponsesReadBodyRetryRelay(t)

	var firstCalls atomic.Int32
	var secondCalls atomic.Int32
	firstUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		firstCalls.Add(1)
		writeResponsesEncryptedContentRejection(w)
	}))
	defer firstUpstream.Close()
	secondUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		secondCalls.Add(1)
		writeSuccessfulResponsesBody(w)
	}))
	defer secondUpstream.Close()

	first, _ := seedResponsesReadBodyRetryChannels(t, db, firstUpstream.URL, secondUpstream.URL)
	first.SetOtherSettings(dto.ChannelOtherSettings{
		ResponsesUpstreamProfile: dto.ResponsesUpstreamProfileOfficialNewAPI,
	})
	require.NoError(t, db.Save(first).Error)
	ctx, recorder := newResponsesReadBodyRetryContext(t, first, context.Background(), opaqueResponsesReadBodyRetryRequest())

	Relay(ctx, types.RelayFormatOpenAIResponses)

	require.Equal(t, http.StatusBadRequest, recorder.Code)
	require.Equal(t, int32(1), firstCalls.Load())
	require.Zero(t, secondCalls.Load(), "content rejections must not retry across channels")
	require.Equal(t, []string{"4101"}, ctx.GetStringSlice("use_channel"))
	require.Equal(t, "suppressed_cross_channel", common.GetContextKeyString(ctx, constant.ContextKey("responses_encrypted_reasoning_replay_retry_action")))
}

func TestRelayDoesNotRetryOpaqueResponsesAfterUpstreamRateLimit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := setupChannelControllerTestDB(t)
	configureResponsesReadBodyRetryRelay(t)

	var firstCalls atomic.Int32
	var secondCalls atomic.Int32
	firstUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		firstCalls.Add(1)
		writeResponsesRateLimit(w)
	}))
	defer firstUpstream.Close()
	secondUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		secondCalls.Add(1)
		writeSuccessfulResponsesBody(w)
	}))
	defer secondUpstream.Close()

	first, _ := seedResponsesReadBodyRetryChannels(t, db, firstUpstream.URL, secondUpstream.URL)
	first.SetOtherSettings(dto.ChannelOtherSettings{
		ResponsesUpstreamProfile: dto.ResponsesUpstreamProfileOfficialNewAPI,
	})
	require.NoError(t, db.Save(first).Error)
	ctx, recorder := newResponsesReadBodyRetryContext(t, first, context.Background(), opaqueResponsesReadBodyRetryRequest())

	Relay(ctx, types.RelayFormatOpenAIResponses)

	require.Equal(t, http.StatusTooManyRequests, recorder.Code)
	require.Equal(t, int32(1), firstCalls.Load())
	require.Zero(t, secondCalls.Load(), "rate limits must not retry opaque replay across channels")
	require.Equal(t, "suppressed_cross_channel", common.GetContextKeyString(ctx, constant.ContextKey("responses_encrypted_reasoning_replay_retry_action")))
}

func TestRelayDoesNotRetryUnreadableUpstreamBodyAfterClientCancellation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := setupChannelControllerTestDB(t)
	configureResponsesReadBodyRetryRelay(t)

	var firstCalls atomic.Int32
	var secondCalls atomic.Int32
	firstStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	var releaseOnce sync.Once
	unblockFirst := func() {
		releaseOnce.Do(func() {
			close(releaseFirst)
		})
	}
	t.Cleanup(unblockFirst)
	firstUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		firstCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", "512")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":"resp_partial"`))
		w.(http.Flusher).Flush()
		close(firstStarted)
		<-releaseFirst
	}))
	defer firstUpstream.Close()
	secondUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		secondCalls.Add(1)
		writeSuccessfulResponsesBody(w)
	}))
	defer secondUpstream.Close()

	first, _ := seedResponsesReadBodyRetryChannels(t, db, firstUpstream.URL, secondUpstream.URL)
	requestContext, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	ctx, recorder := newResponsesReadBodyRetryContext(t, first, requestContext, visibleResponsesReadBodyRetryRequest())
	relayDone := make(chan struct{})
	go func() {
		Relay(ctx, types.RelayFormatOpenAIResponses)
		close(relayDone)
	}()

	select {
	case <-firstStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("first upstream request did not start")
	}
	cancel()
	unblockFirst()
	select {
	case <-relayDone:
	case <-time.After(2 * time.Second):
		t.Fatal("relay did not finish after upstream body closed")
	}

	require.GreaterOrEqual(t, recorder.Code, http.StatusInternalServerError)
	require.Equal(t, int32(1), firstCalls.Load())
	require.Zero(t, secondCalls.Load())
	require.Equal(t, []string{"4101"}, ctx.GetStringSlice("use_channel"))
	requireResponsesReadBodyRetryQuotaRestored(t, db)
}

func configureResponsesReadBodyRetryRelay(t *testing.T) {
	t.Helper()
	previousRetryTimes := common.RetryTimes
	previousErrorLogEnabled := constant.ErrorLogEnabled
	previousCountToken := constant.CountToken
	common.RetryTimes = 1
	constant.ErrorLogEnabled = false
	constant.CountToken = false
	previousFetchSetting := *system_setting.GetFetchSetting()
	system_setting.GetFetchSetting().EnableSSRFProtection = false
	service.InitHttpClient()
	t.Cleanup(func() {
		common.RetryTimes = previousRetryTimes
		constant.ErrorLogEnabled = previousErrorLogEnabled
		constant.CountToken = previousCountToken
		*system_setting.GetFetchSetting() = previousFetchSetting
		service.InitHttpClient()
	})
}

func seedResponsesReadBodyRetryChannels(t *testing.T, db *gorm.DB, firstURL string, secondURL string) (*model.Channel, *model.Channel) {
	t.Helper()
	require.NoError(t, db.AutoMigrate(&model.Token{}))
	priority := int64(10)
	weight := uint(1)
	autoBan := 0
	channels := []*model.Channel{
		{
			Id:       4101,
			Name:     "responses-read-body-first",
			Key:      "test-key-4101",
			Type:     constant.ChannelTypeOpenAI,
			Status:   common.ChannelStatusEnabled,
			Group:    "default",
			Models:   responsesReadBodyRetryModel,
			BaseURL:  &firstURL,
			Priority: &priority,
			Weight:   &weight,
			AutoBan:  &autoBan,
		},
		{
			Id:       4102,
			Name:     "responses-read-body-second",
			Key:      "test-key-4102",
			Type:     constant.ChannelTypeOpenAI,
			Status:   common.ChannelStatusEnabled,
			Group:    "default",
			Models:   responsesReadBodyRetryModel,
			BaseURL:  &secondURL,
			Priority: &priority,
			Weight:   &weight,
			AutoBan:  &autoBan,
		},
	}
	for _, channel := range channels {
		require.NoError(t, db.Create(channel).Error)
		require.NoError(t, db.Create(&model.Ability{
			Group:     "default",
			Model:     responsesReadBodyRetryModel,
			ChannelId: channel.Id,
			Enabled:   true,
			Priority:  channel.Priority,
			Weight:    *channel.Weight,
		}).Error)
	}
	require.Contains(t, model.GetGroupEnabledModels("default"), responsesReadBodyRetryModel)
	require.NoError(t, db.Create(&model.User{
		Id:       1,
		Username: "responses-read-body-retry-user",
		Password: "test-password",
		Quota:    1_000_000,
		Group:    "default",
		Status:   common.UserStatusEnabled,
	}).Error)
	require.NoError(t, db.Create(&model.Token{
		Id:          1,
		UserId:      1,
		Key:         "test-token-1",
		Name:        "responses-read-body-retry-token",
		Status:      common.TokenStatusEnabled,
		ExpiredTime: -1,
		RemainQuota: 1_000_000,
		Group:       "default",
	}).Error)
	return channels[0], channels[1]
}

func newResponsesReadBodyRetryContext(t *testing.T, selectedChannel *model.Channel, requestContext context.Context, body string) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequestWithContext(requestContext, http.MethodPost, "/v1/responses", strings.NewReader(body))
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
	setupErr := middleware.SetupContextForSelectedChannel(ctx, selectedChannel, responsesReadBodyRetryModel)
	if setupErr != nil {
		t.Fatalf("set selected channel: status=%d code=%q error=%q", setupErr.StatusCode, setupErr.GetErrorCode(), setupErr.Error())
	}
	return ctx, recorder
}

func requireResponsesReadBodyRetryQuotaRestored(t *testing.T, db *gorm.DB) {
	t.Helper()
	require.Eventually(t, func() bool {
		var user model.User
		var token model.Token
		if err := db.First(&user, 1).Error; err != nil {
			return false
		}
		if err := db.First(&token, 1).Error; err != nil {
			return false
		}
		return user.Quota == 1_000_000 && token.RemainQuota == 1_000_000
	}, time.Second, 10*time.Millisecond, "asynchronous billing refund did not finish before test cleanup")
}

func writeTruncatedResponsesBody(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", "512")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"id":"resp_truncated"`))
}

func writeSuccessfulResponsesBody(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(successfulResponsesBody))
}

func writeResponsesEncryptedContentRejection(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	_, _ = w.Write([]byte(`{"error":{"message":"Invalid 'input[0].encrypted_content': failed to decrypt","type":"invalid_request_error","param":"input[0].encrypted_content","code":null}}`))
}

func writeResponsesRateLimit(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusTooManyRequests)
	_, _ = w.Write([]byte(`{"error":{"message":"rate limit exceeded","type":"rate_limit_error","code":"rate_limit_exceeded"}}`))
}

func visibleResponsesReadBodyRetryRequest() string {
	return `{"model":"` + responsesReadBodyRetryModel + `","input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"ping"}]}]}`
}

func opaqueResponsesReadBodyRetryRequest() string {
	return `{"model":"` + responsesReadBodyRetryModel + `","input":[{"type":"reasoning","encrypted_content":"opaque-state"}]}`
}

const successfulResponsesBody = `{"id":"resp_ok","object":"response","model":"responses-read-body-retry-integration-test","output":[],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`

// stripUsageDetailObjects removes the usage token-detail objects the gateway
// now guarantees on forwarded Responses bodies, so the pass-through assertion
// compares the upstream bytes the gateway did not rewrite.
func stripUsageDetailObjects(body string) string {
	stripped, _ := sjson.Delete(body, "usage.output_tokens_details")
	stripped, _ = sjson.Delete(stripped, "usage.input_tokens_details")
	return stripped
}

func TestIsOpaqueEncryptedReplayRetryableTransportFailure(t *testing.T) {
	tests := []struct {
		name string
		err  *types.NewAPIError
		want bool
	}{
		{
			name: "interrupted body read counts",
			err:  types.NewErrorWithStatusCode(io.ErrUnexpectedEOF, types.ErrorCodeReadResponseBodyFailed, http.StatusInternalServerError),
			want: true,
		},
		{
			name: "502 counts",
			err:  types.NewErrorWithStatusCode(errors.New("bad gateway"), types.ErrorCodeBadResponseStatusCode, http.StatusBadGateway),
			want: true,
		},
		{
			name: "503 counts",
			err:  types.NewErrorWithStatusCode(errors.New("service unavailable"), types.ErrorCodeBadResponseStatusCode, http.StatusServiceUnavailable),
			want: true,
		},
		{
			name: "504 counts",
			err:  types.NewErrorWithStatusCode(errors.New("gateway timeout"), types.ErrorCodeBadResponseStatusCode, http.StatusGatewayTimeout),
			want: true,
		},
		{
			name: "524 counts",
			err:  types.NewErrorWithStatusCode(errors.New("cloudflare timeout"), types.ErrorCodeBadResponseStatusCode, 524),
			want: true,
		},
		{
			name: "pre-connection failure stays non-retryable without a send-stage signal",
			err:  types.NewErrorWithStatusCode(errors.New("dial tcp 10.0.0.8:443: connect: connection refused"), types.ErrorCodeDoRequestFailed, http.StatusInternalServerError),
			want: false,
		},
		{
			name: "400 content rejection does not count",
			err:  types.NewErrorWithStatusCode(errors.New("encrypted_content invalid"), types.ErrorCodeBadResponseStatusCode, http.StatusBadRequest),
			want: false,
		},
		{
			name: "429 does not count",
			err:  types.NewErrorWithStatusCode(errors.New("rate limited"), types.ErrorCodeBadResponseStatusCode, http.StatusTooManyRequests),
			want: false,
		},
		{
			name: "500 does not count",
			err:  types.NewErrorWithStatusCode(errors.New("upstream exploded"), types.ErrorCodeBadResponseStatusCode, http.StatusInternalServerError),
			want: false,
		},
		{
			name: "nil does not count",
			err:  nil,
			want: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, isOpaqueEncryptedReplayRetryableTransportFailure(tc.err))
			require.Equal(t, tc.want, shouldRetryOpaqueEncryptedReplayAfterTransportFailure(nil, tc.err, 1))
		})
	}
}
