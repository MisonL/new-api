package dto

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/constant"
	"github.com/stretchr/testify/require"
)

func encryptedReplayObservationAt(status string, observedAt int64, ttlSeconds int64, evidence int) *ResponsesEncryptedReplayObservation {
	observation := &ResponsesEncryptedReplayObservation{
		Status:        status,
		Source:        ResponsesEncryptedReplayObservationSourceObservedCall,
		ObservedAt:    observedAt,
		EvidenceCount: evidence,
	}
	// Synthetic rejecting records represent genuine multi-caller evidence;
	// cases that exercise the single-caller guard attach users explicitly.
	if status == ResponsesEncryptedReplayObservationStatusRejected && evidence >= ResponsesEncryptedReplayRejectedEvidenceThreshold {
		observation.EvidenceUsers = []int{101, 102}
	}
	if ttlSeconds > 0 {
		observation.ExpiresAt = observedAt + ttlSeconds
	}
	return observation
}

func TestDescribeEncryptedReplayCapabilityObservationPrecedence(t *testing.T) {
	now := time.Now().UTC().Unix()
	manualSupported := true

	tests := []struct {
		name            string
		channelType     int
		settings        ChannelOtherSettings
		wantCapability  ResponsesEncryptedReasoningReplayCapability
		wantSource      string
		wantObservation bool
	}{
		{
			name:        "strip switch wins over fresh rejection",
			channelType: constant.ChannelTypeOpenAI,
			settings: ChannelOtherSettings{
				StripCodexEncryptedContext: true,
				ResponsesCapabilityRegistry: &ResponsesChannelCapabilityRegistry{
					EncryptedReplay: encryptedReplayObservationAt(ResponsesEncryptedReplayObservationStatusRejected, now-60, ResponsesEncryptedReplayRejectedTTLSeconds, ResponsesEncryptedReplayRejectedEvidenceThreshold),
				},
			},
			wantCapability: ResponsesEncryptedReasoningReplayCapabilityUnsupported,
			wantSource:     ResponsesEncryptedReplayResolutionSourceStripSetting,
		},
		{
			name:        "manual registry override wins over rejection observation",
			channelType: constant.ChannelTypeOpenAI,
			settings: ChannelOtherSettings{
				ResponsesCapabilityRegistry: &ResponsesChannelCapabilityRegistry{
					SupportsEncryptedReasoningReplay: &manualSupported,
					EncryptedReplay:                  encryptedReplayObservationAt(ResponsesEncryptedReplayObservationStatusRejected, now-60, ResponsesEncryptedReplayRejectedTTLSeconds, ResponsesEncryptedReplayRejectedEvidenceThreshold),
				},
			},
			wantCapability: ResponsesEncryptedReasoningReplayCapabilitySupported,
			wantSource:     ResponsesEncryptedReplayResolutionSourceManualSetting,
		},
		{
			name:        "fresh rejected observation with enough evidence rejects replay",
			channelType: constant.ChannelTypeOpenAI,
			settings: ChannelOtherSettings{
				ResponsesUpstreamProfile: ResponsesUpstreamProfileOfficialOpenAI,
				ResponsesCapabilityRegistry: &ResponsesChannelCapabilityRegistry{
					EncryptedReplay: encryptedReplayObservationAt(ResponsesEncryptedReplayObservationStatusRejected, now-60, ResponsesEncryptedReplayRejectedTTLSeconds, ResponsesEncryptedReplayRejectedEvidenceThreshold),
				},
			},
			wantCapability:  ResponsesEncryptedReasoningReplayCapabilityUnsupported,
			wantSource:      ResponsesEncryptedReplayResolutionSourceObservation,
			wantObservation: true,
		},
		{
			name:        "single rejection evidence stays on profile default",
			channelType: constant.ChannelTypeOpenAI,
			settings: ChannelOtherSettings{
				ResponsesUpstreamProfile: ResponsesUpstreamProfileOfficialOpenAI,
				ResponsesCapabilityRegistry: &ResponsesChannelCapabilityRegistry{
					EncryptedReplay: encryptedReplayObservationAt(ResponsesEncryptedReplayObservationStatusRejected, now-60, ResponsesEncryptedReplayRejectedTTLSeconds, 1),
				},
			},
			wantCapability: ResponsesEncryptedReasoningReplayCapabilitySupported,
			wantSource:     ResponsesEncryptedReplayResolutionSourceProfile,
		},
		{
			name:        "threshold evidence from a single caller stays on profile default",
			channelType: constant.ChannelTypeOpenAI,
			settings: ChannelOtherSettings{
				ResponsesUpstreamProfile: ResponsesUpstreamProfileOfficialOpenAI,
				ResponsesCapabilityRegistry: &ResponsesChannelCapabilityRegistry{
					EncryptedReplay: func() *ResponsesEncryptedReplayObservation {
						observation := encryptedReplayObservationAt(ResponsesEncryptedReplayObservationStatusRejected, now-60, ResponsesEncryptedReplayRejectedTTLSeconds, ResponsesEncryptedReplayRejectedEvidenceThreshold)
						observation.EvidenceUsers = []int{101}
						return observation
					}(),
				},
			},
			wantCapability: ResponsesEncryptedReasoningReplayCapabilitySupported,
			wantSource:     ResponsesEncryptedReplayResolutionSourceProfile,
		},
		{
			name:        "expired rejection observation is ignored",
			channelType: constant.ChannelTypeOpenAI,
			settings: ChannelOtherSettings{
				ResponsesCapabilityRegistry: &ResponsesChannelCapabilityRegistry{
					EncryptedReplay: encryptedReplayObservationAt(ResponsesEncryptedReplayObservationStatusRejected, now-7200, 3600, ResponsesEncryptedReplayRejectedEvidenceThreshold),
				},
			},
			wantCapability: ResponsesEncryptedReasoningReplayCapabilityUnknown,
			wantSource:     ResponsesEncryptedReplayResolutionSourceDefault,
		},
		{
			name:        "accepted observation never changes routing",
			channelType: constant.ChannelTypeOpenAI,
			settings: ChannelOtherSettings{
				ResponsesCapabilityRegistry: &ResponsesChannelCapabilityRegistry{
					EncryptedReplay: encryptedReplayObservationAt(ResponsesEncryptedReplayObservationStatusAccepted, now-60, ResponsesEncryptedReplayRejectedTTLSeconds, 50),
				},
			},
			wantCapability: ResponsesEncryptedReasoningReplayCapabilityUnknown,
			wantSource:     ResponsesEncryptedReplayResolutionSourceDefault,
		},
		{
			name:        "codex channel type default stays supported",
			channelType: constant.ChannelTypeCodex,
			settings: ChannelOtherSettings{
				ResponsesCapabilityRegistry: &ResponsesChannelCapabilityRegistry{
					EncryptedReplay: encryptedReplayObservationAt(ResponsesEncryptedReplayObservationStatusAccepted, now-60, ResponsesEncryptedReplayRejectedTTLSeconds, 3),
				},
			},
			wantCapability: ResponsesEncryptedReasoningReplayCapabilitySupported,
			wantSource:     ResponsesEncryptedReplayResolutionSourceDefault,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resolution := tc.settings.DescribeResponsesEncryptedReasoningReplayCapability(tc.channelType)
			require.Equal(t, tc.wantCapability, resolution.Capability)
			require.Equal(t, tc.wantSource, resolution.Source)
			require.Equal(t, tc.wantObservation, resolution.Observation != nil)
			require.Equal(t, tc.wantCapability, tc.settings.ResolveResponsesEncryptedReasoningReplayCapability(tc.channelType))
		})
	}
}

