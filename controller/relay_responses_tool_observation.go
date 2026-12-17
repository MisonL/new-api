package controller

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
)

func recordResponsesToolCapabilityObservation(c *gin.Context, info *relaycommon.RelayInfo) {
	if c == nil || info == nil || info.ChannelMeta == nil || info.RelayMode != relayconstant.RelayModeResponses {
		return
	}
	observation, ok := responsesToolCapabilityObservationFromContext(c, time.Now().UTC())
	if !ok {
		return
	}
	observation.Model = info.OriginModelName
	observation.Profile = string(info.ChannelOtherSettings.NormalizedResponsesUpstreamProfile())
	observation.Transport = responsesToolCapabilityObservationTransport(info.RequestURLPath)
	settings, err := model.MarkResponsesToolCapabilityObservation(info.ChannelMeta.ChannelId, observation)
	if err != nil {
		logger.LogError(c, fmt.Sprintf("mark responses tool capability observation failed: %s", err.Error()))
		return
	}
	if settings.ResponsesCapabilityRegistry == nil {
		return
	}
	info.ChannelOtherSettings = settings
	info.ChannelMeta.ChannelOtherSettings = settings
	common.SetContextKey(c, constant.ContextKeyChannelOtherSetting, settings)
	logResponsesToolCapabilityConflicts(c, info.ChannelMeta.ChannelId, settings, observation)
}

func responsesToolCapabilityObservationTransport(requestURLPath string) string {
	if queryIndex := strings.IndexByte(requestURLPath, '?'); queryIndex >= 0 {
		requestURLPath = requestURLPath[:queryIndex]
	}
	return strings.TrimSpace(requestURLPath)
}

func recordResponsesStreamOptionsIncludeUsageCapabilityObservation(c *gin.Context, info *relaycommon.RelayInfo) {
	if c == nil || info == nil || info.ChannelMeta == nil || info.RelayMode != relayconstant.RelayModeResponses ||
		!common.GetContextKeyBool(c, constant.ContextKeyResponsesStreamOptionsIncludeUsageRetry) ||
		common.GetContextKeyInt(c, constant.ContextKeyResponsesStreamOptionsIncludeUsageRetryChannelID) != info.ChannelMeta.ChannelId {
		return
	}

	observation := dto.ResponsesCapabilityObservation{
		ObservedAt: time.Now().UTC().Unix(),
		StatusCode: http.StatusBadRequest,
		ErrorCode:  "unknown_parameter",
		Reason:     "stream_options.include_usage",
	}
	settings, err := model.MarkResponsesStreamOptionsIncludeUsageUnsupported(info.ChannelMeta.ChannelId, observation)
	if err != nil {
		logger.LogError(c, fmt.Sprintf("mark responses stream options include_usage capability failed: %s", err.Error()))
		return
	}
	if settings.ResponsesCapabilityRegistry == nil {
		return
	}
	info.ChannelOtherSettings = settings
	info.ChannelMeta.ChannelOtherSettings = settings
	common.SetContextKey(c, constant.ContextKeyChannelOtherSetting, settings)
	if settings.ResponsesCapabilityRegistry.SupportsStreamOptionsIncludeUsage != nil &&
		*settings.ResponsesCapabilityRegistry.SupportsStreamOptionsIncludeUsage {
		logger.LogWarn(c, fmt.Sprintf(
			"responses stream options include_usage observation conflicts with explicit channel settings: channel_id=%d",
			info.ChannelMeta.ChannelId,
		))
	}
}

func responsesToolCapabilityObservationFromContext(c *gin.Context, observedAt time.Time) (dto.ResponsesToolCapabilityObservation, bool) {
	if c == nil {
		return dto.ResponsesToolCapabilityObservation{}, false
	}
	observation := dto.ResponsesToolCapabilityObservation{
		ObservedAt:        observedAt.UTC().Unix(),
		Source:            common.GetContextKeyString(c, constant.ContextKeyResponsesToolCapabilityObservationSource),
		CustomToolCall:    common.GetContextKeyBool(c, constant.ContextKeyResponsesObservedCustomToolCall),
		NamespaceToolCall: common.GetContextKeyBool(c, constant.ContextKeyResponsesObservedNamespaceToolCall),
		ToolSearchCall:    common.GetContextKeyBool(c, constant.ContextKeyResponsesObservedToolSearchCall),
	}
	return observation, observation.HasEvidence()
}

func logResponsesToolCapabilityConflicts(c *gin.Context, channelID int, settings dto.ChannelOtherSettings, observation dto.ResponsesToolCapabilityObservation) {
	conflicts := make([]string, 0, 3)
	if observation.CustomToolCall && settings.ExplicitlyDisablesResponsesCustomTools() {
		conflicts = append(conflicts, "custom")
	}
	if observation.NamespaceToolCall && settings.ExplicitlyDisablesResponsesNamespaceTools() {
		conflicts = append(conflicts, "namespace")
	}
	if observation.ToolSearchCall && settings.ExplicitlyDisablesResponsesToolSearch() {
		conflicts = append(conflicts, "tool_search")
	}
	if len(conflicts) == 0 {
		return
	}
	logger.LogWarn(c, fmt.Sprintf(
		"responses tool capability observation conflicts with explicit channel settings: channel_id=%d capabilities=%v",
		channelID,
		conflicts,
	))
}
