package controller

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/types"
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
			cap, skip := channelPromptTokenLimitExceeded(tc.info, tc.channel)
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

func TestPromptTokenLimitExhaustedError(t *testing.T) {
	err := promptTokenLimitExhaustedError("default", "mock-model", 2, nil)
	require.Equal(t, http.StatusBadRequest, err.StatusCode)
	require.True(t, types.IsSkipRetryError(err))
	require.Contains(t, err.Error(), "2 个渠道因最大提示词令牌限制被跳过")
	require.NotContains(t, err.Error(), "上一错误")

	last := types.NewErrorWithStatusCode(errors.New("upstream boom"), types.ErrorCodeBadResponse, http.StatusBadGateway)
	err = promptTokenLimitExhaustedError("default", "mock-model", 3, last)
	require.Equal(t, http.StatusBadRequest, err.StatusCode)
	require.Contains(t, err.Error(), "3 个渠道因最大提示词令牌限制被跳过")
	require.Contains(t, err.Error(), "上一错误")
	require.Contains(t, err.Error(), "upstream boom")
}
