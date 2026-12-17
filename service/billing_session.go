package service

import (
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"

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
	preConsumedQuota int // 实际预扣额度（信任用户可能为 0）
	tokenConsumed    int // 令牌额度实际扣减量
	extraReserved    int // 发送前补充预扣的额度（订阅退款时需要单独回滚）
	// reserveBase 是初始预扣额度，不随补充预扣变化。补充预扣的账本目标
	// 一律是 reserveBase + extra；结算与退款把账本净额换算回总预扣时也以
	// 它为基准，因此会话字段落后不会导致多收或多退。
	reserveBase    int
	trusted        bool // 是否命中信任额度旁路
	fundingSettled bool // funding.Settle 已成功，资金来源已提交
	settled        bool // Settle 全部完成（资金 + 令牌）
	settledQuota   int  // Settle 落定的实际额度（0 表示整笔预扣已退还）
	refunded       bool // Refund 已调用
	// 令牌腿的结算进度。资金腿失败时 Settle 仍会调整令牌额度（预扣不能滞留），
	// 但会话保持未结算，以便 Refund 或换渠道重放；这两条后续路径都必须知道
	// 令牌腿已经应用了多少，否则同一份用量会被二次扣减（重放）或漏退（退款）。
	tokenLegSettled   bool // 令牌腿已按实际用量调整
	tokenLegSettledAt int  // 令牌腿最近一次调整到的额度基线（续算增量用）
	tokenLegDelta     int  // 令牌腿已应用的累计调整量（退款补偿用）
	mu                sync.Mutex
}

// Settle 根据实际消耗额度进行结算。
// 资金来源和令牌额度分两步提交：若资金来源已提交但令牌调整失败，
// 会标记 fundingSettled 防止 Refund 对已提交的资金来源执行退款。
//
// 结算基线取自预留账本净额而不是会话字段：中途失败的补充预扣（令牌不足
// 后回滚、回滚 lost-ack、预留 lost-ack）都会改变资金来源实际占用的额度，
// 而会话字段只在 Reserve 成功返回时推进。按会话字段结算会把同一笔钱再
// 收一次（回滚失败后会话仍停在旧基线），按账本净额结算则总能收敛到实际
// 用量。
func (s *BillingSession) Settle(actualQuota int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.settled {
		return nil
	}
	if s.refunded {
		// 预扣已经整笔退还，再结算等于对同一用量重新收一次钱。
		return fmt.Errorf("billing session already refunded")
	}
	fundingNet, err := s.fundingReserveNet()
	if err != nil {
		return fmt.Errorf("read funding reserve ledger: %w", err)
	}
	tokenNet, err := s.tokenReserveNet()
	if err != nil {
		return fmt.Errorf("read token reserve ledger: %w", err)
	}
	// 每条腿实际占用的额度 = 初始预扣 + 该腿账本净额。会话字段只在 Reserve
	// 成功返回时推进，永远不高于实际占用；因此取两者较大值作为已收基线：
	// 账本更前瞻（lost-ack、回滚失败）时按账本算，账本为空而会话有初始预扣
	// （手工构造或未经账本的预扣）时按会话字段算。两者在正常路径上相等。
	fundingTaken := s.reserveBase + int(fundingNet)
	if s.preConsumedQuota > fundingTaken {
		fundingTaken = s.preConsumedQuota
	}
	tokenTaken := s.reserveBase + int(tokenNet)
	if s.preConsumedQuota > tokenTaken {
		tokenTaken = s.preConsumedQuota
	}
	delta := actualQuota - fundingTaken
	// 1) 调整资金来源（仅在尚未提交时执行，防止重复调用）
	var fundingErr error
	if !s.fundingSettled {
		if delta != 0 {
			if err := s.funding.Settle(delta); err != nil {
				// 订阅行可能在请求在途时被管理员硬删（NotFound），或出现瞬时
				// 错误：来源无法落账时仍要继续结算令牌腿，此前直接返回会让
				// 令牌的预扣与实际差额永远不调整（预扣滞留）。来源错误照常
				// 上抛，且不标记 fundingSettled（Refund 仍可退还该腿）。
				fundingErr = err
			}
		}
		if fundingErr == nil {
			s.fundingSettled = true
		}
	}
	// 2) 调整令牌额度
	//
	// 增量以上次结算到的基线为准：资金腿失败时本次仍会调整令牌腿（预扣不能
	// 滞留），随后换渠道重放会再次进入 Settle（会话未结算）；若每次都按账本
	// 重算，同一份已应用的用量会被再扣一次。基线取 tokenLegSettledAt 时只补
	// 「新实际额度 - 旧基线」。
	var tokenErr error
	if !s.relayInfo.IsPlayground {
		tokenBase := tokenTaken
		if s.tokenLegSettled {
			tokenBase = s.tokenLegSettledAt
		}
		tokenDelta := actualQuota - tokenBase
		if tokenDelta != 0 {
			if tokenDelta > 0 {
				tokenErr = model.DecreaseTokenQuota(s.relayInfo.TokenId, s.relayInfo.TokenKey, tokenDelta)
			} else {
				tokenErr = model.IncreaseTokenQuota(s.relayInfo.TokenId, s.relayInfo.TokenKey, -tokenDelta)
			}
			if tokenErr != nil {
				//资金来源已提交，令牌调整失败只能记录；标记 settled防止 Refund误退
				//资金。这会让该令牌的剩余额度多记 delta（可超出配额使用），必须带
				// requestId落一条持久化错误日志便于对账：SysError只进 stderr，
				//进程重启后连这条缺口都查不到。
				message := fmt.Sprintf("token quota adjust failed after funding settled, token quota now over-credited by %d (userId=%d, tokenId=%d, requestId=%s): %s",
					tokenDelta, s.relayInfo.UserId, s.relayInfo.TokenId, s.relayInfo.RequestId, tokenErr.Error())
				common.SysError(message)
				model.RecordLog(s.relayInfo.UserId, model.LogTypeError, message)
			} else {
				s.tokenLegDelta += tokenDelta
				s.tokenLegSettled = true
				s.tokenLegSettledAt = actualQuota
			}
		} else {
			// 增量恰为 0：令牌腿已停在目标额度上，同样记为已结算，避免重放时
			// 按账本重算出一个并不存在的增量。
			s.tokenLegSettled = true
			s.tokenLegSettledAt = actualQuota
		}
	}
	if fundingErr != nil {
		return fundingErr
	}
	// 3) 更新 relayInfo 上的订阅 PostDelta（用于日志）
	if s.funding.Source() == BillingSourceSubscription {
		s.relayInfo.SubscriptionPostDelta += int64(delta)
	}
	s.settled = true
	s.settledQuota = actualQuota
	return tokenErr
}

