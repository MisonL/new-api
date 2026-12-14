package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// LogTaskConsumption 记录任务消费日志和统计信息（仅记录，不涉及实际扣费）。
// 实际扣费已由 BillingSession（PreConsumeBilling + SettleBilling）完成。
// settleErr 是本次提交的结算结果：失败必须写进消费日志 other（与文本/音频/
// realtime 路径的 MarkSettleFailure 一致），否则这笔差额只有一行 stderr，
// 无法与具体请求对账。
func LogTaskConsumption(c *gin.Context, info *relaycommon.RelayInfo, settleErr error) {
	tokenName := c.GetString("token_name")
	logContent := fmt.Sprintf("操作 %s", info.Action)
	// 支持任务仅按次计费
	if common.StringsContains(constant.TaskPricePatches, info.OriginModelName) {
		logContent = fmt.Sprintf("%s，按次计费", logContent)
	} else {
		if len(info.PriceData.OtherRatios) > 0 {
			var contents []string
			for key, ra := range info.PriceData.OtherRatios {
				if 1.0 != ra {
					contents = append(contents, fmt.Sprintf("%s: %.2f", key, ra))
				}
			}
			if len(contents) > 0 {
				logContent = fmt.Sprintf("%s, 计算参数：%s", logContent, strings.Join(contents, ", "))
			}
		}
	}
	other := make(map[string]interface{})
	other["is_task"] = true
	other["request_path"] = c.Request.URL.Path
	other["model_price"] = info.PriceData.ModelPrice
	if info.PriceData.ModelRatio > 0 {
		other["model_ratio"] = info.PriceData.ModelRatio
	}
	other["group_ratio"] = info.PriceData.GroupRatioInfo.GroupRatio
	if info.PriceData.GroupRatioInfo.HasSpecialRatio {
		other["user_group_ratio"] = info.PriceData.GroupRatioInfo.GroupSpecialRatio
	}
	if info.IsModelMapped {
		other["is_model_mapped"] = true
		other["upstream_model_name"] = info.UpstreamModelName
	}
	usageStatsErr := RecordUsageStats(info.UserId, info.ChannelId, info.PriceData.Quota)
	MarkUsageStatsFailure(c, info, info.PriceData.Quota, usageStatsErr, other)
	MarkSettleFailure(c, info, info.PriceData.Quota, settleErr, other)
	model.RecordConsumeLog(c, info.UserId, model.RecordConsumeLogParams{
		ChannelId: info.ChannelId,
		ModelName: info.OriginModelName,
		TokenName: tokenName,
		Quota:     info.PriceData.Quota,
		Content:   logContent,
		TokenId:   info.TokenId,
		Group:     info.UsingGroup,
		Other:     other,
	})
}

// ---------------------------------------------------------------------------
// 异步任务计费辅助函数
// ---------------------------------------------------------------------------

// resolveTokenKey 通过 TokenId 运行时获取令牌 Key（用于 Redis 缓存操作）。
// 如果令牌已被删除或查询失败，返回空字符串。
func resolveTokenKey(ctx context.Context, tokenId int, taskID string) string {
	token, err := model.GetTokenById(tokenId)
	if err != nil {
		logger.LogWarn(ctx, fmt.Sprintf("获取令牌 key 失败 (tokenId=%d, task=%s): %s", tokenId, taskID, err.Error()))
		return ""
	}
	return token.Key
}

// taskIsSubscription 判断任务是否通过订阅计费。
func taskIsSubscription(task *model.Task) bool {
	return task.PrivateData.BillingSource == BillingSourceSubscription && task.PrivateData.SubscriptionId > 0
}

// taskBillingScope 是任务计费幂等记录的 scope。资金与令牌调整按
// 「任务行 + 组成」去重：退款链路在写库失败时会回退任务终态并重试
// （lost-ack：语句已在服务端提交、客户端只收到错误），没有去重时重试会把
// 同一笔预扣退第二次或把同一笔差额再扣一次。
const taskBillingScope = "task"