func TestResponsesChannelCapabilitySnapshotCarriesEncryptedReplayDetails(t *testing.T) {
	now := time.Now().UTC().Unix()
	observation := encryptedReplayObservationAt(ResponsesEncryptedReplayObservationStatusRejected, now-60, ResponsesEncryptedReplayRejectedTTLSeconds, ResponsesEncryptedReplayRejectedEvidenceThreshold)
	settings := ChannelOtherSettings{
		ResponsesCapabilityRegistry: &ResponsesChannelCapabilityRegistry{
			EncryptedReplay: observation,
		},
	}

	snapshot := settings.ResolveResponsesChannelCapability(constant.ChannelTypeOpenAI)
	require.Equal(t, ResponsesEncryptedReasoningReplayCapabilityUnsupported, snapshot.EncryptedReasoningReplayCapability)
	require.Equal(t, ResponsesEncryptedReplayResolutionSourceObservation, snapshot.EncryptedReasoningReplaySource)
	require.NotNil(t, snapshot.EncryptedReplayObservation)
	require.Equal(t, observation.EvidenceCount, snapshot.EncryptedReplayObservation.EvidenceCount)
	require.False(t, *snapshot.SupportsEncryptedReasoningReplay)
}

func TestEncryptedReplayObservationFreshness(t *testing.T) {
	now := time.Now().UTC()
	require.False(t, (*ResponsesEncryptedReplayObservation)(nil).IsFresh(now))
	require.True(t, encryptedReplayObservationAt(
		ResponsesEncryptedReplayObservationStatusRejected, 100, 0,
		ResponsesEncryptedReplayRejectedEvidenceThreshold).IsFresh(now))
	require.False(t, encryptedReplayObservationAt(
		ResponsesEncryptedReplayObservationStatusRejected, now.Unix()-7200, 3600,
		ResponsesEncryptedReplayRejectedEvidenceThreshold).IsFresh(now))
	require.True(t, encryptedReplayObservationAt(
		ResponsesEncryptedReplayObservationStatusRejected, now.Unix()-60, ResponsesEncryptedReplayRejectedTTLSeconds,
		ResponsesEncryptedReplayRejectedEvidenceThreshold).IsFresh(now))
	require.False(t, encryptedReplayObservationAt(
		ResponsesEncryptedReplayObservationStatusRejected, now.Unix()-60, ResponsesEncryptedReplayRejectedTTLSeconds,
		ResponsesEncryptedReplayRejectedEvidenceThreshold-1).Rejects())
	require.True(t, encryptedReplayObservationAt(
		ResponsesEncryptedReplayObservationStatusRejected, now.Unix()-60, ResponsesEncryptedReplayRejectedTTLSeconds,
		ResponsesEncryptedReplayRejectedEvidenceThreshold).Rejects())
	require.False(t, encryptedReplayObservationAt(
		ResponsesEncryptedReplayObservationStatusAccepted, now.Unix()-60, ResponsesEncryptedReplayRejectedTTLSeconds,
		ResponsesEncryptedReplayRejectedEvidenceThreshold).Rejects())
}

func TestEncryptedReplayObservationRejectsRequiresDistinctCallers(t *testing.T) {
	now := time.Now().UTC().Unix()
	observation := encryptedReplayObservationAt(
		ResponsesEncryptedReplayObservationStatusRejected, now-60,
		ResponsesEncryptedReplayRejectedTTLSeconds, ResponsesEncryptedReplayRejectedEvidenceThreshold)
	observation.EvidenceUsers = nil
	observation.MergeEvidenceUser(7)
	observation.MergeEvidenceUser(7)
	require.Equal(t, 1, observation.EvidenceUserCount())
	require.False(t, observation.Rejects(), "one caller repeating evidence must not flip the channel")

	observation.MergeEvidenceUser(0)
	require.Equal(t, 1, observation.EvidenceUserCount(), "unknown callers never count")

	observation.MergeEvidenceUser(8)
	require.Equal(t, 2, observation.EvidenceUserCount())
	require.True(t, observation.Rejects())

	for userID := 100; userID < 100+ResponsesEncryptedReplayObservationEvidenceUserCap+5; userID++ {
		observation.MergeEvidenceUser(userID)
	}
	require.LessOrEqual(t, len(observation.EvidenceUsers), ResponsesEncryptedReplayObservationEvidenceUserCap)
}
