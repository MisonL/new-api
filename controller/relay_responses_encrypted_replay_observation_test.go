package controller

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestIsResponsesEncryptedReplayRejectionSignature(t *testing.T) {
	tests := []struct {
		name string
		err  *types.NewAPIError
		want bool
	}{
		{
			name: "nil error",
			err:  nil,
			want: false,
		},
		{
			name: "400 naming encrypted_content counts",
			err: types.NewErrorWithStatusCode(
				errors.New("status code 400, message: Invalid 'input[3].encrypted_content': failed to decrypt"),
				types.ErrorCodeBadResponseStatusCode, http.StatusBadRequest),
			want: true,
		},
		{
			name: "422 mentioning encrypted reasoning counts",
			err: types.NewErrorWithStatusCode(
				errors.New("encrypted reasoning state could not be replayed"),
				types.ErrorCodeBadResponseStatusCode, http.StatusUnprocessableEntity),
			want: true,
		},
		{
			name: "generic 400 does not count",
			err: types.NewErrorWithStatusCode(
				errors.New("bad request"),
				types.ErrorCodeBadResponseStatusCode, http.StatusBadRequest),
			want: false,
		},
		{
			name: "429 mentioning encrypted content does not count",
			err: types.NewErrorWithStatusCode(
				errors.New("encrypted_content rejected by rate limit"),
				types.ErrorCodeBadResponseStatusCode, http.StatusTooManyRequests),
			want: false,
		},
		{
			name: "429 remapped to 400 still does not count",
			err: func() *types.NewAPIError {
				mapped := types.NewErrorWithStatusCode(
					errors.New("encrypted_content rejected by rate limit"),
					types.ErrorCodeBadResponseStatusCode, http.StatusBadRequest)
				mapped.OriginalStatusCode = http.StatusTooManyRequests
				return mapped
			}(),
			want: false,
		},
		{
			name: "generic 400 remapped from an upstream 422 still counts",
			err: func() *types.NewAPIError {
				mapped := types.NewErrorWithStatusCode(
					errors.New("encrypted reasoning state could not be replayed"),
					types.ErrorCodeBadResponseStatusCode, http.StatusBadRequest)
				mapped.OriginalStatusCode = http.StatusUnprocessableEntity
				return mapped
			}(),
			want: true,
		},
		{
			name: "5xx mentioning encrypted content does not count",
			err: types.NewErrorWithStatusCode(
				errors.New("encrypted_content upstream exploded"),
				types.ErrorCodeBadResponseStatusCode, http.StatusInternalServerError),
			want: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, isResponsesEncryptedReplayRejectionSignature(tc.err))
		})
	}
}

func createEncryptedReplayCapabilityChannel(t *testing.T, id int) *model.Channel {
	t.Helper()
	channel := &model.Channel{
		Id:     id,
		Name:   "encrypted-replay-capability",
		Key:    "test-key",
		Status: 1,
		Group:  "default",
		Models: "gpt-6.1-sol",
	}
	channel.SetOtherSettings(dto.ChannelOtherSettings{})
	require.NoError(t, model.DB.Delete(&model.Channel{}, id).Error)
	t.Cleanup(func() {
		require.NoError(t, model.DB.Delete(&model.Channel{}, id).Error)
	})
	require.NoError(t, model.DB.Create(channel).Error)
	return channel
}

func newEncryptedReplayObservationContext(t *testing.T) *gin.Context {
	t.Helper()
	return newEncryptedReplayObservationContextForUser(t, 1)
}

func newEncryptedReplayObservationContextForUser(t *testing.T, userID int) *gin.Context {
	t.Helper()
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	common.SetContextKey(c, constant.ContextKeyUserId, userID)
	// Marking the capability decision sets the opaque replay context flag.
	relaycommon.MarkResponsesEncryptedReasoningReplayDecision(c, dto.ResponsesEncryptedReasoningReplayCapabilityUnknown)
	return c
}