// taskRefId 是任务计费幂等记录的资源键。优先用本地行主键：任务行落库后
// 主键稳定，重试一定能命中同一条去重记录。未落库的行没有重试入口（调用方
// 只有一次同步机会），用上游 ID 或一次性键区分，避免与其他任务共用记录。
func taskRefId(task *model.Task) string {
	if task == nil {
		return ""
	}
	if task.ID > 0 {
		return fmt.Sprintf("task-%d", task.ID)
	}
	if task.TaskID != "" {
		return "taskid-" + task.TaskID
	}
	return fmt.Sprintf("task-unpersisted-%d-%d", task.UserId, time.Now().UnixNano())
}

// taskAdjustFunding 调整任务的资金来源（钱包或订阅），delta > 0 表示扣费，delta < 0 表示退还。
// component 区分同一任务上的不同资金动作（退款 / 某次差额结算）。
//
// allowSubscriptionOverage 供请求已执行完的差额结算使用：订阅超额必须落账，
// 否则整笔差额被拒，这次执行就成了免费。退款与预扣路径保持严格拒绝。
func taskAdjustFunding(task *model.Task, delta int, allowSubscriptionOverage bool, component string) error {
	_, err := taskAdjustFundingApplied(task, delta, allowSubscriptionOverage, component)
	return err
}

// rollbackTaskUsageStats 对称回退任务提交时按预扣额度记下的用量统计
// （用户与渠道的 used_quota），不累加请求计数：退款/下调不是新请求。
func rollbackTaskUsageStats(userId, channelId, quota int) error {
	var errs []error
	if err := model.UpdateUserUsedQuota(userId, -quota); err != nil {
		errs = append(errs, fmt.Errorf("user used_quota: %w", err))
	}
	if err := model.UpdateChannelUsedQuota(channelId, -quota); err != nil {
		errs = append(errs, fmt.Errorf("channel used_quota: %w", err))
	}
	return errors.Join(errs...)
}

// taskAdjustTokenQuota 调整任务的令牌额度，delta > 0 表示扣费，delta < 0 表示退还。
// 需要通过 resolveTokenKey 运行时获取 key（不从 PrivateData 中读取）。
//
// applied 表示本次调用是否真正改动了令牌额度；false 且 err=nil 表示同一
// 组成此前已经提交过（lost-ack 后的重试）。令牌层与资金来源层各自带幂等
// 记录，某层失败后重试只补做失败的那一层。
func taskAdjustTokenQuota(ctx context.Context, task *model.Task, delta int, component string) (applied bool, err error) {
	if task.PrivateData.TokenId <= 0 || delta == 0 {
		return false, nil
	}
	tokenKey := resolveTokenKey(ctx, task.PrivateData.TokenId, task.TaskID)
	if tokenKey == "" {
		err := fmt.Errorf("无法解析令牌 key (tokenId=%d)", task.PrivateData.TokenId)
		logger.LogWarn(ctx, fmt.Sprintf("调整令牌额度失败 (delta=%d, task=%s): %s", delta, task.TaskID, err.Error()))
		return false, err
	}
	applied, err = model.ApplyTokenQuotaDeltaOnce(taskBillingScope, taskRefId(task), component, task.PrivateData.TokenId, tokenKey, delta)
	if err != nil {
		logger.LogWarn(ctx, fmt.Sprintf("调整令牌额度失败 (delta=%d, task=%s): %s", delta, task.TaskID, err.Error()))
		return false, err
	}
	return applied, nil
}

// taskBillingOther 从 task 的 BillingContext 构建日志 Other 字段。
func taskBillingOther(task *model.Task) map[string]interface{} {
	other := make(map[string]interface{})
	if bc := task.PrivateData.BillingContext; bc != nil {
		other["model_price"] = bc.ModelPrice
		if bc.ModelRatio > 0 {
			other["model_ratio"] = bc.ModelRatio
		}
		other["group_ratio"] = bc.GroupRatio
		if len(bc.OtherRatios) > 0 {
			for k, v := range bc.OtherRatios {
				other[k] = v
			}
		}
	}
	props := task.Properties
	if props.UpstreamModelName != "" && props.UpstreamModelName != props.OriginModelName {
		other["is_model_mapped"] = true
		other["upstream_model_name"] = props.UpstreamModelName
	}
	return other
}

// taskModelName 从 BillingContext 或 Properties 中获取模型名称。
func taskModelName(task *model.Task) string {
	if bc := task.PrivateData.BillingContext; bc != nil && bc.OriginModelName != "" {
		return bc.OriginModelName
	}
	return task.Properties.OriginModelName
}

