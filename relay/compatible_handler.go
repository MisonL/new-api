package relay

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/samber/lo"

	"github.com/gin-gonic/gin"
)

// settleUsageAfterResponseError closes the billing session with any usage
// already observed before a response conversion/streaming error. Without
// this, the controller's error defer refunds the full pre-charge even though
// the upstream has consumed part of the request.
func settleUsageAfterResponseError(c *gin.Context, info *relaycommon.RelayInfo, usage any) {
	usageDto, ok := usage.(*dto.Usage)
	if !ok || usageDto == nil || info == nil {
		return
	}
	containsAudioTokens := usageDto.CompletionTokenDetails.AudioTokens > 0 || usageDto.PromptTokensDetails.AudioTokens > 0
	containsAudioRatios := ratio_setting.ContainsAudioRatio(info.OriginModelName) || ratio_setting.ContainsAudioCompletionRatio(info.OriginModelName)
	if containsAudioTokens && containsAudioRatios {
		service.PostAudioConsumeQuota(c, info, usageDto, "")
	} else {
		service.PostTextConsumeQuota(c, info, usageDto, nil)
	}
	// 本次尝试已按上游回报的 usage 结算。控制器随后若换渠道重放，重放那次
	// 不会再预扣（计费会话已存在），重放成功时的 Settle 又因会话已结算直接
	// 早退：成功那次一分不扣，消费日志却记了额度。把这件事记在请求上下文上，
	// 由 shouldRetry 禁止重放。
	if info.Billing == nil || !info.Billing.IsSettled() {
		return
	}
	if info.Billing.SettledQuota() != 0 {
		common.SetContextKey(c, constant.ContextKeyUsageSettledBeforeRelayError, true)
		return
	}
	// 结算金额为 0：delta 等于负的预扣额度，预扣费已整笔退还，这次尝试没有
	// 产生任何费用（例如上游只发 error 事件且没有回报 usage）。此时失败属于
	// 渠道级条件，必须保留换渠道 failover。会话已 settled 无法复用，丢弃引用
	// 让控制器的重试按正常路径重新预扣。
	info.ResetBillingMetadata(c)
}

// convertOpenAIRequestError 把协议转换失败分成三类，避免用同一个 500 + SkipRetry
// 掩盖可降级的渠道能力差异：
//
//  1. reasoning_effort 档位有效但当前模型渠道表达不了（例如只有 thinking.budget_tokens
//     的 Claude 渠道收到 max）：换一个 OpenAI 型渠道可能成功，因此按 400 返回且保留
//     failover，不标 SkipRetry。
//  2. reasoning_effort 档位本身无效：任何渠道都不会因此变好，按 400 并跳过重试。
//  3. 其它转换失败：保持既有语义（convert_request_failed + SkipRetry），本次改动不扩大
//     范围。
func convertOpenAIRequestError(err error) *types.NewAPIError {
	switch {
	case errors.Is(err, relaycommon.ErrReasoningEffortUnsupportedByModel):
		return types.NewErrorWithStatusCode(err, types.ErrorCodeInvalidRequest, http.StatusBadRequest)
	case errors.Is(err, relaycommon.ErrReasoningEffortInvalid):
		return types.NewErrorWithStatusCode(err, types.ErrorCodeInvalidRequest, http.StatusBadRequest,
			types.ErrOptionWithSkipRetry())
	default:
		return types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
	}
}

