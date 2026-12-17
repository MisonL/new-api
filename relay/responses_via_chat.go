package relay

import (
	"bytes"
	"fmt"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relay/channel"
	openaichannel "github.com/QuantumNous/new-api/relay/channel/openai"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
)

func responsesViaChat(c *gin.Context, info *relaycommon.RelayInfo, adaptor channel.Adaptor, request *dto.OpenAIResponsesRequest, options service.ResponsesChatCompatibilityOptions) (*dto.Usage, *types.NewAPIError) {
	if request != nil {
		hasOpaqueEncryptedContent, err := service.ResponsesInputHasOpaqueEncryptedContent(relaycommon.GinRequestContext(c), request.Input)
		if err != nil {
			return nil, newResponsesConvertRequestError(err)
		}
		if hasOpaqueEncryptedContent {
			channelID := 0
			if info != nil {
				channelID = info.ChannelId
			}
			markResponsesEncryptedReasoningReplayDecision(c, dto.ResponsesEncryptedReasoningReplayCapabilityUnsupported)
			return nil, relaycommon.NewResponsesEncryptedReasoningReplayUnsupportedError(channelID)
		}
		normalizedInput, normalizeResult, err := relaycommon.NormalizeResponsesInputItemIDs(request.Input)
		if err != nil {
			return nil, newResponsesConvertRequestError(err)
		}
		if normalizeResult.RemovedCount > 0 {
			normalizedRequest := *request
			normalizedRequest.Input = normalizedInput
			request = &normalizedRequest
			common.SetContextKey(c, constant.ContextKeyResponsesInputItemIDNormalizationRemovedCount, normalizeResult.RemovedCount)
		}
		strippedRequest, stripped := relaycommon.StripResponsesReasoningContext(*request)
		if stripped {
			request = &strippedRequest
			common.SetContextKey(c, constant.ContextKeyResponsesReasoningContextAction, "stripped_by_chat_compatibility")
			channelID := 0
			model := strippedRequest.Model
			if info != nil {
				channelID = info.ChannelId
				model = info.OriginModelName
			}
			common.SysLog(fmt.Sprintf(
				"responses reasoning context stripped for Chat Completions compatibility: channel_id=%d model=%s",
				channelID,
				model,
			))
		}
	}
	responsesJSON, err := common.Marshal(request)
	if err != nil {
		return nil, types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
	}

	responsesJSON, err = relaycommon.RemoveDisabledFields(responsesJSON, info.ChannelOtherSettings, false)
	if err != nil {
		return nil, types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
	}

	if len(info.ParamOverride) > 0 {
		responsesJSON, err = relaycommon.ApplyParamOverrideWithRelayInfo(responsesJSON, info)
		if err != nil {
			return nil, newAPIErrorFromParamOverride(err)
		}
	}

	var overriddenResponsesReq dto.OpenAIResponsesRequest
	if err := common.Unmarshal(responsesJSON, &overriddenResponsesReq); err != nil {
		return nil, types.NewError(err, types.ErrorCodeChannelParamOverrideInvalid, types.ErrOptionWithSkipRetry())
	}

	convertedResponsesReq, appliedSyntheticCompact, visibleOnlySyntheticCompact, applyInfo, err := service.ApplySyntheticCompactStateOrVisibleOnlyWithInfo(
		relaycommon.GinRequestContext(c),
		service.SyntheticCompactScopeFromSource(info),
		overriddenResponsesReq,
	)
	service.SetSyntheticCompactApplyInfo(c, applyInfo)
	if err != nil {
		return nil, types.NewErrorWithStatusCode(err, types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}
	if visibleOnlySyntheticCompact {
		overriddenResponsesReq = convertedResponsesReq
		service.MarkResponsesCompactVisibleOnlyFallback(c, info, "stale_local_synthetic_state_visible_only")
	} else if appliedSyntheticCompact {
		overriddenResponsesReq = convertedResponsesReq
		common.SetContextKey(c, constant.ContextKeyResponsesPreviousIDAction, "cleared_by_synthetic_restore")
	}
	markResponsesChatCompatIgnoredEncryptedInclude(c, overriddenResponsesReq.Include)

	chatReq, toolState, err := service.ResponsesRequestToChatCompletionsRequestWithState(&overriddenResponsesReq, options)
	if err != nil {
		return nil, types.NewErrorWithStatusCode(err, types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}
	if err := applySystemPromptIfNeeded(c, info, chatReq); err != nil {
		return nil, types.NewErrorWithStatusCode(err, types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}
	info.AppendRequestConversion(types.RelayFormatOpenAI)

	savedRelayMode := info.RelayMode
	savedRequestURLPath := info.RequestURLPath
	previousBridgeMarker, hadBridgeMarker := common.GetContextKey(c, constant.ContextKeyResponsesToolCapabilityObservationBridged)
	defer func() {
		info.RelayMode = savedRelayMode
		info.RequestURLPath = savedRequestURLPath
		if hadBridgeMarker {
			common.SetContextKey(c, constant.ContextKeyResponsesToolCapabilityObservationBridged, previousBridgeMarker)
		} else {
			common.SetContextKey(c, constant.ContextKeyResponsesToolCapabilityObservationBridged, false)
		}
	}()

	common.SetContextKey(c, constant.ContextKeyResponsesToolCapabilityObservationBridged, true)
	info.RelayMode = relayconstant.RelayModeChatCompletions
	info.RequestURLPath = "/v1/chat/completions"

	convertedRequest, err := adaptor.ConvertOpenAIRequest(c, info, chatReq)
	if err != nil {
		return nil, types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
	}
	relaycommon.AppendRequestConversionFromRequest(info, convertedRequest)

	jsonData, err := common.Marshal(convertedRequest)
	if err != nil {
		return nil, types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
	}

	jsonData, err = relaycommon.RemoveDisabledFields(jsonData, info.ChannelOtherSettings, false)
	if err != nil {
		return nil, types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
	}

	resp, err := adaptor.DoRequest(c, info, bytes.NewBuffer(jsonData))
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeDoRequestFailed, http.StatusInternalServerError)
	}
	if resp == nil {
		return nil, types.NewOpenAIError(nil, types.ErrorCodeBadResponse, http.StatusInternalServerError)
	}

	statusCodeMappingStr := c.GetString("status_code_mapping")
	httpResp := resp.(*http.Response)
	info.IsStream = helper.ShouldTreatAsEventStream(httpResp, info.IsStream)
	if httpResp.StatusCode != http.StatusOK {
		newApiErr := service.RelayErrorHandler(c.Request.Context(), httpResp, false)
		service.ResetStatusCode(newApiErr, statusCodeMappingStr)
		return nil, newApiErr
	}

	if info.IsStream {
		usage, newApiErr := openaichannel.OaiChatToResponsesStreamHandlerWithOptionsAndState(c, info, httpResp, options, toolState)
		if newApiErr != nil {
			service.ResetStatusCode(newApiErr, statusCodeMappingStr)
			return nil, newApiErr
		}
		return usage, nil
	}

	usage, newApiErr := openaichannel.OaiChatToResponsesHandlerWithOptionsAndState(c, info, httpResp, options, toolState)
	if newApiErr != nil {
		service.ResetStatusCode(newApiErr, statusCodeMappingStr)
		return nil, newApiErr
	}
	return usage, nil
}

func markResponsesChatCompatIgnoredEncryptedInclude(c *gin.Context, raw []byte) {
	if c == nil {
		return
	}
	jsonType := common.GetJsonType(raw)
	if jsonType != "array" {
		return
	}
	var includeValues []string
	if err := common.Unmarshal(raw, &includeValues); err != nil {
		return
	}
	for _, includeValue := range includeValues {
		if strings.TrimSpace(includeValue) == "reasoning.encrypted_content" {
			common.SetContextKey(c, constant.ContextKeyResponsesChatCompatIgnoredEncryptedInclude, true)
			return
		}
	}
}