// TaskBillingRetryLimit bounds how many times a failed terminal settlement or
// refund may roll the task back into the polling pool. Without a limit, a
// permanent funding failure (a deleted subscription, a vanished user) would
// re-enter the poller forever and, for a success settlement, re-poll the
// provider on every cycle.
const TaskBillingRetryLimit = 5

// RevertTaskTerminalTransition rolls a terminal transition back to its
// pre-transition snapshot when the billing step that owns it failed before any
// money moved. Without the revert the task stays terminal, the poller never
// selects it again, and the settlement or refund is lost for good. The revert
// is CAS-guarded by the terminal status, so a concurrent writer that already
// moved the row is never overwritten.
//
// Retries are bounded: after TaskBillingRetryLimit attempts the task keeps its
// terminal state and the failure is logged for operators, so a permanent
// funding failure stops looping instead of retrying on every poll cycle.
func RevertTaskTerminalTransition(ctx context.Context, task *model.Task, terminalStatus model.TaskStatus, snap model.TaskSnapshot) {
	if task.PrivateData.BillingRetryCount >= TaskBillingRetryLimit {
		logger.LogError(ctx, fmt.Sprintf("任务 %s 终态计费已连续失败 %d 次，保留终态不再重试，需要人工核对",
			task.TaskID, task.PrivateData.BillingRetryCount))
		return
	}
	task.PrivateData.BillingRetryCount++
	// 回退的是成功终态时，上游已经交付。这个标记必须与回退同一条语句落库，
	// 否则后续超时清扫会把「上游已成功但结算失败」的任务当成普通失败退款。
	if terminalStatus == model.TaskStatusSuccess {
		task.PrivateData.UpstreamSucceeded = true
	}
	won, err := task.RestoreSnapshot(terminalStatus, snap)
	if err != nil {
		logger.LogError(ctx, fmt.Sprintf("任务 %s 计费失败后回退终态出错: %s", task.TaskID, err.Error()))
		return
	}
	if !won {
		logger.LogWarn(ctx, fmt.Sprintf("任务 %s 计费失败后回退终态未生效（状态已被其他进程改写）", task.TaskID))
		return
	}
	task.Status = snap.Status
	task.Progress = snap.Progress
	task.StartTime = snap.StartTime
	task.FinishTime = snap.FinishTime
	task.FailReason = snap.FailReason
	task.Data = snap.Data
	logger.LogWarn(ctx, fmt.Sprintf("任务 %s 计费失败，已回退到 %s 等待下一轮重试（第 %d 次）",
		task.TaskID, snap.Status, task.PrivateData.BillingRetryCount))
}

