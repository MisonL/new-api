package controller

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func promptLimitTestChannel(limit int) *model.Channel {
	channel := &model.Channel{Id: 9101, Name: "prompt-limit-probe"}
	channel.SetOtherSettings(dto.ChannelOtherSettings{MaxPromptTokens: limit})
	return channel
}

func promptLimitTestInfo(estimate int) *relaycommon.RelayInfo {
	info := &relaycommon.RelayInfo{}
	info.SetEstimatePromptTokens(estimate)
	return info
}

func TestChannelPromptTokenLimitExceeded(t *testing.T) {
	tests := []struct {
		name     string
		info     *relaycommon.RelayInfo
		channel  *model.Channel
		wantSkip bool
		wantCap  int
	}{
		{name: "nil info", info: nil, channel: promptLimitTestChannel(100)},
		{name: "nil channel", info: promptLimitTestInfo(500), channel: nil},
		{name: "guard disabled", info: promptLimitTestInfo(500), channel: promptLimitTestChannel(0)},
		{name: "unknown estimate", info: promptLimitTestInfo(0), channel: promptLimitTestChannel(100), wantCap: 100},
		{name: "at the limit does not skip", info: promptLimitTestInfo(100), channel: promptLimitTestChannel(100), wantCap: 100},
		{name: "below the limit does not skip", info: promptLimitTestInfo(99), channel: promptLimitTestChannel(100), wantCap: 100},
		{name: "above the limit skips", info: promptLimitTestInfo(101), channel: promptLimitTestChannel(100), wantSkip: true, wantCap: 100},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cap, _, skip := channelPromptTokenLimitExceeded(tc.info, tc.channel)
			require.Equal(t, tc.wantSkip, skip)
			require.Equal(t, tc.wantCap, cap)
		})
	}
}

func TestPinnedChannelPromptTokenLimitError(t *testing.T) {
	channel := promptLimitTestChannel(100)
	err := pinnedChannelPromptTokenLimitError(channel, 100, 250)
	require.NotNil(t, err)
	require.Equal(t, http.StatusBadRequest, err.StatusCode)
	require.Contains(t, err.Error(), "#9101")
	require.Contains(t, err.Error(), "100")
	require.Contains(t, err.Error(), "250")
	require.True(t, types.IsSkipRetryError(err))
}

func TestLogChannelPromptTokenLimitSkipRecordsRoutingSkipOncePerRequest(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	channel := &model.Channel{Id: 990002, Name: "prompt-limit-skip-probe"}
	channel.SetOtherSettings(dto.ChannelOtherSettings{MaxPromptTokens: 100})

	logChannelPromptTokenLimitSkip(ctx, channel, 100, 250)
	counts := service.SnapshotResponsesChannelSkipCounts(990002)
	require.Len(t, counts, 1)
	require.Equal(t, "max_prompt_tokens_exceeded", counts[0].Reason)
	require.EqualValues(t, 1, counts[0].Count)

	// A retry re-evaluating the same channel within the same request must not
	// double count the skip in the routing trace and 24h counters.
	logChannelPromptTokenLimitSkip(ctx, channel, 100, 250)
	counts = service.SnapshotResponsesChannelSkipCounts(990002)
	require.Len(t, counts, 1)
	require.EqualValues(t, 1, counts[0].Count)
}

func TestExcludeChannelForRequestRecordsChannelWideExclusion(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	const group, modelName, channelID = "default", "mock-model", 990003

	excludeChannelForRequest(ctx, group, modelName, channelID)

	require.Contains(t, ctx.GetStringSlice("use_channel"), "990003")
	// The channel-wide exclusion must already be recorded: excluding the same
	// channel again is a no-op. A channel that later becomes retryable for a
	// credential-scoped health decision must not be selectable again solely
	// because the skip relied on use_channel.
	require.False(t, service.ExcludeChannelHealthSelection(ctx, group, modelName, channelID))
}

