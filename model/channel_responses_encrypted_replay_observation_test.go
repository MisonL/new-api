package model

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/stretchr/testify/require"
)

func createEncryptedReplayObservationChannel(t *testing.T, id int) *Channel {
	t.Helper()
	channel := &Channel{
		Id:     id,
		Name:   "encrypted-replay-observation",
		Key:    "test-key",
		Status: 1,
		Group:  "default",
		Models: "gpt-6.1-sol",
	}
	channel.SetOtherSettings(dto.ChannelOtherSettings{
		ResponsesCapabilityRegistry: &dto.ResponsesChannelCapabilityRegistry{},
	})
	require.NoError(t, DB.Delete(&Channel{}, channel.Id).Error)
	t.Cleanup(func() {
		require.NoError(t, DB.Delete(&Channel{}, channel.Id).Error)
	})
	require.NoError(t, DB.Create(channel).Error)
	return channel
}

func persistedEncryptedReplayObservation(t *testing.T, id int) *dto.ResponsesEncryptedReplayObservation {
	t.Helper()
	var persisted Channel
	require.NoError(t, DB.First(&persisted, id).Error)
	settings := persisted.GetOtherSettings()
	if settings.ResponsesCapabilityRegistry == nil {
		return nil
	}
	return settings.ResponsesCapabilityRegistry.EncryptedReplay
}

func TestMarkResponsesEncryptedReplayObservationAccumulatesRejectionEvidence(t *testing.T) {
	channel := createEncryptedReplayObservationChannel(t, 8710)
	base := time.Now().UTC().Unix()

	settings, err := MarkResponsesEncryptedReplayObservation(channel.Id, dto.ResponsesEncryptedReplayObservation{
		Status:     dto.ResponsesEncryptedReplayObservationStatusRejected,
		ObservedAt: base,
		Reason:     "invalid encrypted content",
	})
	require.NoError(t, err)
	require.NotNil(t, settings.ResponsesCapabilityRegistry.EncryptedReplay)
	require.Equal(t, 1, settings.ResponsesCapabilityRegistry.EncryptedReplay.EvidenceCount)
	require.Equal(t, int64(base+dto.ResponsesEncryptedReplayRejectedTTLSeconds), settings.ResponsesCapabilityRegistry.EncryptedReplay.ExpiresAt)
	capability := settings.ResolveResponsesEncryptedReasoningReplayCapability(constant.ChannelTypeOpenAI)
	require.Equal(t, dto.ResponsesEncryptedReasoningReplayCapabilityUnknown, capability,
		"single evidence must not affect routing")

	settings, err = MarkResponsesEncryptedReplayObservation(channel.Id, dto.ResponsesEncryptedReplayObservation{
		Status:     dto.ResponsesEncryptedReplayObservationStatusRejected,
		ObservedAt: base + 60,
		Reason:     "invalid encrypted content",
	})
	require.NoError(t, err)
	require.Equal(t, 2, settings.ResponsesCapabilityRegistry.EncryptedReplay.EvidenceCount)
	capability = settings.ResolveResponsesEncryptedReasoningReplayCapability(constant.ChannelTypeOpenAI)
	require.Equal(t, dto.ResponsesEncryptedReasoningReplayCapabilityUnsupported, capability,
		"threshold evidence must reject replay")
	require.Equal(t, dto.ResponsesEncryptedReplayResolutionSourceObservation,
		settings.DescribeResponsesEncryptedReasoningReplayCapability(constant.ChannelTypeOpenAI).Source)

	settings, err = MarkResponsesEncryptedReplayObservation(channel.Id, dto.ResponsesEncryptedReplayObservation{
		Status:     dto.ResponsesEncryptedReplayObservationStatusRejected,
		ObservedAt: base + 120,
	})
	require.NoError(t, err)
	require.Equal(t, 2, settings.ResponsesCapabilityRegistry.EncryptedReplay.EvidenceCount)
	require.Equal(t, int64(base+60), settings.ResponsesCapabilityRegistry.EncryptedReplay.ObservedAt,
		"evidence beyond the threshold must not rewrite the record")
}

func TestMarkResponsesEncryptedReplayObservationAcceptedNeverOverridesPendingRejection(t *testing.T) {
	channel := createEncryptedReplayObservationChannel(t, 8711)
	base := time.Now().UTC().Unix()

	_, err := MarkResponsesEncryptedReplayObservation(channel.Id, dto.ResponsesEncryptedReplayObservation{
		Status:     dto.ResponsesEncryptedReplayObservationStatusRejected,
		ObservedAt: base,
	})
	require.NoError(t, err)

	settings, err := MarkResponsesEncryptedReplayObservation(channel.Id, dto.ResponsesEncryptedReplayObservation{
		Status:     dto.ResponsesEncryptedReplayObservationStatusAccepted,
		ObservedAt: base + 30,
	})
	require.NoError(t, err)
	record := settings.ResponsesCapabilityRegistry.EncryptedReplay
	require.Equal(t, dto.ResponsesEncryptedReplayObservationStatusRejected, record.Status)
	require.Equal(t, 1, record.EvidenceCount)
	require.Equal(t, int64(base), record.ObservedAt)
}