// pendingRefunds 追踪已调度到 gopool、尚未执行完的退款。退款闭包使用
// 进程级数据库句柄；测试在还原或关闭句柄前必须等它排空，否则迟到的退款
// 会落到下一个测试的库上并留下串场的错误日志行。
// 计数与"空闲通道"而不是 sync.WaitGroup：WaitGroup 的超时等待会在超时后
// 留下挂起的 waiter，下一次 Add 使计数归零时触发 "WaitGroup is reused
// before previous Wait has returned" panic；这里超时只放弃 select，不留
// 任何注册状态。
var (
	pendingRefundMu    sync.Mutex
	pendingRefundCount int
	pendingRefundIdle  = closedChan()
)

func closedChan() chan struct{} {
	ch := make(chan struct{})
	close(ch)
	return ch
}

func beginPendingRefund() {
	pendingRefundMu.Lock()
	if pendingRefundCount == 0 {
		pendingRefundIdle = make(chan struct{})
	}
	pendingRefundCount++
	pendingRefundMu.Unlock()
}

func endPendingRefund() {
	pendingRefundMu.Lock()
	pendingRefundCount--
	if pendingRefundCount == 0 {
		close(pendingRefundIdle)
	}
	pendingRefundMu.Unlock()
}

// WaitPendingRefunds 等待已调度的退款全部执行完，最多等 timeout；
// 返回是否已排空。只在测试或进程收尾阶段调用。
func WaitPendingRefunds(timeout time.Duration) bool {
	pendingRefundMu.Lock()
	if pendingRefundCount == 0 {
		pendingRefundMu.Unlock()
		return true
	}
	idle := pendingRefundIdle
	pendingRefundMu.Unlock()
	if timeout <= 0 {
		<-idle
		return true
	}
	select {
	case <-idle:
		return true
	case <-time.After(timeout):
		return false
	}
}

