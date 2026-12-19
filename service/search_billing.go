package service

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

// ---------------------------------------------------------------------------
// 内置搜索计费（方案 v2.4 §3.5）
//
// 计费单位 = 每个客户端查询被成功服务一次（M2）：回退链内部换后端、transient
// 重试、冷却跳过与缓存命中都不重复计费。额度与次数在 API 上明确分开，
// 任何调用都不得把查询次数当额度传给 SettleBilling。
//
// 四条腿缺一不可：资金腿与令牌腿由 BillingSession 负责，用户用量统计与消费日志
// 在本文件补齐（SettleBilling / PostConsumeQuota 只做前两腿）。
// ---------------------------------------------------------------------------

// SearchPriceSnapshot 是准入时冻结的价格快照。执行期间改价不影响本请求，
// 预扣与结算必须使用同一份快照。
type SearchPriceSnapshot struct {
	ToolName     string
	ModelName    string
	PricePer1k   float64
	QuotaPerUnit float64
	GroupRatio   float64
	// PricedFree 表示价格键存在且显式为 0（免费），与"没有价格键"是两回事。
	PricedFree bool
}

// ErrSearchPriceNotConfigured 表示 (tool, model) 解析不到价格键。
// 这种情况下必须显式失败，不得按 0 免费放行。
var ErrSearchPriceNotConfigured = errors.New("search tool price is not configured")

// NewSearchPriceSnapshot 解析并冻结价格。groupRatio 由调用方按
// relay/helper.HandleGroupRatio 的结果传入（通道 A/D 的 auto 组在调用前已显式 400）。
func NewSearchPriceSnapshot(toolName, modelName string, groupRatio float64) (SearchPriceSnapshot, error) {
	if strings.TrimSpace(toolName) == "" {
		return SearchPriceSnapshot{}, errors.New("search billing tool name is empty")
	}
	if math.IsNaN(groupRatio) || math.IsInf(groupRatio, 0) || groupRatio < 0 {
		return SearchPriceSnapshot{}, errors.New("search group ratio must be a non-negative finite number")
	}
	quotaPerUnit := common.QuotaPerUnit
	if math.IsNaN(quotaPerUnit) || math.IsInf(quotaPerUnit, 0) || quotaPerUnit <= 0 {
		return SearchPriceSnapshot{}, errors.New("QuotaPerUnit must be a positive finite number")
	}
	price, ok := operation_setting.ResolveToolPriceForModel(toolName, modelName)
	if !ok {
		return SearchPriceSnapshot{}, fmt.Errorf("%w: tool %q model %q", ErrSearchPriceNotConfigured, toolName, modelName)
	}
	if math.IsNaN(price) || math.IsInf(price, 0) || price < 0 {
		return SearchPriceSnapshot{}, errors.New("search tool price must be a non-negative finite number")
	}
	return SearchPriceSnapshot{
		ToolName:     toolName,
		ModelName:    modelName,
		PricePer1k:   price,
		QuotaPerUnit: quotaPerUnit,
		GroupRatio:   groupRatio,
		PricedFree:   price == 0,
	}, nil
}

// ComputeSearchQuota 按 round(price_per_1k / 1000 * count * QuotaPerUnit * groupRatio)
// 整体舍入换算额度。count=0 返回 0；负数、非有限值与 int 溢出显式报错。
//
// 必须是整体舍入：先算 count * 单价再乘 QuotaPerUnit 与 groupRatio 会让小单价
// 场景的累计额度被反复截断，与"按成功查询数计费"的语义对不上。
func ComputeSearchQuota(snapshot SearchPriceSnapshot, count int) (int, error) {
	if count < 0 {
		return 0, errors.New("search call count must not be negative")
	}
	if math.IsNaN(snapshot.PricePer1k) || math.IsInf(snapshot.PricePer1k, 0) {
		return 0, errors.New("search pricing field price_per_1k must be finite")
	}
	if snapshot.PricePer1k < 0 {
		return 0, errors.New("search pricing field price_per_1k must not be negative")
	}
	if math.IsNaN(snapshot.QuotaPerUnit) || math.IsInf(snapshot.QuotaPerUnit, 0) {
		return 0, errors.New("search pricing field quota_per_unit must be finite")
	}
	if snapshot.QuotaPerUnit < 0 {
		return 0, errors.New("search pricing field quota_per_unit must not be negative")
	}
	if math.IsNaN(snapshot.GroupRatio) || math.IsInf(snapshot.GroupRatio, 0) {
		return 0, errors.New("search pricing field group_ratio must be finite")
	}
	if snapshot.GroupRatio < 0 {
		return 0, errors.New("search pricing field group_ratio must not be negative")
	}
	if count == 0 {
		return 0, nil
	}
	surcharge := decimal.NewFromFloat(snapshot.PricePer1k).
		Div(decimal.NewFromInt(1000)).
		Mul(decimal.NewFromInt(int64(count))).
		Mul(decimal.NewFromFloat(snapshot.QuotaPerUnit)).
		Mul(decimal.NewFromFloat(snapshot.GroupRatio))
	if !surcharge.IsPositive() {
		return 0, nil
	}
	rounded := surcharge.Round(0)
	// 额度换算溢出说明价格表被填成天文数字，必须报错而不是截断成负数。
	if rounded.GreaterThan(decimal.NewFromInt(int64(math.MaxInt))) {
		return 0, errors.New("search quota overflows int")
	}
	return int(rounded.IntPart()), nil
}