func TestMarkResponsesEncryptedReplayObservationAcceptedRefreshThrottled(t *testing.T) {
	channel := createEncryptedReplayObservationChannel(t, 8712)
	base := time.Now().UTC().Unix()

	settings, err := MarkResponsesEncryptedReplayObservation(channel.Id, dto.ResponsesEncryptedReplayObservation{
		Status:     dto.ResponsesEncryptedReplayObservationStatusAccepted,
		ObservedAt: base,
	})
	require.NoError(t, err)
	require.Equal(t, 1, settings.ResponsesCapabilityRegistry.EncryptedReplay.EvidenceCount)

	settings, err = MarkResponsesEncryptedReplayObservation(channel.Id, dto.ResponsesEncryptedReplayObservation{
		Status:     dto.ResponsesEncryptedReplayObservationStatusAccepted,
		ObservedAt: base + 600,
	})
	require.NoError(t, err)
	require.Equal(t, 1, settings.ResponsesCapabilityRegistry.EncryptedReplay.EvidenceCount)
	require.Equal(t, int64(base), settings.ResponsesCapabilityRegistry.EncryptedReplay.ObservedAt,
		"accepted refresh within the interval must not write")

	settings, err = MarkResponsesEncryptedReplayObservation(channel.Id, dto.ResponsesEncryptedReplayObservation{
		Status:     dto.ResponsesEncryptedReplayObservationStatusAccepted,
		ObservedAt: base + dto.ResponsesEncryptedReplayAcceptedRefreshSeconds,
	})
	require.NoError(t, err)
	require.Equal(t, 2, settings.ResponsesCapabilityRegistry.EncryptedReplay.EvidenceCount)
	require.Equal(t, int64(base+dto.ResponsesEncryptedReplayAcceptedRefreshSeconds), settings.ResponsesCapabilityRegistry.EncryptedReplay.ObservedAt)
}

func TestMarkResponsesEncryptedReplayObservationExpiredRejectionResetsEvidence(t *testing.T) {
	channel := createEncryptedReplayObservationChannel(t, 8713)
	base := time.Now().UTC().Unix()

	_, err := MarkResponsesEncryptedReplayObservation(channel.Id, dto.ResponsesEncryptedReplayObservation{
		Status:     dto.ResponsesEncryptedReplayObservationStatusRejected,
		ObservedAt: base,
	})
	require.NoError(t, err)

	settings, err := MarkResponsesEncryptedReplayObservation(channel.Id, dto.ResponsesEncryptedReplayObservation{
		Status:     dto.ResponsesEncryptedReplayObservationStatusRejected,
		ObservedAt: base + dto.ResponsesEncryptedReplayRejectedTTLSeconds + 1,
	})
	require.NoError(t, err)
	record := settings.ResponsesCapabilityRegistry.EncryptedReplay
	require.Equal(t, 1, record.EvidenceCount)
	require.Equal(t, int64(base+dto.ResponsesEncryptedReplayRejectedTTLSeconds+1), record.ExpiresAt-dto.ResponsesEncryptedReplayRejectedTTLSeconds)
}

func TestClearResponsesEncryptedReplayObservation(t *testing.T) {
	channel := createEncryptedReplayObservationChannel(t, 8714)
	base := time.Now().UTC().Unix()
	_, err := MarkResponsesEncryptedReplayObservation(channel.Id, dto.ResponsesEncryptedReplayObservation{
		Status:     dto.ResponsesEncryptedReplayObservationStatusRejected,
		ObservedAt: base,
	})
	require.NoError(t, err)
	require.NotNil(t, persistedEncryptedReplayObservation(t, channel.Id))

	settings, err := ClearResponsesEncryptedReplayObservation(channel.Id)
	require.NoError(t, err)
	require.Nil(t, settings.ResponsesCapabilityRegistry.EncryptedReplay)
	require.Nil(t, persistedEncryptedReplayObservation(t, channel.Id))
	require.Equal(t, dto.ResponsesEncryptedReasoningReplayCapabilityUnknown,
		settings.ResolveResponsesEncryptedReasoningReplayCapability(constant.ChannelTypeOpenAI))
}
