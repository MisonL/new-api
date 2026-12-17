package model

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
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
	require.Equal(t, 1, settings.ResponsesCapabilityRegistry.EncryptedReplay.EvidenceCount)
	require.Equal(t, []int{11}, settings.ResponsesCapabilityRegistry.EncryptedReplay.EvidenceUsers)
	require.Equal(t, int64(base), settings.ResponsesCapabilityRegistry.EncryptedReplay.ObservedAt,
		"a repeated rejection from a recorded caller must not rewrite the record")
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

func TestChannelUpdateKeepsServerOwnedObservedCapabilityFields(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&Ability{}))
	channel := createEncryptedReplayObservationChannel(t, 8730)
	base := time.Now().UTC().Unix()

	// Simulate the machine writers, which write the settings column directly:
	// a stream-options 413 observation, a tool capability observation, and the
	// attribution source.
	settings := channel.GetOtherSettings()
	settings.ResponsesCapabilityRegistry.Observed = &dto.ResponsesCapabilityObservation{
		ObservedAt: base, StatusCode: 413, Reason: "request too large",
	}
	settings.ResponsesCapabilityRegistry.ObservedTools = &dto.ResponsesToolCapabilityObservation{
		ObservedAt: base, CustomToolCall: true, Source: dto.ResponsesToolCapabilityObservationSourceNative,
	}
	settings.ResponsesCapabilityRegistry.Source = "observed_calls"
	channel.SetOtherSettings(settings)
	require.NoError(t, DB.Model(&Channel{}).Where("id = ?", channel.Id).
		Update("settings", channel.OtherSettings).Error)
	require.NoError(t, DB.First(channel, channel.Id).Error)

	// A stale edit form echoes older/empty machine fields; the save must keep
	// the persisted observations, the same way it keeps encrypted replay.
	stale := *channel
	stale.SetOtherSettings(dto.ChannelOtherSettings{
		ResponsesCapabilityRegistry: &dto.ResponsesChannelCapabilityRegistry{
			Source:        "",
			Observed:      &dto.ResponsesCapabilityObservation{ObservedAt: base - 100, StatusCode: 200, Reason: "stale"},
			ObservedTools: &dto.ResponsesToolCapabilityObservation{ObservedAt: base - 100},
		},
	})
	stale.Name = "renamed-after-observed"
	require.NoError(t, stale.Update())

	var persisted Channel
	require.NoError(t, DB.First(&persisted, channel.Id).Error)
	registry := persisted.GetOtherSettings().ResponsesCapabilityRegistry
	require.NotNil(t, registry)
	require.NotNil(t, registry.Observed, "a stale form must not erase the observed 413 evidence")
	require.Equal(t, 413, registry.Observed.StatusCode)
	require.NotNil(t, registry.ObservedTools, "a stale form must not erase the tool capability observation")
	require.True(t, registry.ObservedTools.HasEvidence())
	require.Equal(t, "observed_calls", registry.Source)
	require.Equal(t, "renamed-after-observed", persisted.Name)
}

func TestChannelUpdateDropsForgedMachineObservationWithoutServerRegistry(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&Ability{}))
	channel := &Channel{
		Id: 8731, Name: "no-registry", Key: "test-key", Status: 1, Group: "default", Models: "gpt-6.1-sol",
	}
	channel.SetOtherSettings(dto.ChannelOtherSettings{})
	require.NoError(t, DB.Delete(&Channel{}, channel.Id).Error)
	t.Cleanup(func() {
		require.NoError(t, DB.Delete(&Channel{}, channel.Id).Error)
	})
	require.NoError(t, DB.Create(channel).Error)

	// The persisted row never carried a registry, so a client-sent machine
	// observation is not server state and must be dropped, not stored.
	forged := *channel
	now := time.Now().UTC().Unix()
	forged.SetOtherSettings(dto.ChannelOtherSettings{
		ResponsesCapabilityRegistry: &dto.ResponsesChannelCapabilityRegistry{
			Source: "observed_calls",
			EncryptedReplay: &dto.ResponsesEncryptedReplayObservation{
				Status:     dto.ResponsesEncryptedReplayObservationStatusRejected,
				ObservedAt: now, EvidenceCount: 2, EvidenceUsers: []int{1, 2},
			},
			Observed: &dto.ResponsesCapabilityObservation{StatusCode: 413, ObservedAt: now},
		},
	})
	require.NoError(t, forged.Update())

	var persisted Channel
	require.NoError(t, DB.First(&persisted, channel.Id).Error)
	if registry := persisted.GetOtherSettings().ResponsesCapabilityRegistry; registry != nil {
		require.Nil(t, registry.EncryptedReplay)
		require.Nil(t, registry.Observed)
		require.Empty(t, registry.Source)
	}
}