func TestPromptTokenLimitExhaustedError(t *testing.T) {
	err := promptTokenLimitExhaustedError("default", "mock-model", 2, nil)
	require.Equal(t, http.StatusBadRequest, err.StatusCode)
	require.True(t, types.IsSkipRetryError(err))
	require.Contains(t, err.Error(), "2 个渠道因最大提示词令牌限制被跳过")
	require.NotContains(t, err.Error(), "上一错误")

	last := types.NewErrorWithStatusCode(errors.New("upstream boom"), types.ErrorCodeBadResponse, http.StatusBadGateway)
	err = promptTokenLimitExhaustedError("default", "mock-model", 3, last)
	require.Equal(t, http.StatusBadGateway, err.StatusCode, "server-side failures must not be reported as client-side invalid requests")
	require.True(t, types.IsSkipRetryError(err))
	require.Contains(t, err.Error(), "3 个渠道因最大提示词令牌限制被跳过")
	require.Contains(t, err.Error(), "上一错误")
	require.Contains(t, err.Error(), "upstream boom")

	rateLimited := types.NewErrorWithStatusCode(errors.New("slow down"), types.ErrorCodeBadResponse, http.StatusTooManyRequests)
	rateLimited.RetryAfterSeconds = 30
	err = promptTokenLimitExhaustedError("default", "mock-model", 2, rateLimited)
	require.Equal(t, http.StatusTooManyRequests, err.StatusCode, "rate limits must stay retryable-later for the client")
	require.Equal(t, 30, err.RetryAfterSeconds, "an adopted 429 must carry the upstream Retry-After hint")

	clientError := types.NewErrorWithStatusCode(errors.New("bad params"), types.ErrorCodeInvalidRequest, http.StatusBadRequest)
	err = promptTokenLimitExhaustedError("default", "mock-model", 2, clientError)
	require.Equal(t, http.StatusBadRequest, err.StatusCode)
	require.Zero(t, err.RetryAfterSeconds, "a non-adopted client error must not carry a Retry-After hint")
}

func TestChannelPromptTokenLimitUsesInboundBaselineAfterRepairShrink(t *testing.T) {
	plainChannel := promptLimitTestChannel(600)
	repairChannel := &model.Channel{Id: 9102, Name: "prompt-limit-repair"}
	repairChannel.SetOtherSettings(dto.ChannelOtherSettings{MaxPromptTokens: 600})
	repairChannel.SetSetting(dto.ChannelSettings{RepairToolHistory: true})

	// A previous attempt repaired tool history and shrank the working estimate
	// to 400. The channel under test does not repair, so the payload it would
	// send is the inbound 1000-token request and the cap must judge that.
	info := promptLimitTestInfo(400)
	info.SetBaselineEstimatePromptTokens(1000)
	info.MarkRepairEstimateOverride()

	cap, _, exceeded := channelPromptTokenLimitExceeded(info, plainChannel)
	require.True(t, exceeded, "a non-repairing candidate must be judged against the inbound baseline")
	require.Equal(t, 600, cap)

	_, _, exceeded = channelPromptTokenLimitExceeded(info, repairChannel)
	require.False(t, exceeded, "a repairing candidate keeps judging against its repaired outbound estimate")

	// A repairing channel that also passes the body through forwards the
	// inbound bytes verbatim; repair never rewrites pass-through bodies, so it
	// must be judged against the inbound baseline as well.
	passThroughRepairChannel := &model.Channel{Id: 9103, Name: "prompt-limit-pass-through"}
	passThroughRepairChannel.SetOtherSettings(dto.ChannelOtherSettings{MaxPromptTokens: 600})
	passThroughRepairChannel.SetSetting(dto.ChannelSettings{RepairToolHistory: true, PassThroughBodyEnabled: true})
	_, _, exceeded = channelPromptTokenLimitExceeded(info, passThroughRepairChannel)
	require.True(t, exceeded, "pass-through wins over repair; the inbound body is what gets sent")

	// Without a repair override the working estimate is the inbound estimate.
	plainInfo := promptLimitTestInfo(400)
	plainInfo.SetBaselineEstimatePromptTokens(1000)
	_, _, exceeded = channelPromptTokenLimitExceeded(plainInfo, plainChannel)
	require.False(t, exceeded)
}

func TestWriteRelayErrorResponseEmitsRetryAfter(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	rateLimited := types.NewErrorWithStatusCode(
		errors.New("slow down"), types.ErrorCodeBadResponse, http.StatusTooManyRequests, types.ErrOptionWithSkipRetry())
	rateLimited.RetryAfterSeconds = 30

	writeRelayErrorResponse(c, types.RelayFormatOpenAI, nil, nil, rateLimited)

	require.Equal(t, http.StatusTooManyRequests, recorder.Code)
	require.Equal(t, "30", recorder.Header().Get("Retry-After"))
}