func TextHelper(c *gin.Context, info *relaycommon.RelayInfo) (newAPIError *types.NewAPIError) {
	info.InitChannelMeta(c)

	textReq, ok := info.Request.(*dto.GeneralOpenAIRequest)
	if !ok {
		return types.NewErrorWithStatusCode(fmt.Errorf("invalid request type, expected dto.GeneralOpenAIRequest, got %T", info.Request), types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}

	request, err := common.DeepCopy(textReq)
	if err != nil {
		return types.NewError(fmt.Errorf("failed to copy request to GeneralOpenAIRequest: %w", err), types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
	}

	if request.WebSearchOptions != nil {
		c.Set("chat_completion_web_search_context_size", request.WebSearchOptions.SearchContextSize)
	}

	err = helper.ModelMappedHelper(c, info, request)
	if err != nil {
		return types.NewError(err, types.ErrorCodeChannelModelMappedError, types.ErrOptionWithSkipRetry())
	}

	includeUsage := true
	// 判断用户是否需要返回使用情况
	if request.StreamOptions != nil {
		includeUsage = request.StreamOptions.IncludeUsage
	}

	// 如果不支持StreamOptions，将StreamOptions设置为nil
	if !info.SupportStreamOptions || !lo.FromPtrOr(request.Stream, false) {
		request.StreamOptions = nil
	} else {
		// 如果支持StreamOptions，且请求中没有设置StreamOptions，根据配置文件设置StreamOptions
		if constant.ForceStreamOption {
			request.StreamOptions = &dto.StreamOptions{
				IncludeUsage: true,
			}
		}
	}

	info.ShouldIncludeUsage = includeUsage

	adaptor := GetAdaptor(info.ApiType)
	if adaptor == nil {
		return types.NewError(fmt.Errorf("invalid api type: %d", info.ApiType), types.ErrorCodeInvalidApiType, types.ErrOptionWithSkipRetry())
	}
	adaptor.Init(info)

	passThroughGlobal := model_setting.GlobalSettingsSnapshot().PassThroughRequestEnabled
	if info.RelayMode == relayconstant.RelayModeChatCompletions &&
		!passThroughGlobal &&
		!info.ChannelSetting.PassThroughBodyEnabled &&
		service.ShouldChatCompletionsUseResponsesGlobal(info.ChannelId, info.ChannelType, info.OriginModelName) {
		if err := applySystemPromptIfNeeded(c, info, request); err != nil {
			return types.NewErrorWithStatusCode(err, types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
		}
		usage, newApiErr := chatCompletionsViaResponses(c, info, adaptor, request)
		if newApiErr != nil {
			// 与兄弟路径同一门禁：上游已回报 usage 后失败（流中断、转换
			// 错误等），先按已观测 usage 结算，否则错误 defer 会把整笔
			// 预扣退还，已交付的内容变成免费。
			settleUsageAfterResponseError(c, info, usage)
			return newApiErr
		}

		var containAudioTokens = usage.CompletionTokenDetails.AudioTokens > 0 || usage.PromptTokensDetails.AudioTokens > 0
		var containsAudioRatios = ratio_setting.ContainsAudioRatio(info.OriginModelName) || ratio_setting.ContainsAudioCompletionRatio(info.OriginModelName)

		if containAudioTokens && containsAudioRatios {
			service.PostAudioConsumeQuota(c, info, usage, "")
		} else {
			service.PostTextConsumeQuota(c, info, usage, nil)
		}
		return nil
	}

	var requestBody io.Reader

	if passThroughGlobal || info.ChannelSetting.PassThroughBodyEnabled {
		// Body is forwarded verbatim; the repair never rewrites pass-through.
		recordToolHistoryRepairSkipped(info, toolHistoryRepairEntryOpenAIChat, relaycommon.ToolHistoryRepairReasonPassthrough)
		storage, err := common.GetBodyStorage(c)
		if err != nil {
			return types.NewErrorWithStatusCode(err, types.ErrorCodeReadRequestBodyFailed, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
		}
		// The failure-time audit needs the bytes the upstream actually got.
		// Pass-through bodies live in storage, so materialize them only when
		// the channel opted into repair or the parsed request carries tool
		// fields; plain traffic stays streamed from storage untouched.
		if info.ChannelSetting.RepairToolHistory || openAIRequestHasToolHistoryMarkers(request) {
			if bodyBytes, bErr := storage.Bytes(); bErr == nil {
				mountOutboundBodyForAudit(info, bodyBytes)
			}
		}
		if common.DebugEnabled {
			if debugBytes, bErr := storage.Bytes(); bErr == nil {
				println("requestBody: ", string(debugBytes))
			}
		}
		info.UpstreamRequestBodySize = storage.Size()
		info.UpstreamRequestGetBody = func() (io.ReadCloser, error) { return common.NewBodyStorageReader(storage) }
		requestBody = common.ReaderOnly(storage)
	} else {
		convertedRequest, err := adaptor.ConvertOpenAIRequest(c, info, request)
		if err != nil {
			return convertOpenAIRequestError(err)
		}
		relaycommon.AppendRequestConversionFromRequest(info, convertedRequest)

		if request, ok := convertedRequest.(*dto.GeneralOpenAIRequest); ok {
			if err := applySystemPromptIfNeeded(c, info, request); err != nil {
				return types.NewErrorWithStatusCode(err, types.ErrorCodeConvertRequestFailed, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
			}
		}

		jsonData, err := common.Marshal(convertedRequest)
		if err != nil {
			return types.NewError(err, types.ErrorCodeJsonMarshalFailed, types.ErrOptionWithSkipRetry())
		}

		// remove disabled fields for OpenAI API
		jsonData, err = relaycommon.RemoveDisabledFields(jsonData, info.ChannelOtherSettings, false)
		if err != nil {
			return types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
		}

		// apply param override
		if len(info.ParamOverride) > 0 {
			jsonData, err = relaycommon.ApplyParamOverrideWithRelayInfo(jsonData, info)
			if err != nil {
				return newAPIErrorFromParamOverride(err)
			}
		}

		// Repair runs on the final body: override rules may have deleted or
		// rewritten tool_calls and reintroduced orphans.
		jsonData, repairErr := applyToolHistoryRepair(c, info, toolHistoryRepairEntryOpenAIChat, jsonData)
		if repairErr != nil {
			return repairErr
		}
		mountOutboundBodyForAudit(info, jsonData)

		logger.LogDebug(c, fmt.Sprintf("text request body: %s", string(jsonData)))

		requestBody = bytes.NewBuffer(jsonData)
	}

	var httpResp *http.Response
	resp, err := adaptor.DoRequest(c, info, requestBody)
	if err != nil {
		return types.NewOpenAIError(err, types.ErrorCodeDoRequestFailed, http.StatusInternalServerError)
	}

	statusCodeMappingStr := c.GetString("status_code_mapping")

	if resp != nil {
		httpResp = resp.(*http.Response)
		info.IsStream = helper.ShouldTreatAsEventStream(httpResp, info.IsStream)
		if httpResp.StatusCode != http.StatusOK {
			newApiErr := service.RelayErrorHandler(c.Request.Context(), httpResp, false)
			// reset status code 重置状态码
			service.ResetStatusCode(newApiErr, statusCodeMappingStr)
			return newApiErr
		}
	}

	usage, newApiErr := adaptor.DoResponse(c, httpResp, info)
	if newApiErr != nil {
		settleUsageAfterResponseError(c, info, usage)
		// reset status code 重置状态码
		service.ResetStatusCode(newApiErr, statusCodeMappingStr)
		return newApiErr
	}

	// 成功响应也可能没有 usage（例如智谱流式缺少 meta 终止事件），
	// PostTextConsumeQuota 的 nil 分支会按估算 token 计费；这里不能解引用。
	textUsage, _ := usage.(*dto.Usage)
	var containAudioTokens = textUsage != nil &&
		(textUsage.CompletionTokenDetails.AudioTokens > 0 || textUsage.PromptTokensDetails.AudioTokens > 0)
	var containsAudioRatios = ratio_setting.ContainsAudioRatio(info.OriginModelName) || ratio_setting.ContainsAudioCompletionRatio(info.OriginModelName)

	if containAudioTokens && containsAudioRatios {
		service.PostAudioConsumeQuota(c, info, textUsage, "")
	} else {
		service.PostTextConsumeQuota(c, info, textUsage, nil)
	}
	return nil
}