func TestChannelUpdateWithoutSettingsPayloadKeepsSettingsColumn(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&Ability{}))
	channel := createEncryptedReplayObservationChannel(t, 8732)
	_, err := MarkResponsesEncryptedReplayObservation(channel.Id, rejectedEncryptedReplayObservation(time.Now().UTC().Unix(), 31))
	require.NoError(t, err)

	var before Channel
	require.NoError(t, DB.First(&before, channel.Id).Error)

	// A payload that carries no settings at all must leave the column alone;
	// restoring the observation into an empty snapshot would otherwise replace
	// every other persisted setting with just the replay record.
	partial := &Channel{Id: channel.Id, Name: "renamed-without-settings"}
	require.NoError(t, partial.Update())

	var persisted Channel
	require.NoError(t, DB.First(&persisted, channel.Id).Error)
	require.Equal(t, before.OtherSettings, persisted.OtherSettings,
		"an update without a settings payload must not rewrite the settings column")
	require.Equal(t, "renamed-without-settings", persisted.Name)
}

func TestInsertChannelDropsMachineObservationsKeepsManualFields(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&Ability{}))
	channel := &Channel{
		Id: 8733, Name: "created-with-observations", Key: "test-key", Status: 1, Group: "default", Models: "gpt-6.1-sol",
	}
	manual := true
	now := time.Now().UTC().Unix()
	channel.SetOtherSettings(dto.ChannelOtherSettings{
		MaxPromptTokens: 100,
		ResponsesCapabilityRegistry: &dto.ResponsesChannelCapabilityRegistry{
			Source:                           "observed_calls",
			SupportsEncryptedReasoningReplay: &manual,
			EncryptedReplay: &dto.ResponsesEncryptedReplayObservation{
				Status:        dto.ResponsesEncryptedReplayObservationStatusRejected,
				ObservedAt:    now,
				EvidenceCount: dto.ResponsesEncryptedReplayRejectedEvidenceThreshold,
				EvidenceUsers: []int{21, 22},
			},
			Observed:      &dto.ResponsesCapabilityObservation{ObservedAt: now, StatusCode: 413},
			ObservedTools: &dto.ResponsesToolCapabilityObservation{ObservedAt: now, CustomToolCall: true},
		},
	})
	require.NoError(t, DB.Delete(&Channel{}, channel.Id).Error)
	t.Cleanup(func() {
		require.NoError(t, DB.Delete(&Channel{}, channel.Id).Error)
	})
	require.NoError(t, InsertChannel(channel))

	var persisted Channel
	require.NoError(t, DB.First(&persisted, channel.Id).Error)
	settings := persisted.GetOtherSettings()
	registry := settings.ResponsesCapabilityRegistry
	require.NotNil(t, registry)
	require.Nil(t, registry.EncryptedReplay,
		"a new channel row must not inherit rejection evidence from the create payload")
	require.Nil(t, registry.Observed)
	require.Nil(t, registry.ObservedTools)
	require.Empty(t, registry.Source)
	require.NotNil(t, registry.SupportsEncryptedReasoningReplay,
		"manual registry overrides must survive creation")
	require.Equal(t, 100, settings.MaxPromptTokens)
}

func TestBatchInsertChannelsDropsMachineObservations(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&Ability{}))
	ids := []int{8734, 8735}
	t.Cleanup(func() {
		for _, id := range ids {
			require.NoError(t, DB.Delete(&Channel{}, id).Error)
		}
	})
	for _, id := range ids {
		require.NoError(t, DB.Delete(&Channel{}, id).Error)
	}

	// The main create API (POST /api/channel, single and batch modes) lands
	// through BatchInsertChannels; a forged observation in the payload must not
	// persist there either.
	now := time.Now().UTC().Unix()
	settingsJSON := func() string {
		channel := &Channel{Id: 0, Name: "batch", Key: "test-key", Status: 1, Group: "default", Models: "gpt-6.1-sol"}
		channel.SetOtherSettings(dto.ChannelOtherSettings{
			MaxPromptTokens: 100,
			ResponsesCapabilityRegistry: &dto.ResponsesChannelCapabilityRegistry{
				Source: "observed_calls",
				EncryptedReplay: &dto.ResponsesEncryptedReplayObservation{
					Status:        dto.ResponsesEncryptedReplayObservationStatusRejected,
					ObservedAt:    now,
					EvidenceCount: dto.ResponsesEncryptedReplayRejectedEvidenceThreshold,
					EvidenceUsers: []int{21, 22},
				},
			},
		})
		return channel.OtherSettings
	}()
	channels := []Channel{
		{Id: ids[0], Name: "batch-a", Key: "k1", Status: 1, Group: "default", Models: "gpt-6.1-sol", OtherSettings: settingsJSON},
		{Id: ids[1], Name: "batch-b", Key: "k2", Status: 1, Group: "default", Models: "gpt-6.1-sol", OtherSettings: settingsJSON},
	}
	require.NoError(t, BatchInsertChannels(channels))

	for _, id := range ids {
		var persisted Channel
		require.NoError(t, DB.First(&persisted, id).Error)
		settings := persisted.GetOtherSettings()
		if registry := settings.ResponsesCapabilityRegistry; registry != nil {
			require.Nil(t, registry.EncryptedReplay,
				"a batch-created channel must not inherit rejection evidence from the payload")
			require.Empty(t, registry.Source)
		}
		require.Equal(t, 100, settings.MaxPromptTokens)
	}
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
