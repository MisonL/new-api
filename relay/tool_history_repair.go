package relay

import (
	"fmt"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"

	"github.com/gin-gonic/gin"
)

const (
	toolHistoryRepairEntryOpenAIChat       = "openai_chat"
	toolHistoryRepairEntryClaudeChat       = "claude_chat"
	toolHistoryRepairEntryChatViaResponses = "chat_via_responses"
)

// recordToolHistoryRepairSkipped records why an attempt did not repair the
// outbound body. The audit is only produced when the channel switch is on:
// with the switch off the feature is invisible (no field, no cost).
func recordToolHistoryRepairSkipped(info *relaycommon.RelayInfo, entry string, reason string) {
	if info == nil || !info.ChannelSetting.RepairToolHistory {
		return
	}
	info.ToolHistoryRepair = &relaycommon.ToolHistoryRepairStats{
		Algorithm: relaycommon.ToolHistoryRepairAlgorithm,
		Entry:     entry,
		Status:    relaycommon.ToolHistoryRepairStatusSkipped,
		Reason:    reason,
	}
}

// mountOutboundBodyForAudit retains the final outbound body of this attempt for
// the failure-time tool-history audit in recordRelayErrorLog. With the repair
// switch on the body is always kept (the repair may have removed the markers);
// with it off the body is kept only when it actually carries OpenAI tool
// markers, so plain traffic pays no memory. Claude-shaped bodies are never
// mounted: the analyzer reads OpenAI message fields only and would report
// false zeros on a body whose tool blocks live in content arrays.
// InitChannelMeta clears the mount per attempt, so a retry never audits a
// previous channel's body.
func mountOutboundBodyForAudit(info *relaycommon.RelayInfo, body []byte) {
	if info == nil {
		return
	}
	// 合并单遍扫描：只有 repair 开启时才需要 Claude 形状位（与旧实现的
	// 短路行为一致——markers 命中直接挂载，repair 关闭时不求 Claude 位）。
	needClaudeBit := info.ChannelSetting.RepairToolHistory
	openAIMarkers, claudeLike := relaycommon.ScanOutboundToolMarkers(body, needClaudeBit)
	if openAIMarkers {
		info.OutboundRequestBodyForAudit = body
		return
	}
	if needClaudeBit && !claudeLike {
		info.OutboundRequestBodyForAudit = body
	}
}

// openAIRequestHasToolHistoryMarkers is the cheap parsed-request twin of
// relaycommon.HasOpenAIToolHistoryMarkers, used by the pass-through branch to
// avoid materializing a disk-backed body for traffic that never mentions tools.
func openAIRequestHasToolHistoryMarkers(request *dto.GeneralOpenAIRequest) bool {
	if request == nil {
		return false
	}
	for _, message := range request.Messages {
		if len(message.ToolCalls) > 0 || message.ToolCallId != "" {
			return true
		}
	}
	return false
}

// applyToolHistoryRepair runs the drop-only tool-history repair on the final
// outbound body of one channel attempt. It must be called after param_override:
// override rules can delete or rewrite tool_calls and would otherwise recreate
// the very orphans this repair removes.
//
// The audit is stored on info for this attempt only (reset in InitChannelMeta).
// When CountToken is on and the repair changed the body, the working prompt
// estimate is recomputed from what is actually sent; the inbound snapshot used
// by expression billing is left untouched.
func applyToolHistoryRepair(c *gin.Context, info *relaycommon.RelayInfo, entry string, body []byte) ([]byte, *types.NewAPIError) {
	if info == nil || !info.ChannelSetting.RepairToolHistory {
		return body, nil
	}
	if model_setting.GlobalSettingsSnapshot().PassThroughRequestEnabled || info.ChannelSetting.PassThroughBodyEnabled {
		recordToolHistoryRepairSkipped(info, entry, relaycommon.ToolHistoryRepairReasonPassthrough)
		restoreWorkingEstimate(info)
		return body, nil
	}
	if !relaycommon.HasOpenAIToolHistoryMarkers(body) {
		recordToolHistoryRepairSkipped(info, entry, relaycommon.ToolHistoryRepairSkipReason(body))
		restoreWorkingEstimate(info)
		return body, nil
	}

	out, repaired, changed, err := relaycommon.RepairOpenAIToolHistory(body)
	repaired.Entry = entry
	if err != nil {
		if err == relaycommon.ErrToolHistoryRepairEmptyHistory {
			repaired.Status = relaycommon.ToolHistoryRepairStatusError
			repaired.Reason = "empty_history"
		} else {
			repaired.Status = relaycommon.ToolHistoryRepairStatusError
			repaired.Reason = "malformed"
		}
		info.ToolHistoryRepair = &repaired
		restoreWorkingEstimate(info)
		return body, types.NewErrorWithStatusCode(
			fmt.Errorf("tool history repair failed: %w", err),
			types.ErrorCodeInvalidRequest,
			http.StatusBadRequest,
			types.ErrOptionWithSkipRetry(),
		)
	}
	info.ToolHistoryRepair = &repaired
	if !changed {
		restoreWorkingEstimate(info)
		return body, nil
	}
	recomputeEstimateAfterRepair(c, info, out)
	return out, nil
}

// restoreWorkingEstimate undoes a working-estimate replacement made by an
// earlier attempt. A later channel stays on the inbound baseline instead of
// inheriting a shrunk number from a channel whose history was repaired.
func restoreWorkingEstimate(info *relaycommon.RelayInfo) {
	if info == nil || !info.RepairEstimateOverridden() {
		return
	}
	if baseline := info.GetBaselineEstimatePromptTokens(); baseline > 0 {
		info.SetEstimatePromptTokens(baseline)
	}
	info.ClearRepairEstimateOverride()
}

// recomputeEstimateAfterRepair replaces the working prompt estimate with the
// count of the repaired outbound OpenAI request. CountToken off keeps the
// inbound estimate: EstimateRequestToken returns 0 there, and writing 0 would
// undercharge every request.
func recomputeEstimateAfterRepair(c *gin.Context, info *relaycommon.RelayInfo, repairedBody []byte) {
	if !constant.CountToken {
		return
	}
	var request dto.GeneralOpenAIRequest
	if err := common.Unmarshal(repairedBody, &request); err != nil {
		return
	}
	tokens, err := service.EstimateRequestToken(c, request.GetTokenCountMeta(), info)
	if err != nil {
		return
	}
	info.SetEstimatePromptTokens(tokens)
	info.MarkRepairEstimateOverride()
}