// SearchSettleRequest 是一次搜索结算需要的全部输入。用结构体而不是一串
// int 参数，避免把 okCount 当成额度传给结算（额度与次数必须分开）。
type SearchSettleRequest struct {
	// Snapshot 是准入时冻结的价格快照，用于消费日志记录冻结价格。
	Snapshot SearchPriceSnapshot
	// ReservedQuota 是实际预扣额度（会话的 GetPreConsumedQuota）。
	ReservedQuota int
	// ActualQuota 是按成功查询数换算的实际额度，不是查询次数。
	ActualQuota int
	// RequestedCount 是客户端提交的查询条数。
	RequestedCount int
	// OkCount 是被成功服务的查询条数。
	OkCount int
	// Provider 是实际产出结果的搜索后端。
	Provider string
}

// SearchBillingOutcome 是一次结算的记账结果，供调用方写日志与断言。
type SearchBillingOutcome struct {
	// ChargedQuota 是实际计入用户统计与消费日志的额度。
	ChargedQuota int
	// SettledTokenQuota 与 TokenLegSettled 来自会话的令牌腿状态。
	SettledTokenQuota int
	TokenLegSettled   bool
	// QuotaProvisional 为 true 表示结算失败且会话未落定，金额暂按预扣记。
	QuotaProvisional bool
	// ReconcileRequired 为 true 表示本次结算存在需要人工对账的错误。
	ReconcileRequired bool
	SettleError       string
	UsageStatsError   string
}