func TestRecordResponsesEncryptedReplayObservationAccumulatesAcrossDistinctCallers(t *testing.T) {
	setupChannelControllerTestDB(t)
	channel := createEncryptedReplayCapabilityChannel(t, 9002)
	info := &relaycommon.RelayInfo{
		ChannelMeta:     &relaycommon.ChannelMeta{ChannelId: channel.Id, ChannelType: channel.Type},
		OriginModelName: "gpt-6.1-sol",
	}
	rejection := types.NewErrorWithStatusCode(
		errors.New("Invalid 'input[3].encrypted_content': failed to decrypt"),
		types.ErrorCodeBadResponseStatusCode, http.StatusBadRequest)

	recordResponsesEncryptedReplayObservation(newEncryptedReplayObservationContextForUser(t, 11), info, rejection)

	var persisted model.Channel
	require.NoError(t, model.DB.First(&persisted, channel.Id).Error)
	observation := persisted.GetOtherSettings().ResponsesCapabilityRegistry.EncryptedReplay
	require.NotNil(t, observation)
	require.Equal(t, dto.ResponsesEncryptedReplayObservationStatusRejected, observation.Status)
	require.Equal(t, 1, observation.EvidenceCount)
	require.Equal(t, []int{11}, observation.EvidenceUsers)
	require.Equal(t, "gpt-6.1-sol", observation.Model)

	// The same caller repeating the rejection is still one voice and must not
	// flip the channel for everyone; it adds neither evidence nor a rewrite.
	recordResponsesEncryptedReplayObservation(newEncryptedReplayObservationContextForUser(t, 11), info, rejection)
	require.NoError(t, model.DB.First(&persisted, channel.Id).Error)
	observation = persisted.GetOtherSettings().ResponsesCapabilityRegistry.EncryptedReplay
	require.Equal(t, 1, observation.EvidenceCount)
	require.Equal(t, []int{11}, observation.EvidenceUsers)
	persistedSettings := persisted.GetOtherSettings()
	require.Equal(t, dto.ResponsesEncryptedReasoningReplayCapabilityUnknown,
		persistedSettings.ResolveResponsesEncryptedReasoningReplayCapability(persisted.Type))

	// A second distinct caller trips the conclusion.
	recordResponsesEncryptedReplayObservation(newEncryptedReplayObservationContextForUser(t, 12), info, rejection)
	require.NoError(t, model.DB.First(&persisted, channel.Id).Error)
	observation = persisted.GetOtherSettings().ResponsesCapabilityRegistry.EncryptedReplay
	require.Equal(t, []int{11, 12}, observation.EvidenceUsers)
	persistedSettings = persisted.GetOtherSettings()
	require.Equal(t, dto.ResponsesEncryptedReasoningReplayCapabilityUnsupported,
		persistedSettings.ResolveResponsesEncryptedReasoningReplayCapability(persisted.Type))

	recordResponsesEncryptedReplayObservation(newEncryptedReplayObservationContextForUser(t, 13), info, rejection)
	require.NoError(t, model.DB.First(&persisted, channel.Id).Error)
	observation = persisted.GetOtherSettings().ResponsesCapabilityRegistry.EncryptedReplay
	require.Equal(t, 2, observation.EvidenceCount, "evidence beyond the threshold must not rewrite")
}

func TestRecordResponsesEncryptedReplayObservationExclusions(t *testing.T) {
	setupChannelControllerTestDB(t)
	channel := createEncryptedReplayCapabilityChannel(t, 9003)
	info := &relaycommon.RelayInfo{
		ChannelMeta:     &relaycommon.ChannelMeta{ChannelId: channel.Id, ChannelType: channel.Type},
		OriginModelName: "gpt-6.1-sol",
	}
	rejection := types.NewErrorWithStatusCode(
		errors.New("encrypted_content cannot be decrypted"),
		types.ErrorCodeBadResponseStatusCode, http.StatusBadRequest)

	// Channel test traffic is not evidence.
	testInfo := *info
	testInfo.IsChannelTest = true
	recordResponsesEncryptedReplayObservation(newEncryptedReplayObservationContext(t), &testInfo, rejection)

	// A failure that triggered the local strip-and-retry recovery is not
	// capability evidence either.
	c := newEncryptedReplayObservationContext(t)
	common.SetContextKey(c, constant.ContextKeyResponsesEncryptedContextRetry, true)
	recordResponsesEncryptedReplayObservation(c, info, rejection)

	// Rejection evidence without an authenticated caller identity is refused:
	// an anonymous or internal path must not mark a shared channel.
	recordResponsesEncryptedReplayObservation(newEncryptedReplayObservationContextForUser(t, 0), info, rejection)

	// Non-signature failures never write.
	recordResponsesEncryptedReplayObservation(newEncryptedReplayObservationContext(t), info,
		types.NewErrorWithStatusCode(errors.New("bad request"), types.ErrorCodeBadResponseStatusCode, http.StatusBadRequest))

	var persisted model.Channel
	require.NoError(t, model.DB.First(&persisted, channel.Id).Error)
	registry := persisted.GetOtherSettings().ResponsesCapabilityRegistry
	if registry != nil {
		require.Nil(t, registry.EncryptedReplay, "excluded traffic must not write a replay observation")
	}
}

func TestRecordResponsesEncryptedReplayAcceptedObservationDoesNotOverrideRejection(t *testing.T) {
	setupChannelControllerTestDB(t)
	channel := createEncryptedReplayCapabilityChannel(t, 9004)
	info := &relaycommon.RelayInfo{
		ChannelMeta:     &relaycommon.ChannelMeta{ChannelId: channel.Id, ChannelType: channel.Type},
		OriginModelName: "gpt-6.1-sol",
	}
	rejection := types.NewErrorWithStatusCode(
		errors.New("encrypted_content cannot be decrypted"),
		types.ErrorCodeBadResponseStatusCode, http.StatusBadRequest)
	recordResponsesEncryptedReplayObservation(newEncryptedReplayObservationContext(t), info, rejection)

	recordResponsesEncryptedReplayAcceptedObservation(newEncryptedReplayObservationContext(t), info)

	var persisted model.Channel
	require.NoError(t, model.DB.First(&persisted, channel.Id).Error)
	observation := persisted.GetOtherSettings().ResponsesCapabilityRegistry.EncryptedReplay
	require.NotNil(t, observation)
	require.Equal(t, dto.ResponsesEncryptedReplayObservationStatusRejected, observation.Status)
	require.Equal(t, 1, observation.EvidenceCount)
}
