package service

import (
	"context"
	"fmt"

	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
)

const (
	midjourneyTaskCodeSubmitted = 1
	midjourneyTaskCodeExisting  = 21
	midjourneyTaskCodeQueued    = 22
)

func isRefundableMidjourneyTaskCode(code int) bool {
	switch code {
	case midjourneyTaskCodeSubmitted, midjourneyTaskCodeExisting, midjourneyTaskCodeQueued:
		return true
	default:
		return false
	}
}

// RefundMidjourneyTaskQuota refunds quota for a billed Midjourney task that
// has transitioned to a terminal failure. Callers must guard the transition
// with their compare-and-swap result so repeated polling or webhook deliveries
// cannot issue a second refund.
//
// 返回值只表示资金来源（钱包）是否退款成功：那是第一步不可逆操作，失败时
// 数据库未发生任何资金变动，调用方可以安全回退任务终态并等待下一轮重试。
// 令牌额度与日志失败发生在资金已变动之后，只记录错误，重试会导致重复退款。
func RefundMidjourneyTaskQuota(ctx context.Context, task *model.Midjourney, reason string) bool {
	if task == nil || task.Quota <= 0 {
		return true
	}
	if ctx == nil {
		ctx = context.Background()
	}
	// Only accepted provider responses are billed by the Midjourney submit
	// handlers. Legacy rows can carry a stale Quota value even when their
	// provider response was rejected; do not turn those rows into credits.
	// Such rows have nothing to refund; reporting success keeps callers from
	// retrying a refund that is impossible by design.
	if !isRefundableMidjourneyTaskCode(task.Code) {
		return true
	}
	if err := model.IncreaseUserQuota(task.UserId, task.Quota, false); err != nil {
		logger.LogError(ctx, "fail to increase user quota: "+err.Error())
		return false
	}
	// 提交时 PostConsumeQuota 同时扣了令牌 remain_quota，退款必须两层一起退，
	// 否则用户钱包回补、API key 的可用额度却永久减少。通用任务路径由
	// taskAdjustTokenQuota 负责同样的事；MJ 行此前连 TokenId 都没落库。
	// 失败写进退款日志 other：资金已退回、不可重试，但缺口必须可对账。
	var tokenQuotaErr error
	if task.PrivateData.TokenId > 0 {
		token, err := model.GetTokenById(task.PrivateData.TokenId)
		if err != nil {
			tokenQuotaErr = err
		} else if err := model.IncreaseTokenQuota(token.Id, token.Key, task.Quota); err != nil {
			tokenQuotaErr = err
		}
		if tokenQuotaErr != nil {
			logger.LogWarn(ctx, fmt.Sprintf("退还 Midjourney 令牌额度失败 (tokenId=%d, task=%s): %s",
				task.PrivateData.TokenId, task.MjId, tokenQuotaErr.Error()))
		}
	}
	other := map[string]interface{}{
		"task_id": task.MjId,
		"reason":  reason,
	}
	if tokenQuotaErr != nil {
		other[tokenQuotaErrorLogField] = tokenQuotaErr.Error()
	}
	model.RecordTaskBillingLog(model.RecordTaskBillingLogParams{
		UserId:    task.UserId,
		LogType:   model.LogTypeRefund,
		Content:   "",
		ChannelId: task.ChannelId,
		ModelName: CovertMjpActionToModelName(task.Action),
		Quota:     task.Quota,
		Other:     other,
	})
	return true
}

// MidjourneyBillingRetryLimit 限定终态退款失败后的回退次数。没有上限时一个
// 永久性资金失败（用户行被删除等）会让每轮轮询都回退重试。
const MidjourneyBillingRetryLimit = 5

// RevertMidjourneyTerminalTransition 在终态退款失败时把任务回退到转换前
// 状态，等待下一轮轮询/通知重试；超过上限后保留终态并告警，避免永久失败
// 每轮重复（与 RevertTaskTerminalTransition 同构）。
func RevertMidjourneyTerminalTransition(ctx context.Context, task *model.Midjourney, terminalStatus string, snap model.MidjourneySnapshot) {
	if task == nil {
		return
	}
	if task.PrivateData.BillingRetryCount >= MidjourneyBillingRetryLimit {
		logger.LogError(ctx, fmt.Sprintf("Midjourney 任务 %s 终态退款已连续失败 %d 次，保留终态不再重试，需要人工核对",
			task.MjId, task.PrivateData.BillingRetryCount))
		return
	}
	task.PrivateData.BillingRetryCount++
	won, err := task.RestoreSnapshot(terminalStatus, snap)
	if err != nil {
		logger.LogError(ctx, fmt.Sprintf("Midjourney 任务 %s 退款失败后回退终态出错: %s", task.MjId, err.Error()))
		return
	}
	if !won {
		logger.LogWarn(ctx, fmt.Sprintf("Midjourney 任务 %s 退款失败后回退终态未生效（状态已被其他进程改写）", task.MjId))
		return
	}
	task.Status = snap.Status
	task.Progress = snap.Progress
	task.StartTime = snap.StartTime
	task.FinishTime = snap.FinishTime
	task.FailReason = snap.FailReason
	logger.LogWarn(ctx, fmt.Sprintf("Midjourney 任务 %s 退款失败，已回退到 %s 等待下一轮重试（第 %d 次）",
		task.MjId, snap.Status, task.PrivateData.BillingRetryCount))
}