// Refund 退还所有预扣费，幂等安全，异步执行。
func (s *BillingSession) Refund(c *gin.Context) {
	s.mu.Lock()
	if s.settled || s.refunded || s.fundingSettled {
		s.mu.Unlock()
		return
	}
	// 会话字段看不到「补充预扣已扣、回滚 lost-ack」这类账本净额，是否退款
	// 必须同时看账本：只在读成功且净额为 0 时才允许早退。
	ledgerFundingNet, ledgerFundingErr := s.fundingReserveNet()
	ledgerTokenNet, ledgerTokenErr := s.tokenReserveNet()
	if !s.needsRefundLocked() &&
		(ledgerFundingErr != nil || ledgerFundingNet <= 0) &&
		(ledgerTokenErr != nil || ledgerTokenNet <= 0) {
		s.mu.Unlock()
		return
	}
	s.refunded = true
	tokenLegDelta := s.tokenLegDelta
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
	tokenBase := s.reserveBase
	if tokenBase == 0 && s.preConsumedQuota > 0 {
		// 与 Settle 相同的回退：手工构造的会话没有经历 preConsume。
		tokenBase = s.preConsumedQuota
	}
	// 令牌腿若已在资金腿失败前按实际用量调整过，这笔已应用的差额必须随预扣
	// 一起退还：只退 reserveBase 会把净额停在「实际用量 - 预扣」，用户既没有
	// 被完整退款，也没有按实际用量计费。
	tokenBase += tokenLegDelta
	fundingNet, fundingNetErr := ledgerFundingNet, ledgerFundingErr
	tokenNet, tokenNetErr := ledgerTokenNet, ledgerTokenErr
	if fundingNetErr != nil {
		common.SysLog("error reading funding reserve ledger for refund: " + fundingNetErr.Error())
	}
	if tokenNetErr != nil {
		common.SysLog("error reading token reserve ledger for refund: " + tokenNetErr.Error())
	}
	userId := s.relayInfo.UserId
	subscriptionId := s.relayInfo.SubscriptionId
	if sub, ok := s.funding.(*SubscriptionFunding); ok && sub.subscriptionId > 0 {
		// 预扣刚完成时 session 就是权威来源；relayInfo 字段可能因失败路径未同步。
		subscriptionId = sub.subscriptionId
	}
	attemptKey := s.billingAttemptKey()
	funding := s.funding

	beginPendingRefund()
	gopool.Go(func() {
		defer endPendingRefund()
		// 1) 退还初始预扣
		if err := funding.Refund(); err != nil {
			common.SysLog("error refunding billing source: " + err.Error())
			recordRefundFailure(s.relayInfo.UserId, s.relayInfo.RequestId, funding.Source(), tokenBase, s.relayInfo.TokenId, err)
		}
		// 2) 补充预扣按账本归零。状态行保存的是净额，重复调用差额为 0；
		// 回滚已提交但调用方收到错误的场景也不会被多退一次。跨周期守卫由
		// 账本函数按 attemptKey 判定——bootstrap 恢复后 attemptKey 与
		// RequestId 不同，用 RequestId 查不到预扣记录会让守卫失效。
		if fundingNetErr == nil {
			switch funding.Source() {
			case BillingSourceSubscription:
				if subscriptionId > 0 {
					if _, _, err := model.ApplyReserveSubscriptionToTarget(billingReserveScope, attemptKey, attemptKey, subscriptionId, 0); err != nil {
						common.SysLog("error refunding subscription extra reserved quota: " + err.Error())
						recordRefundFailure(s.relayInfo.UserId, s.relayInfo.RequestId, "subscription_extra", int(fundingNet), s.relayInfo.TokenId, err)
					}
				}
			case BillingSourceWallet:
				if _, _, err := model.ApplyReserveWalletToTarget(billingReserveScope, attemptKey, userId, 0); err != nil {
					common.SysLog("error refunding wallet extra reserved quota: " + err.Error())
					recordRefundFailure(s.relayInfo.UserId, s.relayInfo.RequestId, "wallet_extra", int(fundingNet), s.relayInfo.TokenId, err)
				}
			}
		} else if s.extraReserved > 0 {
			// 账本净额读取失败不能只留一条记录：会话字段是此时唯一可用的下限。
			// 再尝试一次幂等的账本归零（applier 在事务内重读净额，成功即到账，
			// 差额为 0 时天然无操作）；只有这次也失败才落对账记录。
			var refundErr error
			switch funding.Source() {
			case BillingSourceSubscription:
				if subscriptionId > 0 {
					_, _, refundErr = model.ApplyReserveSubscriptionToTarget(billingReserveScope, attemptKey, attemptKey, subscriptionId, 0)
				}
			case BillingSourceWallet:
				_, _, refundErr = model.ApplyReserveWalletToTarget(billingReserveScope, attemptKey, userId, 0)
			}
			if refundErr != nil {
				recordRefundFailure(s.relayInfo.UserId, s.relayInfo.RequestId, "reserve_ledger_unreadable", s.extraReserved, s.relayInfo.TokenId, refundErr)
			}
		}
		// 3) 退还令牌：初始预扣走非幂等退还（失败留对账记录），补充预扣
		// 按账本归零（幂等）。
		if tokenBase > 0 && !isPlayground {
			if err := model.IncreaseTokenQuota(tokenId, tokenKey, tokenBase); err != nil {
				common.SysLog("error refunding token quota: " + err.Error())
				recordRefundFailure(s.relayInfo.UserId, s.relayInfo.RequestId, "token", tokenBase, s.relayInfo.TokenId, err)
			}
		} else if tokenBase < 0 && !isPlayground {
			// 额外预留大于最终用量时，直接退还额为负：后面的账本归零会释放
			// 比实际用量更多的额度，必须先扣回差额，净额才等于实际用量。
			if err := model.DecreaseTokenQuota(tokenId, tokenKey, -tokenBase); err != nil {
				common.SysLog("error compensating negative token refund: " + err.Error())
				recordRefundFailure(s.relayInfo.UserId, s.relayInfo.RequestId, "token_compensation", -tokenBase, s.relayInfo.TokenId, err)
			}
		}
		if tokenNetErr == nil && tokenNet > 0 && !isPlayground {
			if _, _, err := model.ApplyReserveTokenToTarget(billingReserveScope, attemptKey, tokenId, tokenKey, 0, false); err != nil {
				common.SysLog("error refunding token extra reserved quota: " + err.Error())
				recordRefundFailure(s.relayInfo.UserId, s.relayInfo.RequestId, "token_extra", int(tokenNet), s.relayInfo.TokenId, err)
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

// NeedsRefund 返回是否存在需要退还的预扣状态。除了会话字段，还要看预留
// 账本净额：补充预扣已扣、回滚 lost-ack 时会话字段看不到这笔额度。
func (s *BillingSession) NeedsRefund() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.settled || s.refunded || s.fundingSettled {
		return false
	}
	if s.needsRefundLocked() {
		return true
	}
	if net, err := s.fundingReserveNet(); err == nil && net > 0 {
		return true
	}
	if net, err := s.tokenReserveNet(); err == nil && net > 0 {
		return true
	}
	return false
}

// SettledTokenQuota 返回令牌腿已结算到的额度基线，以及令牌腿是否已经调整。
// 资金腿失败而令牌腿已调整时，提交侧据此记录令牌轴实际收取额，退款按它退。
func (s *BillingSession) SettledTokenQuota() (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tokenLegSettledAt, s.tokenLegSettled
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
	// 令牌腿已应用过调整（资金腿失败场景）：无论当初是否预扣（信任旁路
	// tokenConsumed 为 0），都有净额需要退还。
	if s.tokenLegDelta != 0 {
		return true
	}
	if s.tokenConsumed > 0 {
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

// Reserve 把两条账本腿推进到目标额度。目标是绝对净额而不是增量：
// 每条腿的状态行保存「已预留净额」，差额由账本函数在事务内计算并落账。
// 因此同一目标在 lost-ack 后重试只补差额，在回滚后重试又能重新落账。
func (s *BillingSession) Reserve(targetQuota int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.settled || s.refunded || s.trusted || targetQuota <= s.preConsumedQuota {
		return nil
	}

	desired := int64(targetQuota - s.reserveBase)
	previousFunding, _, err := s.reserveFundingToTarget(desired)
	if err != nil {
		return err
	}
	if _, _, err := s.reserveTokenToTarget(desired); err != nil {
		if _, _, rbErr := s.reserveFundingToTarget(previousFunding); rbErr != nil {
			// 回滚失败时账本净额仍是本次预留。结算与退款都以账本净额为准，
			// 不依赖会话字段，这条预留会在终态被收敛掉，这里只留对账线索。
			common.SysLog(fmt.Sprintf("error rolling back funding reserve (requestId=%s, target=%d): %s",
				s.relayInfo.RequestId, previousFunding, rbErr.Error()))
		}
		return err
	}

	s.preConsumedQuota = targetQuota
	s.tokenConsumed = targetQuota
	s.extraReserved = int(desired)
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
		// 确定性失败（余额不足/无订阅）说明扣减未发生，直接失败即可；
		// 其它错误（数据库连接类）的结果不确定：提交回执可能在扣减提交后
		// 丢失。不能盲目补退（未扣时补退等于凭空发钱），落一条带 requestId
		// 的持久化对账记录供人工核对。完整的幂等账本会给每个请求增加一次
		// 事务写，与热路径成本冲突，按此折中处理（CR P3-9 记录）。
		ambiguous := !errors.Is(err, model.ErrUserQuotaInsufficient) &&
			!errors.Is(err, model.ErrNoActiveSubscription) &&
			!errors.Is(err, model.ErrSubscriptionQuotaInsufficient)
		if ambiguous && effectiveQuota > 0 {
			recordRefundFailure(s.relayInfo.UserId, s.relayInfo.RequestId, "preconsume_ambiguous:"+s.funding.Source(), effectiveQuota, s.relayInfo.TokenId, err)
		}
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
	s.reserveBase = effectiveQuota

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

// fundingReserveNet 返回资金来源腿的账本净额（该计费尝试当前已预留的
// 额度）。结算与退款以它为准，而不是用可能落后的会话字段。
func (s *BillingSession) fundingReserveNet() (int64, error) {
	key := s.billingAttemptKey()
	switch s.funding.(type) {
	case *WalletFunding:
		return model.ReserveLegNet(billingReserveScope, key, model.ReserveLegWallet)
	case *SubscriptionFunding:
		return model.ReserveLegNet(billingReserveScope, key, model.ReserveLegSubscription)
	}
	return 0, nil
}

// tokenReserveNet 返回令牌腿的账本净额。Playground 不扣令牌。
func (s *BillingSession) tokenReserveNet() (int64, error) {
	if s.relayInfo.IsPlayground {
		return 0, nil
	}
	return model.ReserveLegNet(billingReserveScope, s.billingAttemptKey(), model.ReserveLegToken)
}

// reserveFundingToTarget 把资金来源腿推进到目标净额，返回推进前的净额供
// 回滚使用。账本状态行与额度变更同事务，lost-ack 重试只补差额。
func (s *BillingSession) reserveFundingToTarget(desired int64) (previous int64, gap int64, err error) {
	key := s.billingAttemptKey()
	switch funding := s.funding.(type) {
	case *WalletFunding:
		previous, gap, err = model.ApplyReserveWalletToTarget(billingReserveScope, key, funding.userId, desired)
		if err != nil {
			if errors.Is(err, model.ErrUserQuotaInsufficient) {
				return previous, gap, types.NewErrorWithStatusCode(
					fmt.Errorf("用户额度不足"),
					types.ErrorCodeInsufficientUserQuota, http.StatusForbidden,
					types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
			}
			return previous, gap, types.NewError(err, types.ErrorCodeUpdateDataError, types.ErrOptionWithSkipRetry())
		}
		return previous, gap, nil
	case *SubscriptionFunding:
		if funding.subscriptionId <= 0 {
			return 0, 0, types.NewError(fmt.Errorf("subscription funding without subscription id"), types.ErrorCodeUpdateDataError, types.ErrOptionWithSkipRetry())
		}
		previous, gap, err = model.ApplyReserveSubscriptionToTarget(billingReserveScope, key, key, funding.subscriptionId, desired)
		if err != nil {
			return previous, gap, types.NewErrorWithStatusCode(
				fmt.Errorf("订阅额度不足或未配置订阅: %s", err.Error()),
				types.ErrorCodeInsufficientUserQuota, http.StatusForbidden,
				types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
		}
		return previous, gap, nil
	}
	return 0, 0, types.NewError(fmt.Errorf("unsupported funding source: %s", s.funding.Source()), types.ErrorCodeUpdateDataError, types.ErrOptionWithSkipRetry())
}

// reserveTokenToTarget 把令牌腿推进到目标净额。有限额令牌带额度守卫；
// unlimited 令牌不加守卫（与旧行为一致）。
func (s *BillingSession) reserveTokenToTarget(desired int64) (previous int64, gap int64, err error) {
	if s.relayInfo.IsPlayground {
		return 0, 0, nil
	}
	previous, gap, err = model.ApplyReserveTokenToTarget(billingReserveScope, s.billingAttemptKey(),
		s.relayInfo.TokenId, s.relayInfo.TokenKey, desired, !s.relayInfo.TokenUnlimited)
	if err != nil {
		if errors.Is(err, model.ErrTokenQuotaInsufficient) {
			return previous, gap, types.NewErrorWithStatusCode(
				fmt.Errorf("token quota is not enough, need quota: %d", desired-gap),
				types.ErrorCodePreConsumeTokenQuotaFailed, http.StatusForbidden,
				types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
		}
		return previous, gap, types.NewErrorWithStatusCode(err, types.ErrorCodePreConsumeTokenQuotaFailed, http.StatusForbidden, types.ErrOptionWithSkipRetry())
	}
	return previous, gap, nil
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