// RefundTaskQuota 统一的任务失败退款逻辑。
// 当异步任务失败时，将预扣的 quota 退还给用户（支持钱包和订阅），并退还令牌额度。
//
// 资金层与令牌层各自带幂等记录（scope=task，资源=任务行，组成=refund）：
// lost-ack 后的重试只补做尚未提交的组成，不会把同一笔预扣退第二次。因此
// 任一层失败都可以返回 error，让调用方回退任务终态并重试；超过重试上限后
// 由调用方保留终态并告警。退款日志只在资金来源层本次真正到账时记录，重试
// 补做令牌层不会重复记一笔退款。
func RefundTaskQuota(ctx context.Context, task *model.Task, reason string) error {
	quota := task.Quota
	if quota == 0 {
		return nil
	}
	// 提交结算失败时资金/令牌两条腿实际收取的额度可能小于任务额度（资金只
	// 收了预扣；令牌腿也可能没调整成功）。提交侧把实际收取额记在计费上下文
	// 里，退款按实际收取额退，避免多退。
	fundingQuota, tokenQuota := quota, quota
	if billingContext := task.PrivateData.BillingContext; billingContext != nil {
		if billingContext.FundingCollectedQuota != nil {
			fundingQuota = *billingContext.FundingCollectedQuota
		}
		if billingContext.TokenCollectedQuota != nil {
			tokenQuota = *billingContext.TokenCollectedQuota
		}
	}

	// 1. 退还资金来源（钱包或订阅）
	walletApplied, err := taskAdjustFundingApplied(task, -fundingQuota, false, "refund")
	if err != nil {
		logger.LogWarn(ctx, fmt.Sprintf("退还资金来源失败 task %s: %s", task.TaskID, err.Error()))
		return err
	}

	// 2. 退还令牌额度
	_, tokenQuotaErr := taskAdjustTokenQuota(ctx, task, -tokenQuota, "refund")

	// 3. 记录日志：只在资金来源层本次真正到账时记一笔。lost-ack 重试补做
	// 令牌层（无论成败）时，首次调用已经写过这笔退款（带或不带失败标记）；
	// 旧条件多带了 !tokenApplied 一项，重试把令牌补成功时反而又落一行同额
	// 退款，退款统计与对账金额翻倍。
	// 提交时按预扣额度记过 used_quota/渠道统计；整笔退款必须对称回退，
	// 否则失败任务的用量永远停留在预扣值（统计高估）。回退用独立 once 标记：
	// 资金层 lost-ack 重试时 walletApplied=false，旧门禁会跳过统计回退。
	if statsClaimed, statsClaimErr := model.ClaimBillingComponentOnce(taskBillingScope, taskRefId(task), "refund"); statsClaimErr != nil {
		logger.LogError(ctx, fmt.Sprintf("error claiming task usage stats rollback: %s (userId %d, channelId %d, quota %d)",
			statsClaimErr.Error(), task.UserId, task.ChannelId, -quota))
	} else if statsClaimed {
		if statsErr := rollbackTaskUsageStats(task.UserId, task.ChannelId, quota); statsErr != nil {
			logger.LogError(ctx, fmt.Sprintf("error rolling back task usage stats: %s (userId %d, channelId %d, quota %d)",
				statsErr.Error(), task.UserId, task.ChannelId, -quota))
		}
	}
	if walletApplied {
		other := taskBillingOther(task)
		other["task_id"] = task.TaskID
		other["reason"] = reason
		if tokenQuotaErr != nil {
			other[tokenQuotaErrorLogField] = tokenQuotaErr.Error()
		}
		model.RecordTaskBillingLog(model.RecordTaskBillingLogParams{
			UserId:    task.UserId,
			LogType:   model.LogTypeRefund,
			Content:   "",
			ChannelId: task.ChannelId,
			ModelName: taskModelName(task),
			Quota:     quota,
			TokenId:   task.PrivateData.TokenId,
			Group:     task.Group,
			Other:     other,
		})
	}
	if tokenQuotaErr != nil {
		return tokenQuotaErr
	}
	return nil
}

// taskAdjustFundingApplied 是 taskAdjustFunding 的 (applied, error) 形态，
// 供退款链路区分「本次真正到账」与「此前已提交的重试」。
func taskAdjustFundingApplied(task *model.Task, delta int, allowSubscriptionOverage bool, component string) (bool, error) {
	if taskIsSubscription(task) {
		requestId := ""
		if task.PrivateData.BillingContext != nil {
			requestId = task.PrivateData.BillingContext.RequestId
		}
		return model.ApplySubscriptionDeltaOnce(taskBillingScope, taskRefId(task), component, requestId,
			task.PrivateData.SubscriptionId, int64(delta), allowSubscriptionOverage)
	}
	if delta == 0 {
		return false, nil
	}
	return model.ApplyUserQuotaDeltaOnce(taskBillingScope, taskRefId(task), component, task.UserId, delta)
}

