package service

import (
	"errors"
	"fmt"
	"net/http"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/gin-gonic/gin"
)

// ---------------------------------------------------------------------------
// BillingSession - 统一计费会话
// ---------------------------------------------------------------------------

// billingReserveScope 是 BillingSession 预留账本在去重记录里的业务范围。
const billingReserveScope = "billing-reserve"

// BillingSession 封装单次请求的预扣费/结算/退款生命周期。
// 实现 relaycommon.BillingSettler 接口。
type BillingSession struct {
	relayInfo        *relaycommon.RelayInfo
	funding          FundingSource
	preConsumedQuota int  // 实际预扣额度（信任用户可能为 0）
	tokenConsumed    int  // 令牌额度实际扣减量
	extraReserved    int  // 发送前补充预扣的额度（订阅退款时需要单独回滚）
	trusted          bool // 是否命中信任额度旁路
	fundingSettled   bool // funding.Settle 已成功，资金来源已提交
	// 补充预扣的经费来源扣款已完成、但随后的令牌预扣失败或回滚失败时置位。
	// 这笔钱不在 preConsumedQuota / tokenConsumed 里，NeedsRefund 原先看不到它，
	// 请求被拒后钱包会少一笔额度且不会退还。
	pendingFundingRollback int
	settled                bool // Settle 全部完成（资金 + 令牌）
	settledQuota           int  // Settle 落定的实际额度（0 表示整笔预扣已退还）
	refunded               bool // Refund 已调用
	mu                     sync.Mutex
}

// Settle 根据实际消耗额度进行结算。
// 资金来源和令牌额度分两步提交：若资金来源已提交但令牌调整失败，
// 会标记 fundingSettled 防止 Refund 对已提交的资金来源执行退款。
func (s *BillingSession) Settle(actualQuota int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.settled {
		return nil
	}
	delta := actualQuota - s.preConsumedQuota
	if delta == 0 {
		s.settled = true
		s.settledQuota = actualQuota
		return nil
	}
	// 1) 调整资金来源（仅在尚未提交时执行，防止重复调用）
	if !s.fundingSettled {
		if err := s.funding.Settle(delta); err != nil {
			return err
		}
		s.fundingSettled = true
	}
	// 2) 调整令牌额度
	var tokenErr error
	if !s.relayInfo.IsPlayground {
		if delta > 0 {
			tokenErr = model.DecreaseTokenQuota(s.relayInfo.TokenId, s.relayInfo.TokenKey, delta)
		} else {
			tokenErr = model.IncreaseTokenQuota(s.relayInfo.TokenId, s.relayInfo.TokenKey, -delta)
		}
		if tokenErr != nil {
			//资金来源已提交，令牌调整失败只能记录；标记 settled防止 Refund误退
			//资金。这会让该令牌的剩余额度多记 delta（可超出配额使用），必须带
			// requestId落一条持久化错误日志便于对账：SysError只进 stderr，
			//进程重启后连这条缺口都查不到。
			message := fmt.Sprintf("token quota adjust failed after funding settled, token quota now over-credited by %d (userId=%d, tokenId=%d, requestId=%s): %s",
				delta, s.relayInfo.UserId, s.relayInfo.TokenId, s.relayInfo.RequestId, tokenErr.Error())
			common.SysError(message)
			model.RecordLog(s.relayInfo.UserId, model.LogTypeError, message)
		}
	}
	// 3) 更新 relayInfo 上的订阅 PostDelta（用于日志）
	if s.funding.Source() == BillingSourceSubscription {
		s.relayInfo.SubscriptionPostDelta += int64(delta)
	}
	s.settled = true
	s.settledQuota = actualQuota
	return tokenErr
}

