package service

import (
	"context"
	"fmt"
	"time"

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
// 返回值 true 表示退款链路已经完成（含此前已提交过的组成），调用方不需要
// 回退终态；false 表示有组成未完成且数据库没有产生任何新的资金变动可以从
// 头重试（或仅有可安全重入的部分），调用方应回退任务终态等待下一轮。
//
// 钱包与令牌两层各自带幂等记录（scope + 任务行 + 组成），lost-ack 重试不会
// 把同一笔预扣退两次；某层已提交、另一层失败时，重试只补做失败的那一层。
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
	refId := midjourneyRefundRefId(task)
	walletApplied, err := model.RefundUserQuotaOnce(midjourneyRefundScope, refId, task.UserId, task.Quota)
	if err != nil {
		logger.LogError(ctx, "fail to increase user quota: "+err.Error())
		return false
	}
	// 提交时 PostConsumeQuota 同时扣了令牌 remain_quota，退款必须两层一起退，
	// 否则用户钱包回补、API key 的可用额度却永久减少。通用任务路径由
	// taskAdjustTokenQuota 负责同样的事；MJ 行此前连 TokenId 都没落库。
	var tokenQuotaErr error
	if task.PrivateData.TokenId > 0 {
		token, err := model.GetTokenById(task.PrivateData.TokenId)
		if err != nil {
			tokenQuotaErr = err
		} else if _, err := model.RefundTokenQuotaOnce(midjourneyRefundScope, refId, token.Id, token.Key, task.Quota); err != nil {
			tokenQuotaErr = err
		}
	}
	other := map[string]interface{}{
		"task_id": task.MjId,
		"reason":  reason,
	}
	if tokenQuotaErr != nil {
		// 钱包已退（或此前已退），令牌层未完成：回退终态重试只会补做令牌层，
		// 钱包层的幂等记录挡住重复退款。超过重试上限后保留终态并告警。
		other[tokenQuotaErrorLogField] = tokenQuotaErr.Error()
		model.RecordTaskBillingLog(model.RecordTaskBillingLogParams{
			UserId:    task.UserId,
			LogType:   model.LogTypeRefund,
			Content:   "",
			ChannelId: task.ChannelId,
			ModelName: CovertMjpActionToModelName(task.Action),
			Quota:     task.Quota,
			Other:     other,
		})
		logger.LogWarn(ctx, fmt.Sprintf("退还 Midjourney 令牌额度失败（钱包已退，等待重试）(tokenId=%d, task=%s): %s",
			task.PrivateData.TokenId, task.MjId, tokenQuotaErr.Error()))
		return false
	}
	if !walletApplied {
		// 这笔退款此前已经完整提交过（lost-ack 后的重试）：不重复记退款日志。
		return true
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

const midjourneyRefundScope = "midjourney"

// midjourneyRefundRefId 用本地任务行主键做幂等键；任务行在提交前写入失败
// （插入失败后的同步退款）时没有持久化 id，用一次性唯一键避免与其他任务
// 共用同一去重记录导致退款被跳过。
func midjourneyRefundRefId(task *model.Midjourney) string {
	if task.Id > 0 {
		return fmt.Sprintf("mj-%d", task.Id)
	}
	return fmt.Sprintf("mj-unpersisted-%s-%d-%d", task.MjId, task.UserId, time.Now().UnixNano())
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