// RecalculateTaskQuota 通用的异步差额结算。
// actualQuota 是任务完成后的实际应扣额度，与预扣额度 (task.Quota) 做差额结算。
// reason 用于日志记录（例如 "token重算" 或 "adaptor调整"）。
//
// 与 RefundTaskQuota 相同，返回值只报告资金来源调整是否成功；失败表示
// 数据库未发生资金变动，调用方可以安全回退任务终态等待重试。
func RecalculateTaskQuota(ctx context.Context, task *model.Task, actualQuota int, reason string) error {
	// 0 是合法结果（冻结的 0 分组/补全倍率、免费模型），必须照常走退款路径，
	// 不能被当成无效值跳过而把预扣额度留在账上。负数只可能是上游算错。
	if actualQuota < 0 {
		return nil
	}
	preConsumedQuota := task.Quota
	quotaDelta := actualQuota - preConsumedQuota

	if quotaDelta == 0 {
		logger.LogInfo(ctx, fmt.Sprintf("任务 %s 预扣费准确（%s，%s）",
			task.TaskID, logger.LogQuota(actualQuota), reason))
		return nil
	}

	logger.LogInfo(ctx, fmt.Sprintf("任务 %s 差额结算：delta=%s（实际：%s，预扣：%s，%s）",
		task.TaskID,
		logger.LogQuota(quotaDelta),
		logger.LogQuota(actualQuota),
		logger.LogQuota(preConsumedQuota),
		reason,
	))

	// 调整资金来源（任务已执行完，订阅超额必须落账）。组成键带上预扣与
	// 实际额度：同一任务对同一 (预扣, 实际) 的差额只会应用一次，lost-ack
	// 重试不会把同一笔补扣/退款重复执行。
	settleComponent := fmt.Sprintf("settle:%d:%d", preConsumedQuota, actualQuota)
	fundingApplied, err := taskAdjustFundingApplied(task, quotaDelta, true, settleComponent)
	if err != nil {
		logger.LogError(ctx, fmt.Sprintf("差额结算资金调整失败 task %s: %s", task.TaskID, err.Error()))
		return err
	}

	// 调整令牌额度
	_, tokenQuotaErr := taskAdjustTokenQuota(ctx, task, quotaDelta, settleComponent)

	var logType int
	var logQuota int
	if quotaDelta > 0 {
		logType = model.LogTypeConsume
		logQuota = quotaDelta
	} else {
		logType = model.LogTypeRefund
		logQuota = -quotaDelta
	}

	if tokenQuotaErr != nil {
		// 令牌层失败时不回写任务额度：回写后重试会按新额度算出 delta=0，
		// 把令牌缺口当成已结清。保持预扣值让重试复用同一个组成键，资金层
		// 因幂等记录跳过，令牌层补做。失败原因落进日志行后交回调用方回退重试。
		other := taskBillingOther(task)
		other["task_id"] = task.TaskID
		other["pre_consumed_quota"] = preConsumedQuota
		other["actual_quota"] = actualQuota
		other[tokenQuotaErrorLogField] = tokenQuotaErr.Error()
		model.RecordTaskBillingLog(model.RecordTaskBillingLogParams{
			UserId:    task.UserId,
			LogType:   logType,
			Content:   reason,
			ChannelId: task.ChannelId,
			ModelName: taskModelName(task),
			Quota:     logQuota,
			TokenId:   task.PrivateData.TokenId,
			Group:     task.Group,
			Other:     other,
		})
		return tokenQuotaErr
	}

	// 统计与收取基准的「恰好一次」用独立标记，且与收取基准回写同事务：
	// 标记、基准推进同生共死，失败整体可重试。放在回写任务额度之前：
	// 一旦先回写新额度，重试会因 delta==0 早退，统计与基准永久缺失。
	// 资金与令牌腿本身按组成键幂等，重试安全。
	var usageStatsErr error
	statsClaimed, statsClaimErr := model.ClaimBillingComponentOnceWithTx(taskBillingScope, taskRefId(task), settleComponent, func(tx *gorm.DB) error {
		billingContext := task.PrivateData.BillingContext
		if task.ID <= 0 || billingContext == nil ||
			(billingContext.FundingCollectedQuota == nil && billingContext.TokenCollectedQuota == nil) {
			return nil
		}
		savedFunding, savedToken := billingContext.FundingCollectedQuota, billingContext.TokenCollectedQuota
		advance := func(collected *int) *int {
			updated := *collected + quotaDelta
			if updated < 0 {
				updated = 0
			}
			return &updated
		}
		if billingContext.FundingCollectedQuota != nil {
			billingContext.FundingCollectedQuota = advance(billingContext.FundingCollectedQuota)
		}
		if billingContext.TokenCollectedQuota != nil {
			billingContext.TokenCollectedQuota = advance(billingContext.TokenCollectedQuota)
		}
		if err := tx.Model(&model.Task{}).Where("id = ?", task.ID).Update("private_data", task.PrivateData).Error; err != nil {
			billingContext.FundingCollectedQuota, billingContext.TokenCollectedQuota = savedFunding, savedToken
			return err
		}
		return nil
	})
	if statsClaimErr != nil {
		// 资金/令牌腿已幂等落账而标记与基准事务失败：先落一条带错误的结算
		// 日志再返回错误供回退重试；重试时 fundingApplied=false 会跳过正常
		// 日志，这一行是这笔动账的唯一留痕。
		other := taskBillingOther(task)
		other["task_id"] = task.TaskID
		other["pre_consumed_quota"] = preConsumedQuota
		other["actual_quota"] = actualQuota
		other[usageStatsErrorLogField] = statsClaimErr.Error()
		model.RecordTaskBillingLog(model.RecordTaskBillingLogParams{
			UserId:    task.UserId,
			LogType:   logType,
			Content:   reason,
			ChannelId: task.ChannelId,
			ModelName: taskModelName(task),
			Quota:     logQuota,
			TokenId:   task.PrivateData.TokenId,
			Group:     task.Group,
			Other:     other,
		})
		return statsClaimErr
	}
	if statsClaimed {
		if quotaDelta > 0 {
			usageStatsErr = RecordUsageStats(task.UserId, task.ChannelId, quotaDelta)
		} else {
			// 差额下调（含退款方向）只回退 used_quota，不累加请求计数。
			usageStatsErr = rollbackTaskUsageStats(task.UserId, task.ChannelId, -quotaDelta)
		}
	}

	// 结算额度必须落库：任务列表读的是库里的 quota，只改内存会让用户看到的
	// 扣费停留在预扣值，任何按行内 quota 计算的后续动作也会拿到旧值。
	// lost-ack 重试时也照常回写：额度更新是幂等覆盖，补做一次不会重复扣费。
	task.Quota = actualQuota
	var taskQuotaPersistErr error
	if task.ID > 0 {
		if err := model.UpdateTaskQuota(task.ID, actualQuota); err != nil {
			taskQuotaPersistErr = err
			logger.LogError(ctx, fmt.Sprintf("持久化任务结算额度失败 task %s: %s", task.TaskID, err.Error()))
		}
	}

	other := taskBillingOther(task)
	other["task_id"] = task.TaskID
	other["pre_consumed_quota"] = preConsumedQuota
	other["actual_quota"] = actualQuota
	if taskQuotaPersistErr != nil {
		other[taskQuotaPersistErrorLogField] = taskQuotaPersistErr.Error()
	}
	if usageStatsErr != nil {
		other[usageStatsErrorLogField] = usageStatsErr.Error()
		logger.LogError(ctx, fmt.Sprintf("error recording task usage stats: %s (userId %d, channelId %d, quota %d)",
			usageStatsErr.Error(), task.UserId, task.ChannelId, quotaDelta))
	}
	// 日志只在资金层本次真正动账时记录：lost-ack 重试补做令牌层时，首次
	// 调用已经写过这笔结算（带失败原因），再写一笔会让统计重复计数。
	if !fundingApplied {
		return taskQuotaPersistErr
	}
	model.RecordTaskBillingLog(model.RecordTaskBillingLogParams{
		UserId:    task.UserId,
		LogType:   logType,
		Content:   reason,
		ChannelId: task.ChannelId,
		ModelName: taskModelName(task),
		Quota:     logQuota,
		TokenId:   task.PrivateData.TokenId,
		Group:     task.Group,
		Other:     other,
	})
	// 任务行已是成功终态，轮询不会再选中它；只记日志会让库里 quota 永久
	// 停在预扣值。返回错误让调用方回退终态重试：资金与令牌层的组成键已
	// 幂等，重试只会补做这次额度回写。
	return taskQuotaPersistErr
}

