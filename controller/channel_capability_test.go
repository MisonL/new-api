package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestChannelCapabilityEndpoint(t *testing.T) {
	setupChannelControllerTestDB(t)
	channel := &model.Channel{
		Id:     9005,
		Name:   "capability-endpoint",
		Key:    "test-key",
		Status: 1,
		Group:  "default",
		Models: "gpt-6.1-sol",
	}
	now := time.Now().UTC().Unix()
	channel.SetOtherSettings(dto.ChannelOtherSettings{
		ResponsesCapabilityRegistry: &dto.ResponsesChannelCapabilityRegistry{
			EncryptedReplay: &dto.ResponsesEncryptedReplayObservation{
				Status:        dto.ResponsesEncryptedReplayObservationStatusRejected,
				Source:        dto.ResponsesEncryptedReplayObservationSourceObservedCall,
				ObservedAt:    now - 60,
				ExpiresAt:     now + dto.ResponsesEncryptedReplayRejectedTTLSeconds,
				EvidenceCount: dto.ResponsesEncryptedReplayRejectedEvidenceThreshold,
				EvidenceUsers: []int{101, 102},
				Model:         "gpt-6.1-sol",
			},
		},
	})
	require.NoError(t, model.DB.Delete(&model.Channel{}, channel.Id).Error)
	t.Cleanup(func() {
		require.NoError(t, model.DB.Delete(&model.Channel{}, channel.Id).Error)
	})
	require.NoError(t, model.DB.Create(channel).Error)

	service.RecordResponsesRoutingChannelSkip(channel.Id, "unsupported_encrypted_reasoning_replay")
	service.RecordResponsesRoutingChannelSkip(channel.Id, "unsupported_encrypted_reasoning_replay")

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/api/channel/:id/capability", GetChannelCapability)
	router.DELETE("/api/channel/:id/capability/observation", ClearChannelEncryptedReplayObservation)

	type capabilityData struct {
		ChannelID                int `json:"channel_id"`
		EncryptedReasoningReplay struct {
			Capability           string                                   `json:"capability"`
			Source               string                                   `json:"source"`
			Observation          *dto.ResponsesEncryptedReplayObservation `json:"observation"`
			ObservationEffective bool                                     `json:"observation_effective"`
		} `json:"encrypted_reasoning_replay"`
		SkipCounts []struct {
			Reason string `json:"reason"`
			Count  int64  `json:"count"`
		} `json:"skip_counts_24h"`
		SkipCountsSource string `json:"skip_counts_source"`
	}
	type capabilityResponse struct {
		Success bool           `json:"success"`
		Data    capabilityData `json:"data"`
	}

	request := func(method string, target string) capabilityResponse {
		t.Helper()
		recorder := httptest.NewRecorder()
		req := httptest.NewRequest(method, target, nil)
		router.ServeHTTP(recorder, req)
		require.Equal(t, http.StatusOK, recorder.Code)
		var response capabilityResponse
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
		return response
	}

	response := request(http.MethodGet, "/api/channel/9005/capability")
	require.True(t, response.Success)
	require.Equal(t, 9005, response.Data.ChannelID)
	require.Equal(t, string(dto.ResponsesEncryptedReasoningReplayCapabilityUnsupported), response.Data.EncryptedReasoningReplay.Capability)
	require.Equal(t, dto.ResponsesEncryptedReplayResolutionSourceObservation, response.Data.EncryptedReasoningReplay.Source)
	require.NotNil(t, response.Data.EncryptedReasoningReplay.Observation)
	require.True(t, response.Data.EncryptedReasoningReplay.ObservationEffective)
	require.Len(t, response.Data.SkipCounts, 1)
	require.Equal(t, "unsupported_encrypted_reasoning_replay", response.Data.SkipCounts[0].Reason)
	require.Equal(t, int64(2), response.Data.SkipCounts[0].Count)
	require.Equal(t, "process_memory_single_instance", response.Data.SkipCountsSource)

	response = request(http.MethodDelete, "/api/channel/9005/capability/observation")
	require.True(t, response.Success)
	require.Equal(t, string(dto.ResponsesEncryptedReasoningReplayCapabilityUnknown), response.Data.EncryptedReasoningReplay.Capability)
	require.Equal(t, dto.ResponsesEncryptedReplayResolutionSourceDefault, response.Data.EncryptedReasoningReplay.Source)
	require.Nil(t, response.Data.EncryptedReasoningReplay.Observation)

	var persisted model.Channel
	require.NoError(t, model.DB.First(&persisted, channel.Id).Error)
	require.Nil(t, persisted.GetOtherSettings().ResponsesCapabilityRegistry.EncryptedReplay)
}

func TestGetChannelCapabilityRejectsUnknownChannel(t *testing.T) {
	setupChannelControllerTestDB(t)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/api/channel/:id/capability", GetChannelCapability)

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/channel/99999999/capability", nil))
	require.Equal(t, http.StatusOK, recorder.Code)
	var response struct {
		Success bool `json:"success"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.False(t, response.Success)
}
