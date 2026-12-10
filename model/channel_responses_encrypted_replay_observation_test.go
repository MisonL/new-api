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

func rejectedEncryptedReplayObservation(observedAt int64, userID int) dto.ResponsesEncryptedReplayObservation {
	observation := dto.ResponsesEncryptedReplayObservation{
		Status:     dto.ResponsesEncryptedReplayObservationStatusRejected,
		ObservedAt: observedAt,
		Reason:     "invalid encrypted content",
	}
	if userID > 0 {
		observation.EvidenceUsers = []int{userID}
	}
	return observation
}

func TestMarkResponsesEncryptedReplayObservationAccumulatesRejectionEvidence(t *testing.T) {
	channel := createEncryptedReplayObservationChannel(t, 8710)
	base := time.Now().UTC().Unix()

	settings, err := MarkResponsesEncryptedReplayObservation(channel.Id, rejectedEncryptedReplayObservation(base, 11))
	require.NoError(t, err)
	require.NotNil(t, settings.ResponsesCapabilityRegistry.EncryptedReplay)
	require.Equal(t, 1, settings.ResponsesCapabilityRegistry.EncryptedReplay.EvidenceCount)
	require.Equal(t, int64(base+dto.ResponsesEncryptedReplayRejectedTTLSeconds), settings.ResponsesCapabilityRegistry.EncryptedReplay.ExpiresAt)
	capability := settings.ResolveResponsesEncryptedReasoningReplayCapability(constant.ChannelTypeOpenAI)
	require.Equal(t, dto.ResponsesEncryptedReasoningReplayCapabilityUnknown, capability,
		"single evidence must not affect routing")

	settings, err = MarkResponsesEncryptedReplayObservation(channel.Id, rejectedEncryptedReplayObservation(base+60, 11))
	require.NoError(t, err)
	require.Equal(t, 2, settings.ResponsesCapabilityRegistry.EncryptedReplay.EvidenceCount)
	require.Equal(t, []int{11}, settings.ResponsesCapabilityRegistry.EncryptedReplay.EvidenceUsers)
	capability = settings.ResolveResponsesEncryptedReasoningReplayCapability(constant.ChannelTypeOpenAI)
	require.Equal(t, dto.ResponsesEncryptedReasoningReplayCapabilityUnknown, capability,
		"one caller repeating evidence must not reject replay for everyone")

	settings, err = MarkResponsesEncryptedReplayObservation(channel.Id, rejectedEncryptedReplayObservation(base+90, 12))
	require.NoError(t, err)
	require.Equal(t, 2, settings.ResponsesCapabilityRegistry.EncryptedReplay.EvidenceCount)
	require.Equal(t, []int{11, 12}, settings.ResponsesCapabilityRegistry.EncryptedReplay.EvidenceUsers)
	capability = settings.ResolveResponsesEncryptedReasoningReplayCapability(constant.ChannelTypeOpenAI)
	require.Equal(t, dto.ResponsesEncryptedReasoningReplayCapabilityUnsupported, capability,
		"threshold evidence from distinct callers must reject replay")
	require.Equal(t, dto.ResponsesEncryptedReplayResolutionSourceObservation,
		settings.DescribeResponsesEncryptedReasoningReplayCapability(constant.ChannelTypeOpenAI).Source)

	settings, err = MarkResponsesEncryptedReplayObservation(channel.Id, rejectedEncryptedReplayObservation(base+120, 13))
	require.NoError(t, err)
	require.Equal(t, 2, settings.ResponsesCapabilityRegistry.EncryptedReplay.EvidenceCount)
	require.Equal(t, int64(base+90), settings.ResponsesCapabilityRegistry.EncryptedReplay.ObservedAt,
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

func TestChannelUpdateKeepsServerOwnedEncryptedReplayObservation(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&Ability{}))
	channel := createEncryptedReplayObservationChannel(t, 8720)
	base := time.Now().UTC().Unix()
	_, err := MarkResponsesEncryptedReplayObservation(channel.Id, rejectedEncryptedReplayObservation(base, 21))
	require.NoError(t, err)
	_, err = MarkResponsesEncryptedReplayObservation(channel.Id, rejectedEncryptedReplayObservation(base+1, 22))
	require.NoError(t, err)

	// A stale edit-form snapshot taken before the evidence existed must not
	// erase the machine-owned observation on save.
	stale := *channel
	stale.Name = "renamed-after-evidence"
	require.NoError(t, stale.Update())

	var persisted Channel
	require.NoError(t, DB.First(&persisted, channel.Id).Error)
	record := persisted.GetOtherSettings().ResponsesCapabilityRegistry.EncryptedReplay
	require.NotNil(t, record, "a stale form must not erase the observation")
	require.Equal(t, 2, record.EvidenceCount)
	require.Equal(t, "renamed-after-evidence", persisted.Name)

	// After the dedicated clear, a form opened before the clear cannot
	// resurrect the observation either.
	_, err = ClearResponsesEncryptedReplayObservation(channel.Id)
	require.NoError(t, err)
	staleForm := &Channel{Id: channel.Id, Name: "renamed-after-clear"}
	staleSettings := dto.ChannelOtherSettings{
		ResponsesCapabilityRegistry: &dto.ResponsesChannelCapabilityRegistry{EncryptedReplay: record},
	}
	staleForm.SetOtherSettings(staleSettings)
	require.NoError(t, staleForm.Update())

	require.NoError(t, DB.First(&persisted, channel.Id).Error)
	require.Nil(t, persisted.GetOtherSettings().ResponsesCapabilityRegistry.EncryptedReplay,
		"a stale form must not resurrect a cleared observation")
	require.Equal(t, "renamed-after-clear", persisted.Name)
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
