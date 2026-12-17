package controller

import (
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
)

func TestPreserveResponsesCapabilityRegistryOnUpdate(t *testing.T) {
	observation := &dto.ResponsesEncryptedReplayObservation{
		Status:        dto.ResponsesEncryptedReplayObservationStatusRejected,
		ObservedAt:    1796700000,
		ExpiresAt:     1796786400,
		EvidenceCount: 1,
	}
	origin := &model.Channel{Id: 9001}
	origin.SetOtherSettings(dto.ChannelOtherSettings{
		ResponsesCapabilityRegistry: &dto.ResponsesChannelCapabilityRegistry{
			EncryptedReplay: observation,
		},
		StripCodexEncryptedContext: true,
	})

	t.Run("omitted registry is preserved from origin", func(t *testing.T) {
		channel := &model.Channel{Id: 9001}
		channel.SetOtherSettings(dto.ChannelOtherSettings{
			StripCodexEncryptedContext: false,
		})
		preserveResponsesCapabilityRegistryOnUpdate(channel, origin)
		settings := channel.GetOtherSettings()
		require.NotNil(t, settings.ResponsesCapabilityRegistry)
		require.NotNil(t, settings.ResponsesCapabilityRegistry.EncryptedReplay)
		require.Equal(t, 1, settings.ResponsesCapabilityRegistry.EncryptedReplay.EvidenceCount)
		require.False(t, settings.StripCodexEncryptedContext)
	})

	t.Run("explicit registry wins", func(t *testing.T) {
		channel := &model.Channel{Id: 9001}
		channel.SetOtherSettings(dto.ChannelOtherSettings{
			ResponsesCapabilityRegistry: &dto.ResponsesChannelCapabilityRegistry{},
		})
		preserveResponsesCapabilityRegistryOnUpdate(channel, origin)
		settings := channel.GetOtherSettings()
		require.NotNil(t, settings.ResponsesCapabilityRegistry)
		require.Nil(t, settings.ResponsesCapabilityRegistry.EncryptedReplay)
	})

	t.Run("origin without registry leaves payload untouched", func(t *testing.T) {
		channel := &model.Channel{Id: 9001}
		channel.SetOtherSettings(dto.ChannelOtherSettings{})
		preserveResponsesCapabilityRegistryOnUpdate(channel, &model.Channel{Id: 9001})
		settings := channel.GetOtherSettings()
		require.Nil(t, settings.ResponsesCapabilityRegistry)
	})

	t.Run("nil channels are ignored", func(t *testing.T) {
		preserveResponsesCapabilityRegistryOnUpdate(nil, origin)
		preserveResponsesCapabilityRegistryOnUpdate(&model.Channel{Id: 9001}, nil)
	})
}