// taskFrozenBillingContext returns the billing snapshot captured at submission
// time. Rows written before TaskBillingContext.Frozen existed carry no marker,
// so callers must fall back to live configuration for those. Presence is the
// marker's job: a legitimate zero ratio (free group, fail-closed unpriced
// model) must not be read as "no snapshot".
func taskFrozenBillingContext(task *model.Task) (*model.TaskBillingContext, bool) {
	if task == nil || task.PrivateData.BillingContext == nil {
		return nil, false
	}
	bc := task.PrivateData.BillingContext
	if !bc.Frozen {
		return nil, false
	}
	return bc, true
}

// resolveTaskGroupRatio re-derives the group ratio for legacy rows that carry
// no billing snapshot. The special ratio is keyed by (user group, using group);
// passing the using group twice never matches a configured entry.
func resolveTaskGroupRatio(task *model.Task) float64 {
	if task == nil {
		return 0
	}
	usingGroup := task.Group
	userGroup := ""
	if task.UserId > 0 {
		if user, err := model.GetUserById(task.UserId, false); err == nil {
			userGroup = user.Group
		}
	}
	if usingGroup == "" {
		usingGroup = userGroup
	}
	if usingGroup == "" {
		return 0
	}
	if special, ok := ratio_setting.GetGroupGroupRatio(userGroup, usingGroup); ok {
		return special
	}
	return ratio_setting.GetGroupRatio(usingGroup)
}

