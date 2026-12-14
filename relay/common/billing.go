package common

import "github.com/gin-gonic/gin"

// BillingSettler 抽象计费会话的生命周期操作。
// 由 service.BillingSession 实现，存储在 RelayInfo 上以避免循环引用。
type BillingSettler interface {
	// Settle 根据实际消耗额度进行结算，计算 delta = actualQuota - preConsumedQuota，
	// 同时调整资金来源（钱包/订阅）和令牌额度。
	Settle(actualQuota int) error

	// Refund 退还所有预扣费额度（资金来源 + 令牌），幂等安全。
	// 通过 gopool 异步执行。如果已经结算或退款则不做任何操作。
	Refund(c *gin.Context)

	// NeedsRefund 返回会话是否存在需要退还的预扣状态（未结算且未退款）。
	NeedsRefund() bool

	// SettledTokenQuota 返回令牌腿已结算到的额度基线，以及是否已经调整。
	// 资金腿失败而令牌腿已调整时，提交侧据此记录令牌轴实际收取额。
	SettledTokenQuota() (int, bool)

	// IsSettled 返回会话是否已经按实际用量结算。结算后再换渠道重放会让
	// 重放那次调用既不再预扣（会话已存在）也无法再结算（Settle 幂等早退），
	// 成功那次一分不扣而日志照记，因此控制器必须据此禁止重试。
	IsSettled() bool

	// SettledQuota 返回结算落定的实际额度。结算金额为 0 时整笔预扣已被
	// 退还，这次尝试没有产生费用，失败可以继续换渠道重放（重放会重新预扣）。
	SettledQuota() int

	// GetPreConsumedQuota 返回实际预扣的额度值（信任用户可能为 0）。
	GetPreConsumedQuota() int

	// Reserve 将预扣额度补到目标值；若目标值不高于当前预扣额度则不做任何事。
	Reserve(targetQuota int) error
}