// Refund 退还所有预扣费，幂等安全，异步执行。
func (s *BillingSession) Refund(c *gin.Context) {
	s.mu.Lock()
	if s.settled || s.refunded || !s.needsRefundLocked() {
		s.mu.Unlock()
		return
	}
	s.refunded = true
	s.mu.Unlock()

	logger.LogInfo(c, fmt.Sprintf("用户 %d 请求失败, 返还预扣费（token_quota=%s, funding=%s）",
		s.relayInfo.UserId,
		logger.FormatQuota(s.tokenConsumed),
		s.funding.Source(),
	))

	// 复制需要的值到闭包中
	tokenId := s.relayInfo.TokenId
	tokenKey := s.relayInfo.TokenKey
	isPlayground := s.relayInfo.IsPlayground
	tokenConsumed := s.tokenConsumed
	extraReserved := s.extraReserved
	pendingFundingRollback := s.pendingFundingRollback
	subscriptionId := s.relayInfo.SubscriptionId
	attemptKey := s.billingAttemptKey()
	funding := s.funding

	gopool.Go(func() {
		// 1) 退还资金来源
		if err := funding.Refund(); err != nil {
			common.SysLog("error refunding billing source: " + err.Error())
			recordRefundFailure(s.relayInfo.UserId, s.relayInfo.RequestId, funding.Source(), s.preConsumedQuota, s.relayInfo.TokenId, err)
		}
		// 补充预扣的退款必须用预扣记录真正的键（BillingAttemptKey）查跨周期
		// 归属：bootstrap 恢复后 attemptKey 与 RequestId 不同，用 RequestId
		// 查不到预扣记录，守卫失效，跨周期退款会冲掉新周期用量。退款本身
		// 也走去重账本，重试不会重复退。
		if extraReserved > 0 && funding.Source() == BillingSourceSubscription && subscriptionId > 0 {
			component := fmt.Sprintf("extra-refund:%d", extraReserved)
			if _, err := model.ApplySubscriptionDeltaOnce(billingReserveScope, attemptKey, component, attemptKey, subscriptionId, -int64(extraReserved), false); err != nil {
				common.SysLog("error refunding subscription extra reserved quota: " + err.Error())
				recordRefundFailure(s.relayInfo.UserId, s.relayInfo.RequestId, "subscription_extra", extraReserved, s.relayInfo.TokenId, err)
			}
		}
		// 补充预扣失败时已经落到订阅上的扣款不在预扣记录里：refundWithRetry
		// 重试的是同一个叠加型增量（不可回滚），这里直接退还，失败则留下
		// 对账记录。同样用 attemptKey 判定跨周期归属、走去重账本。
		if pendingFundingRollback > 0 && funding.Source() == BillingSourceSubscription && subscriptionId > 0 {
			component := fmt.Sprintf("pending-rollback:%d", pendingFundingRollback)
			if _, err := model.ApplySubscriptionDeltaOnce(billingReserveScope, attemptKey, component, attemptKey, subscriptionId, -int64(pendingFundingRollback), false); err != nil {
				common.SysLog("error refunding pending subscription funding rollback: " + err.Error())
				recordRefundFailure(s.relayInfo.UserId, s.relayInfo.RequestId, "subscription_pending_rollback", pendingFundingRollback, s.relayInfo.TokenId, err)
			}
		}
		// 2) 退还令牌额度
		if tokenConsumed > 0 && !isPlayground {
			if err := model.IncreaseTokenQuota(tokenId, tokenKey, tokenConsumed); err != nil {
				common.SysLog("error refunding token quota: " + err.Error())
				recordRefundFailure(s.relayInfo.UserId, s.relayInfo.RequestId, "token", tokenConsumed, s.relayInfo.TokenId, err)
			}
		}
	})
}

// recordRefundFailure 在退款失败时写一条持久化的错误日志。退款中的
// IncreaseUserQuota 是非幂等操作，不能重试，只能留下可检索的记录供人工
// 对账；只写 stderr 时，用户少退的预扣额度没有任何留痕。
func recordRefundFailure(userId int, requestId string, source string, quota int, tokenId int, err error) {
	model.RecordLog(userId, model.LogTypeError, fmt.Sprintf(
		"预扣退款失败: source=%s quota=%s token_id=%d request_id=%s error=%s",
		source, logger.FormatQuota(quota), tokenId, requestId, err.Error()))
}