// RecalculateTaskQuotaByTokens 根据实际 token 消耗重新计费（异步差额结算）。
// 当任务成功且返回了 totalTokens 时，根据模型倍率和分组倍率重新计算实际扣费额度，
// 与预扣费的差额进行补扣或退还。支持钱包和订阅计费来源。
//
// 只有 totalTokens、没有输入/输出拆分时，无法区分输出 token 的价格：任务模型
// 普遍给输出定价数倍于输入，整体按输入价重算会系统性少收。因此这里不再估算，
// 而是要求调用方提供拆分（见 RecalculateTaskQuotaByTokensWithUsage）；确实拿不到
// 拆分时保持预扣额度不变，不能拿一个偏低的金额覆盖已按真实单价预扣的结果。
func RecalculateTaskQuotaByTokens(ctx context.Context, task *model.Task, totalTokens int) error {
	if totalTokens <= 0 {
		return nil
	}
	reason := fmt.Sprintf("token重算跳过：仅有 totalTokens=%d，缺少输入/输出拆分，保留预扣额度", totalTokens)
	common.SysLog("task billing: " + reason)
	return nil
}

// RecalculateTaskQuotaByTokensWithUsage 按输入/输出拆分重新计费：
// inputTokens * modelRatio + outputTokens * modelRatio * completionRatio，
// 再乘分组倍率与其它倍率。这是任务终态唯一应走的重算路径。
func RecalculateTaskQuotaByTokensWithUsage(ctx context.Context, task *model.Task, inputTokens, outputTokens int) error {
	if inputTokens < 0 || outputTokens < 0 {
		return nil
	}
	total := inputTokens + outputTokens
	if total <= 0 {
		return nil
	}

	modelName := taskModelName(task)

	// 倍率一律优先取提交时冻结的快照：预扣用的就是它，重算另取一份配置会让
	// 同一笔任务在补扣/退款时换一套口径。快照里的 0 是合法值（免费组、
	// 未定价模型 fail-closed），只有旧行没有快照时才现查，且必须按
	// (用户分组, 使用分组) 查专属倍率。
	var modelRatio, completionRatio, finalGroupRatio float64
	if bc, ok := taskFrozenBillingContext(task); ok {
		modelRatio = bc.ModelRatio
		completionRatio = bc.CompletionRatio
		finalGroupRatio = bc.GroupRatio
	} else {
		liveModelRatio, hasRatioSetting, _ := ratio_setting.GetModelRatio(modelName)
		// 只有配置了倍率(非固定价格)时才按 token 重新计费
		if !hasRatioSetting || liveModelRatio <= 0 {
			return nil
		}
		modelRatio = liveModelRatio
		// GetCompletionRatio 对未配置的模型返回默认值；配置里的 0 原样生效。
		completionRatio = ratio_setting.GetCompletionRatio(modelName)
		finalGroupRatio = resolveTaskGroupRatio(task)
		if finalGroupRatio <= 0 {
			return nil
		}
	}

	// 计算 OtherRatios 乘积（视频折扣、时长等）
	otherMultiplier := 1.0
	if bc := task.PrivateData.BillingContext; bc != nil {
		for _, r := range bc.OtherRatios {
			if r != 1.0 && r > 0 {
				otherMultiplier *= r
			}
		}
	}

	weightedTokens := float64(inputTokens) + float64(outputTokens)*completionRatio
	actualQuota := common.SafeQuotaIntFromFloat64(weightedTokens * modelRatio * finalGroupRatio * otherMultiplier)

	reason := fmt.Sprintf("token重算：in=%d, out=%d, completionRatio=%.2f, modelRatio=%.2f, groupRatio=%.2f, otherMultiplier=%.4f",
		inputTokens, outputTokens, completionRatio, modelRatio, finalGroupRatio, otherMultiplier)
	return RecalculateTaskQuota(ctx, task, actualQuota, reason)
}
