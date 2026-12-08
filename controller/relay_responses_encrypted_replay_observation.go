package controller

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
)

// recordResponsesEncryptedReplayObservation turns an attributable upstream
// rejection of opaque encrypted reasoning into channel capability evidence.
//
// The observation must never be anchored on noise:
//   - channel test traffic does not represent production replay capability;
//   - a failure that triggered the local strip-and-retry recovery
//     (ContextKeyResponsesEncryptedContextRetry) says the gateway masked the
//     problem, not that the upstream chain rejects replay in principle;
//   - only 4xx responses whose message names the encrypted content count as
//     evidence; transport, quota, auth and generic parameter errors do not.
func recordResponsesEncryptedReplayObservation(c *gin.Context, info *relaycommon.RelayInfo, newAPIError *types.NewAPIError) {
	if c == nil || info == nil || info.ChannelMeta == nil || newAPIError == nil {
		return
	}
	if info.IsChannelTest {
		return
	}
	if !relaycommon.IsResponsesOpaqueEncryptedReplay(c) {
		return
	}
	if common.GetContextKeyBool(c, constant.ContextKeyResponsesEncryptedContextRetry) {
		return
	}
	if !isResponsesEncryptedReplayRejectionSignature(newAPIError) {
		return
	}
	observation := dto.ResponsesEncryptedReplayObservation{
		Status:     dto.ResponsesEncryptedReplayObservationStatusRejected,
		Source:     dto.ResponsesEncryptedReplayObservationSourceObservedCall,
		ObservedAt: time.Now().UTC().Unix(),
		Model:      info.OriginModelName,
		Reason:     common.LocalLogPreview(newAPIError.MaskSensitiveErrorWithStatusCode()),
	}
	settings, err := model.MarkResponsesEncryptedReplayObservation(info.ChannelMeta.ChannelId, observation)
	if err != nil {
		logger.LogError(c, fmt.Sprintf("mark responses encrypted replay observation failed: %s", err.Error()))
		return
	}
	if settings.ResponsesCapabilityRegistry == nil {
		return
	}
	info.ChannelOtherSettings = settings
	info.ChannelMeta.ChannelOtherSettings = settings
	common.SetContextKey(c, constant.ContextKeyChannelOtherSetting, settings)
}

// recordResponsesEncryptedReplayAcceptedObservation records diagnostic-only
// evidence that an opaque replay request was served without rejection. The
// write is refreshed at coarse granularity by the model layer; accepted
// observations never change routing.
func recordResponsesEncryptedReplayAcceptedObservation(c *gin.Context, info *relaycommon.RelayInfo) {
	if c == nil || info == nil || info.ChannelMeta == nil || info.IsChannelTest {
		return
	}
	if !relaycommon.IsResponsesOpaqueEncryptedReplay(c) {
		return
	}
	observation := dto.ResponsesEncryptedReplayObservation{
		Status:     dto.ResponsesEncryptedReplayObservationStatusAccepted,
		Source:     dto.ResponsesEncryptedReplayObservationSourceObservedCall,
		ObservedAt: time.Now().UTC().Unix(),
		Model:      info.OriginModelName,
	}
	settings, err := model.MarkResponsesEncryptedReplayObservation(info.ChannelMeta.ChannelId, observation)
	if err != nil {
		logger.LogError(c, fmt.Sprintf("mark responses encrypted replay observation failed: %s", err.Error()))
		return
	}
	if settings.ResponsesCapabilityRegistry == nil {
		return
	}
	info.ChannelOtherSettings = settings
	info.ChannelMeta.ChannelOtherSettings = settings
	common.SetContextKey(c, constant.ContextKeyChannelOtherSetting, settings)
}

// isResponsesEncryptedReplayRejectionSignature matches upstream 4xx messages
// that attribute the rejection to the opaque encrypted content itself.
// Rate limiting (429) is explicitly excluded: a quota message that happens to
// echo the request body says nothing about replay capability.
func isResponsesEncryptedReplayRejectionSignature(err *types.NewAPIError) bool {
	if err == nil {
		return false
	}
	if err.StatusCode < 400 || err.StatusCode >= 500 || err.StatusCode == http.StatusTooManyRequests {
		return false
	}
	message := strings.ToLower(err.Error())
	for _, indicator := range []string{
		"encrypted_content",
		"encrypted content",
		"encrypted reasoning",
		"invalid_encrypted_content",
	} {
		if strings.Contains(message, indicator) {
			return true
		}
	}
	return false
}