// NeedsRefund 返回是否存在需要退还的预扣状态。
func (s *BillingSession) NeedsRefund() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.needsRefundLocked()
}

// IsSettled 返回会话是否已按实际用量结算（含 delta 为 0 的直接结算）。
func (s *BillingSession) IsSettled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settled
}

// SettledQuota 返回 Settle 落定的实际额度。仅在 IsSettled 为 true 时有意义；
// 0 表示 delta 等于负的预扣额度，预扣费已被整笔退还。
func (s *BillingSession) SettledQuota() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settledQuota
}

func (s *BillingSession) needsRefundLocked() bool {
	if s.settled || s.refunded || s.fundingSettled {
		// fundingSettled 时资金来源已提交结算，不能再退预扣费
		return false
	}
	if s.tokenConsumed > 0 {
		return true
	}
	if s.pendingFundingRollback > 0 {
		return true
	}
	// 订阅可能在 tokenConsumed=0 时仍预扣了额度
	if sub, ok := s.funding.(*SubscriptionFunding); ok && sub.preConsumed > 0 {
		return true
	}
	return false
}

// GetPreConsumedQuota 返回实际预扣的额度。
func (s *BillingSession) GetPreConsumedQuota() int {
	return s.preConsumedQuota
}

func (s *BillingSession) Reserve(targetQuota int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.settled || s.refunded || s.trusted || targetQuota <= s.preConsumedQuota {
		return nil
	}

	delta := targetQuota - s.preConsumedQuota
	if delta <= 0 {
		return nil
	}

	if err := s.alignReserveLedgerLocked(); err != nil {
		return err
	}
	if targetQuota <= s.preConsumedQuota {
		return nil
	}
	delta = targetQuota - s.preConsumedQuota

	if err := s.reserveFunding(delta, targetQuota); err != nil {
		return err
	}
	if err := s.reserveToken(delta, targetQuota); err != nil {
		if !s.rollbackFundingReserve(delta, targetQuota) {
			// 回滚失败时资金方自己的 consumed/preConsumed 仍包含这笔扣款，
			// funding.Refund 会走同一条非幂等退还路径再试一次；这里也必须让
			// NeedsRefund 看到它，否则 Refund 直接早退、这笔额度永久损失。
			s.pendingFundingRollback += delta
		}
		return err
	}

	s.preConsumedQuota += delta
	s.tokenConsumed += delta
	s.extraReserved += delta
	s.syncRelayInfo()
	return nil
}

// ---------------------------------------------------------------------------
// PreConsume - 统一预扣费入口（含信任额度旁路）
// ---------------------------------------------------------------------------