// ReserveSearchQuota 预扣搜索费。
//
//   - 金额大于 0：设置 relayInfo.ForcePreConsume=true 后走 PreConsumeBilling，
//     禁用信任用户的零预扣旁路；实际预扣额度取会话的 GetPreConsumedQuota()。
//     余额不足返回 403 + ErrorCodeInsufficientUserQuota（由会话给出）。
//   - 显式免费或舍入为 0：独立已定价分支，不建资金会话、不进 SettleBilling 的
//     无会话回退，成功仍写额度 0 的统计与消费日志。
func ReserveSearchQuota(c *gin.Context, relayInfo *relaycommon.RelayInfo, quota int) *types.NewAPIError {
	if relayInfo == nil {
		return types.NewError(errors.New("relayInfo is nil"), types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
	}
	if quota < 0 {
		return types.NewError(errors.New("search reserve quota must not be negative"), types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
	}
	if quota == 0 {
		return nil
	}
	relayInfo.ForcePreConsume = true
	return PreConsumeBilling(c, quota, relayInfo)
}

// SettleSearchQuota 结算并补齐四条腿。
//
// 顺序固定：结算资金/令牌 → 判定 chargedQuota → 用户统计 → 消费日志。
// 每一步都收集错误继续往下走（不提前返回），因为统计与日志是对账的唯一依据；
// 返回的 error 仅供调用方记录，绝不能据此退款（已进入结算阶段）。
func SettleSearchQuota(c *gin.Context, relayInfo *relaycommon.RelayInfo, req SearchSettleRequest) (SearchBillingOutcome, error) {
	outcome := SearchBillingOutcome{}
	if relayInfo == nil {
		return outcome, errors.New("relayInfo is nil")
	}
	if req.ActualQuota < 0 || req.ReservedQuota < 0 {
		return outcome, errors.New("search settle quota must not be negative")
	}
	if req.RequestedCount < 0 || req.OkCount < 0 {
		return outcome, errors.New("search settle count must not be negative")
	}
	if req.OkCount > req.RequestedCount {
		return outcome, fmt.Errorf("search settle ok count %d exceeds requested count %d", req.OkCount, req.RequestedCount)
	}

	other := map[string]interface{}{}
	hasSession := relayInfo.Billing != nil
	if hasSession {
		// 第三参是额度，不是次数（service/billing.go:105）。
		if err := SettleBilling(c, relayInfo, req.ActualQuota); err != nil {
			outcome.SettleError = err.Error()
			outcome.ReconcileRequired = true
			// 错误字段由 recordSearchConsumeLog 统一落进消费日志，这里只留
			// 一行 stderr 便于实时排障。
			MarkSettleFailure(c, relayInfo, req.ActualQuota, err, nil)
		}
	} else if req.ActualQuota > 0 {
		// 正金额却没有会话是内部错误：不得进入无会话的 PostConsumeQuota 回退。
		outcome.SettleError = "billing session is missing for a positive search quota"
		outcome.ReconcileRequired = true
		logger.LogError(c, fmt.Sprintf("search settle without session: userId %d actualQuota %d", relayInfo.UserId, req.ActualQuota))
	}

	switch {
	case !hasSession:
		// 免费分支：已定价但金额为 0，不建资金会话。
		outcome.ChargedQuota = 0
	case relayInfo.Billing.IsSettled():
		// 资金已提交但令牌调整失败同样 settled，必须取会话落定额度。
		outcome.ChargedQuota = relayInfo.Billing.SettledQuota()
	default:
		// 未结算：暂按实际预扣记，并标 provisional + reconcile。
		outcome.ChargedQuota = req.ReservedQuota
		outcome.QuotaProvisional = true
		outcome.ReconcileRequired = true
	}
	if hasSession {
		outcome.SettledTokenQuota, outcome.TokenLegSettled = relayInfo.Billing.SettledTokenQuota()
	}

	if err := model.UpdateUserUsedQuotaAndRequestCount(relayInfo.UserId, outcome.ChargedQuota); err != nil {
		outcome.UsageStatsError = err.Error()
		outcome.ReconcileRequired = true
		MarkUsageStatsFailure(c, relayInfo, outcome.ChargedQuota, err, nil)
	}

	recordSearchConsumeLog(c, relayInfo, req, outcome, other)

	if outcome.ReconcileRequired {
		// 结算/统计错误的持久化错误日志不受消费日志开关限制。
		message := fmt.Sprintf(
			"search billing needs reconciliation: requestId %s userId %d tokenId %d reserved %d actual %d charged %d settled_token %d token_leg_settled %t settle_error %q usage_stats_error %q",
			relayInfo.RequestId, relayInfo.UserId, relayInfo.TokenId, req.ReservedQuota, req.ActualQuota,
			outcome.ChargedQuota, outcome.SettledTokenQuota, outcome.TokenLegSettled,
			outcome.SettleError, outcome.UsageStatsError,
		)
		logger.LogError(c, message)
		model.RecordLog(relayInfo.UserId, model.LogTypeError, message)
	}
	if outcome.SettleError != "" {
		return outcome, errors.New(outcome.SettleError)
	}
	if outcome.UsageStatsError != "" {
		return outcome, errors.New(outcome.UsageStatsError)
	}
	return outcome, nil
}

func recordSearchConsumeLog(
	c *gin.Context,
	relayInfo *relaycommon.RelayInfo,
	req SearchSettleRequest,
	outcome SearchBillingOutcome,
	other map[string]interface{},
) {
	other["search_provider"] = req.Provider
	other["search_tool"] = req.Snapshot.ToolName
	other["search_price_per_1k"] = req.Snapshot.PricePer1k
	other["search_quota_per_unit"] = req.Snapshot.QuotaPerUnit
	other["search_group_ratio"] = req.Snapshot.GroupRatio
	other["search_priced_free"] = req.Snapshot.PricedFree
	other["precharged"] = req.ReservedQuota
	other["actual_quota"] = req.ActualQuota
	other["requested_count"] = req.RequestedCount
	other["ok_count"] = req.OkCount
	other["quota_provisional"] = outcome.QuotaProvisional
	other["reconcile_required"] = outcome.ReconcileRequired
	other["settled_token_quota"] = outcome.SettledTokenQuota
	other["token_leg_settled"] = outcome.TokenLegSettled
	// 错误字段必须落在消费日志行里：只在 stderr 留一行时，这笔差额既不知道
	// 是哪个请求丢的，也无法与用户账目对账。
	if outcome.SettleError != "" {
		other[settleErrorLogField] = outcome.SettleError
	}
	if outcome.UsageStatsError != "" {
		other[usageStatsErrorLogField] = outcome.UsageStatsError
	}

	// Content 只记实际后端与成功数，不写查询原文。
	content := fmt.Sprintf("内置搜索本地执行：provider=%s, 成功=%d/%d", req.Provider, req.OkCount, req.RequestedCount)
	modelName := req.Snapshot.ModelName
	if modelName == "" {
		modelName = relayInfo.OriginModelName
	}
	model.RecordConsumeLog(c, relayInfo.UserId, model.RecordConsumeLogParams{
		ChannelId:        0,
		PromptTokens:     0,
		CompletionTokens: 0,
		ModelName:        modelName,
		TokenName:        c.GetString("token_name"),
		Quota:            outcome.ChargedQuota,
		Content:          content,
		TokenId:          relayInfo.TokenId,
		IsStream:         relayInfo.IsStream,
		Group:            relayInfo.UsingGroup,
		Other:            other,
	})
}

// RefundSearchQuota 退还预扣额度。只对已建会话调用，且仅在 Provider 执行阶段
// 失败（搜索失败、客户端中断、响应写出失败）时使用；进入结算阶段后禁止调用。
// 退款异步且幂等，测试断言金额前需等退款排空。
func RefundSearchQuota(c *gin.Context, relayInfo *relaycommon.RelayInfo) {
	if relayInfo == nil || relayInfo.Billing == nil {
		return
	}
	relayInfo.Billing.Refund(c)
}
