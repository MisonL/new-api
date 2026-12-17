package controller

import (
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// GetChannelCapability returns the resolved encrypted reasoning replay
// capability for one channel together with the provenance of the conclusion
// and the preflight skip counters observed by this process in the last 24h.
func GetChannelCapability(c *gin.Context) {
	channelID, err := strconv.Atoi(c.Param("id"))
	if err != nil || channelID <= 0 {
		c.JSON(http.StatusOK, gin.H{"success": false, "message": "无效的渠道 ID"})
		return
	}
	channel, err := model.GetChannelById(channelID, true)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    channelCapabilityPayload(channel, channel.GetOtherSettings()),
	})
}

// ClearChannelEncryptedReplayObservation removes observed encrypted reasoning
// replay evidence for one channel. This is the recovery path for a rejection
// conclusion that later turns out to be misattributed.
func ClearChannelEncryptedReplayObservation(c *gin.Context) {
	channelID, err := strconv.Atoi(c.Param("id"))
	if err != nil || channelID <= 0 {
		c.JSON(http.StatusOK, gin.H{"success": false, "message": "无效的渠道 ID"})
		return
	}
	channel, err := model.GetChannelById(channelID, true)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"success": false, "message": err.Error()})
		return
	}
	settings, err := model.ClearResponsesEncryptedReplayObservation(channelID)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    channelCapabilityPayload(channel, settings),
	})
}

func channelCapabilityPayload(channel *model.Channel, settings dto.ChannelOtherSettings) gin.H {
	resolution := settings.DescribeResponsesEncryptedReasoningReplayCapability(channel.Type)
	encrypted := gin.H{
		"capability":                    string(resolution.Capability),
		"source":                        resolution.Source,
		"strip_codex_encrypted_context": settings.StripCodexEncryptedContext,
		"upstream_profile":              string(settings.NormalizedResponsesUpstreamProfile()),
	}
	if registry := settings.ResponsesCapabilityRegistry; registry != nil {
		if registry.SupportsEncryptedReasoningReplay != nil {
			encrypted["manual_setting"] = *registry.SupportsEncryptedReasoningReplay
		}
		if registry.EncryptedReplay != nil {
			encrypted["observation"] = registry.EncryptedReplay
			encrypted["observation_effective"] = resolution.Source == dto.ResponsesEncryptedReplayResolutionSourceObservation
		}
	}

	skipCounts := service.SnapshotResponsesChannelSkipCounts(channel.Id)
	skipRows := make([]gin.H, 0, len(skipCounts))
	for _, row := range skipCounts {
		skipRows = append(skipRows, gin.H{"reason": row.Reason, "count": row.Count})
	}
	return gin.H{
		"channel_id":                 channel.Id,
		"channel_name":               channel.Name,
		"channel_type":               channel.Type,
		"status":                     channel.Status,
		"encrypted_reasoning_replay": encrypted,
		"skip_counts_24h":            skipRows,
		"skip_counts_source":         "process_memory_single_instance",
	}
}