// preConsume 执行预扣费：信任检查 -> 令牌预扣 -> 资金来源预扣。
// 任一步骤失败时原子回滚已完成的步骤。
func (s *BillingSession) preConsume(c *gin.Context, quota int) *types.NewAPIError {
	effectiveQuota := quota

	// ---- 信任额度旁路 ----
	if s.shouldTrust(c) {
		s.trusted = true
		effectiveQuota = 0
		logger.LogInfo(c, fmt.Sprintf("用户 %d 额度充足, 信任且不需要预扣费 (funding=%s)", s.relayInfo.UserId, s.funding.Source()))
	} else if effectiveQuota > 0 {
		logger.LogInfo(c, fmt.Sprintf("用户 %d 需要预扣费 %s (funding=%s)", s.relayInfo.UserId, logger.FormatQuota(effectiveQuota), s.funding.Source()))
	}

	// ---- 1) 预扣令牌额度 ----
	if effectiveQuota > 0 {
		if err := PreConsumeTokenQuota(s.relayInfo, effectiveQuota); err != nil {
			return types.NewErrorWithStatusCode(err, types.ErrorCodePreConsumeTokenQuotaFailed, http.StatusForbidden, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
		}
		s.tokenConsumed = effectiveQuota
	}

	// ---- 2) 预扣资金来源 ----
	if err := s.funding.PreConsume(effectiveQuota); err != nil {
		// 预扣费失败，回滚令牌额度
		if s.tokenConsumed > 0 && !s.relayInfo.IsPlayground {
			if rollbackErr := model.IncreaseTokenQuota(s.relayInfo.TokenId, s.relayInfo.TokenKey, s.tokenConsumed); rollbackErr != nil {
				//会话因预扣失败不会挂到 relayInfo上，调用方不会再走 Refund：
				//这笔令牌额度只在这里见过一次，必须留下持久化错误记录，否则
				//用户 API key的可用额度永久少一截且无从对账。
				common.SysLog(fmt.Sprintf("error rolling back token quota (userId=%d, tokenId=%d, amount=%d, fundingErr=%s): %s",
					s.relayInfo.UserId, s.relayInfo.TokenId, s.tokenConsumed, err.Error(), rollbackErr.Error()))
				recordRefundFailure(s.relayInfo.UserId, s.relayInfo.RequestId, "token_preconsume_rollback", s.tokenConsumed, s.relayInfo.TokenId, rollbackErr)
			}
			s.tokenConsumed = 0
		}
		if errors.Is(err, model.ErrUserQuotaInsufficient) {
			return types.NewErrorWithStatusCode(
				fmt.Errorf("用户额度不足"),
				types.ErrorCodeInsufficientUserQuota, http.StatusForbidden,
				types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
		}
		// 只有“确实没有可用订阅”才映射成额度不足。查询失败等真实错误必须走
		// 通用错误分支：否则 subscription_first 会静默回退钱包扣费，
		// subscription_only 会把数据库故障误报成“未配置订阅”。
		if errors.Is(err, model.ErrNoActiveSubscription) || errors.Is(err, model.ErrSubscriptionQuotaInsufficient) {
			return types.NewErrorWithStatusCode(fmt.Errorf("订阅额度不足或未配置订阅: %s", err.Error()), types.ErrorCodeInsufficientUserQuota, http.StatusForbidden, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
		}
		return types.NewError(err, types.ErrorCodeUpdateDataError, types.ErrOptionWithSkipRetry())
	}

	s.preConsumedQuota = effectiveQuota

	// ---- 同步 RelayInfo 兼容字段 ----
	s.syncRelayInfo()

	return nil
}

// billingAttemptKey 返回本次计费尝试的幂等键。预扣记录、预留账本与退款
// 守卫都必须使用同一个键：bootstrap 恢复会轮换它，用原始 RequestId 查
// 预扣记录会查不到，跨周期守卫随之失效。
func (s *BillingSession) billingAttemptKey() string {
	if s.relayInfo.BillingAttemptKey != "" {
		return s.relayInfo.BillingAttemptKey
	}
	return s.relayInfo.RequestId
}

// alignReserveLedgerLocked 把会话状态追平到已提交的预留账本。Reserve 的
// 扣款与账本在同一事务提交，之后才更新会话字段；若提交成功而调用方收到
// 错误（lost-ack），会话状态落后于账本，下一轮 Reserve 会按旧基线重算
// 差额、把同一笔预留再扣一遍。这里以「初始预扣 + 账本净额」为目标基线，
// 只对落后的一侧补差，并把会话字段追平。
//
// 补差本身也走去重账本（reserve-fill），崩溃后重试同样只应用一次；补差
// 只把较小一侧拉平到目标净额，不会推高目标，不会形成追平循环。
func (s *BillingSession) alignReserveLedgerLocked() error {
	sub, ok := s.funding.(*SubscriptionFunding)
	if !ok || sub.subscriptionId <= 0 {
		return nil
	}
	attemptKey := s.billingAttemptKey()
	appliedSub, err := model.SubscriptionReserveAppliedTotal(billingReserveScope, attemptKey)
	if err != nil {
		return types.NewError(err, types.ErrorCodeUpdateDataError, types.ErrOptionWithSkipRetry())
	}
	appliedToken, err := model.TokenReserveAppliedTotal(billingReserveScope, attemptKey)
	if err != nil {
		return types.NewError(err, types.ErrorCodeUpdateDataError, types.ErrOptionWithSkipRetry())
	}
	base := sub.preConsumed
	expected := base + appliedSub
	if base+appliedToken > expected {
		expected = base + appliedToken
	}
	if expected <= int64(s.preConsumedQuota) {
		return nil
	}
	component := fmt.Sprintf("reserve-fill:%d", expected)
	if gap := expected - (base + appliedSub); gap > 0 {
		if _, err := model.ApplySubscriptionDeltaOnce(billingReserveScope, attemptKey, component, attemptKey, sub.subscriptionId, gap, false); err != nil {
			return types.NewErrorWithStatusCode(
				fmt.Errorf("订阅额度不足或未配置订阅: %s", err.Error()),
				types.ErrorCodeInsufficientUserQuota, http.StatusForbidden,
				types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
		}
	}
	if gap := expected - (base + appliedToken); gap > 0 && !s.relayInfo.IsPlayground {
		// 补令牌缺额不带余额守卫：这笔预留的订阅腿已经落账，令牌腿补齐是
		// 同一笔预留的组成部分，欠账必须落（与 Settle 超额落账同理）。
		if _, err := model.ApplyTokenQuotaDeltaOnce(billingReserveScope, attemptKey, component, s.relayInfo.TokenId, s.relayInfo.TokenKey, int(gap)); err != nil {
			return types.NewErrorWithStatusCode(err, types.ErrorCodePreConsumeTokenQuotaFailed, http.StatusForbidden, types.ErrOptionWithSkipRetry())
		}
	}
	s.preConsumedQuota = int(expected)
	s.tokenConsumed = int(expected)
	s.extraReserved = int(expected - base)
	s.syncRelayInfo()
	return nil
}

func (s *BillingSession) reserveFunding(delta int, targetQuota int) error {
	switch funding := s.funding.(type) {
	case *WalletFunding:
		if err := model.DecreaseUserQuotaGuarded(funding.userId, delta); err != nil {
			return types.NewError(err, types.ErrorCodeUpdateDataError, types.ErrOptionWithSkipRetry())
		}
		funding.consumed += delta
		return nil
	case *SubscriptionFunding:
		// 预留与去重账本同事务：lost-ack 后重试同一目标额度不会再扣一次。
		component := fmt.Sprintf("reserve:%d", targetQuota)
		if _, err := model.ApplySubscriptionDeltaOnce(billingReserveScope, s.billingAttemptKey(), component, s.billingAttemptKey(), funding.subscriptionId, int64(delta), false); err != nil {
			return types.NewErrorWithStatusCode(
				fmt.Errorf("订阅额度不足或未配置订阅: %s", err.Error()),
				types.ErrorCodeInsufficientUserQuota,
				http.StatusForbidden,
				types.ErrOptionWithSkipRetry(),
				types.ErrOptionWithNoRecordErrorLog(),
			)
		}
		return nil
	default:
		return types.NewError(fmt.Errorf("unsupported funding source: %s", s.funding.Source()), types.ErrorCodeUpdateDataError, types.ErrOptionWithSkipRetry())
	}
}

// rollbackFundingReserve 返回资金是否已成功退回。
func (s *BillingSession) rollbackFundingReserve(delta int, targetQuota int) bool {
	switch funding := s.funding.(type) {
	case *WalletFunding:
		if err := model.IncreaseUserQuota(funding.userId, delta, false); err != nil {
			common.SysLog("error rolling back wallet funding reserve: " + err.Error())
			// consumed 仍包含这笔扣款，Refund 会据此退还。
			return false
		}
		funding.consumed -= delta
		return true
	case *SubscriptionFunding:
		component := fmt.Sprintf("reserve-rollback:%d", targetQuota)
		if _, err := model.ApplySubscriptionDeltaOnce(billingReserveScope, s.billingAttemptKey(), component, s.billingAttemptKey(), funding.subscriptionId, -int64(delta), false); err != nil {
			common.SysLog("error rolling back subscription funding reserve: " + err.Error())
			return false
		}
		return true
	}
	return true
}

func (s *BillingSession) reserveToken(delta int, targetQuota int) error {
	if delta <= 0 || s.relayInfo.IsPlayground {
		return nil
	}
	// 令牌预留与去重账本同事务，lost-ack 重试幂等；有额度上限的令牌保留
	// SQL 层准入守卫（余额不足时语句不生效），unlimited 令牌无守卫。
	component := fmt.Sprintf("reserve:%d", targetQuota)
	var err error
	if s.relayInfo.TokenUnlimited {
		_, err = model.ApplyTokenQuotaDeltaOnce(billingReserveScope, s.billingAttemptKey(), component, s.relayInfo.TokenId, s.relayInfo.TokenKey, delta)
	} else {
		_, err = model.ApplyTokenQuotaDeltaGuardedOnce(billingReserveScope, s.billingAttemptKey(), component, s.relayInfo.TokenId, s.relayInfo.TokenKey, delta)
	}
	if err != nil {
		if errors.Is(err, model.ErrTokenQuotaInsufficient) {
			return types.NewErrorWithStatusCode(
				fmt.Errorf("token quota is not enough, need quota: %d", delta),
				types.ErrorCodePreConsumeTokenQuotaFailed, http.StatusForbidden,
				types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
		}
		return types.NewErrorWithStatusCode(err, types.ErrorCodePreConsumeTokenQuotaFailed, http.StatusForbidden, types.ErrOptionWithSkipRetry())
	}
	return nil
}

// shouldTrust 统一信任额度检查，适用于钱包和订阅。
func (s *BillingSession) shouldTrust(c *gin.Context) bool {
	// 异步任务（ForcePreConsume=true）必须预扣全额，不允许信任旁路
	if s.relayInfo.ForcePreConsume {
		return false
	}

	trustQuota := common.GetTrustQuota()
	if trustQuota <= 0 {
		return false
	}

	// 检查令牌是否充足
	tokenTrusted := s.relayInfo.TokenUnlimited
	if !tokenTrusted {
		tokenQuota := c.GetInt("token_quota")
		tokenTrusted = tokenQuota > trustQuota
	}
	if !tokenTrusted {
		return false
	}

	switch s.funding.Source() {
	case BillingSourceWallet:
		return s.relayInfo.UserQuota > trustQuota
	case BillingSourceSubscription:
		// 订阅不能启用信任旁路。原因：
		// 1. PreConsumeUserSubscription 要求 amount>0 来创建预扣记录并锁定订阅
		// 2. SubscriptionFunding.PreConsume 忽略参数，始终用 s.amount 预扣
		// 3. 若信任旁路将 effectiveQuota 设为 0，会导致 preConsumedQuota 与实际订阅预扣不一致
		return false
	default:
		return false
	}
}

// syncRelayInfo 将 BillingSession 的状态同步到 RelayInfo 的兼容字段上。
func (s *BillingSession) syncRelayInfo() {
	info := s.relayInfo
	info.FinalPreConsumedQuota = s.preConsumedQuota
	info.BillingSource = s.funding.Source()

	if sub, ok := s.funding.(*SubscriptionFunding); ok {
		info.SubscriptionId = sub.subscriptionId
		info.SubscriptionPreConsumed = sub.preConsumed + int64(s.extraReserved)
		info.SubscriptionPostDelta = 0
		info.SubscriptionAmountTotal = sub.AmountTotal
		info.SubscriptionAmountUsedAfterPreConsume = sub.AmountUsedAfter + int64(s.extraReserved)
		info.SubscriptionPlanId = sub.PlanId
		info.SubscriptionPlanTitle = sub.PlanTitle
	} else {
		info.SubscriptionId = 0
		info.SubscriptionPreConsumed = 0
	}
}

// ---------------------------------------------------------------------------
// NewBillingSession 工厂 - 根据计费偏好创建会话并处理回退
// ---------------------------------------------------------------------------

// NewBillingSession 根据用户计费偏好创建 BillingSession，处理 subscription_first / wallet_first 的回退。
func NewBillingSession(c *gin.Context, relayInfo *relaycommon.RelayInfo, preConsumedQuota int) (*BillingSession, *types.NewAPIError) {
	if relayInfo == nil {
		return nil, types.NewError(fmt.Errorf("relayInfo is nil"), types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
	}

	pref := common.NormalizeBillingPreference(relayInfo.UserSetting.BillingPreference)

	// 钱包路径需要先检查用户额度
	tryWallet := func() (*BillingSession, *types.NewAPIError) {
		userQuota, err := model.GetUserQuota(relayInfo.UserId, false)
		if err != nil {
			return nil, types.NewError(err, types.ErrorCodeQueryDataError, types.ErrOptionWithSkipRetry())
		}
		if userQuota <= 0 {
			return nil, types.NewErrorWithStatusCode(
				fmt.Errorf("用户额度不足, 剩余额度: %s", logger.FormatQuota(userQuota)),
				types.ErrorCodeInsufficientUserQuota, http.StatusForbidden,
				types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
		}
		if userQuota-preConsumedQuota < 0 {
			return nil, types.NewErrorWithStatusCode(
				fmt.Errorf("预扣费额度失败, 用户剩余额度: %s, 需要预扣费额度: %s", logger.FormatQuota(userQuota), logger.FormatQuota(preConsumedQuota)),
				types.ErrorCodeInsufficientUserQuota, http.StatusForbidden,
				types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
		}
		relayInfo.UserQuota = userQuota

		session := &BillingSession{
			relayInfo: relayInfo,
			funding:   &WalletFunding{userId: relayInfo.UserId},
		}
		if apiErr := session.preConsume(c, preConsumedQuota); apiErr != nil {
			return nil, apiErr
		}
		return session, nil
	}

	trySubscription := func() (*BillingSession, *types.NewAPIError) {
		subConsume := int64(preConsumedQuota)
		if subConsume <= 0 {
			subConsume = 1
		}
		// BillingAttemptKey 由 NewRelayInfo 初始化为 RequestId，bootstrap 恢复
		// 重建会话时轮换；为空时回退到 RequestId，保持手工构造 RelayInfo 的旧行为。
		billingRequestId := relayInfo.BillingAttemptKey
		if billingRequestId == "" {
			billingRequestId = relayInfo.RequestId
		}
		session := &BillingSession{
			relayInfo: relayInfo,
			funding: &SubscriptionFunding{
				requestId: billingRequestId,
				userId:    relayInfo.UserId,
				modelName: relayInfo.OriginModelName,
				amount:    subConsume,
			},
		}
		// 必须传 subConsume 而非 preConsumedQuota，保证 SubscriptionFunding.amount、
		// preConsume 参数和 FinalPreConsumedQuota 三者一致，避免订阅多扣费。
		if apiErr := session.preConsume(c, int(subConsume)); apiErr != nil {
			return nil, apiErr
		}
		return session, nil
	}

	switch pref {
	case "subscription_only":
		return trySubscription()
	case "wallet_only":
		return tryWallet()
	case "wallet_first":
		session, err := tryWallet()
		if err != nil {
			if err.GetErrorCode() == types.ErrorCodeInsufficientUserQuota {
				return trySubscription()
			}
			return nil, err
		}
		return session, nil
	case "subscription_first":
		fallthrough
	default:
		hasSub, subCheckErr := model.HasActiveUserSubscription(relayInfo.UserId)
		if subCheckErr != nil {
			return nil, types.NewError(subCheckErr, types.ErrorCodeQueryDataError, types.ErrOptionWithSkipRetry())
		}
		if !hasSub {
			return tryWallet()
		}
		session, apiErr := trySubscription()
		if apiErr != nil {
			if apiErr.GetErrorCode() == types.ErrorCodeInsufficientUserQuota {
				return tryWallet()
			}
			return nil, apiErr
		}
		return session, nil
	}
}
