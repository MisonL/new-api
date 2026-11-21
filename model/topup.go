package model

import (
	"errors"
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

type TopUp struct {
	Id      int     `json:"id"`
	UserId  int     `json:"user_id" gorm:"index"`
	Amount  int64   `json:"amount"`
	Money   float64 `json:"money"`
	TradeNo string  `json:"trade_no" gorm:"unique;type:varchar(255)"`
	// ExternalOrderID 是支付网关自己生成的订单号（如 Waffo Pancake 的
	// checkout orderId）。回调只带外部单号，创建会话后必须把映射落库，
	// 否则回调查不到本地订单，已付款的充值永远不会入账。
	ExternalOrderID string `json:"external_order_id" gorm:"type:varchar(255);index"`
	PaymentMethod   string `json:"payment_method" gorm:"type:varchar(50)"`
	PaymentProvider string `json:"payment_provider" gorm:"type:varchar(50);default:''"`
	// RequestedQuota 是下单时承诺发放的额度（已按展示单位换算成 quota）。
	// TOKENS 模式下 Amount 到货币的换算是有损的（int64 美元），只靠
	// Amount × QuotaPerUnit 入账会把 750000 tokens 变成 500000；回调用这个
	// 精确值入账。0 表示该列上线前创建的历史订单，按 Amount 换算还原。
	// json 暴露给前端展示：TOKENS 模式下 Amount 是折算后的整数美元，展示会失真。
	RequestedQuota int64  `json:"requested_quota" gorm:"not null;default:0"`
	CreateTime     int64  `json:"create_time"`
	CompleteTime   int64  `json:"complete_time"`
	Status         string `json:"status"`
}

const (
	PaymentMethodStripe       = "stripe"
	PaymentMethodCreem        = "creem"
	PaymentMethodWaffo        = "waffo"
	PaymentMethodWaffoPancake = "waffo_pancake"
)

const (
	PaymentProviderEpay         = "epay"
	PaymentProviderStripe       = "stripe"
	PaymentProviderCreem        = "creem"
	PaymentProviderWaffo        = "waffo"
	PaymentProviderWaffoPancake = "waffo_pancake"
)

var (
	ErrPaymentMethodMismatch = errors.New("payment method mismatch")
	ErrTopUpNotFound         = errors.New("topup not found")
	ErrTopUpStatusInvalid    = errors.New("topup status invalid")
)

func (topUp *TopUp) Insert() error {
	var err error
	err = DB.Create(topUp).Error
	return err
}

func (topUp *TopUp) Update() error {
	var err error
	err = DB.Save(topUp).Error
	return err
}

func GetTopUpById(id int) *TopUp {
	var topUp *TopUp
	var err error
	err = DB.Where("id = ?", id).First(&topUp).Error
	if err != nil {
		return nil
	}
	return topUp
}

// UpdateTopUpExternalOrderID 只写外部单号这一列：会话创建时订单可能已被
// 并发回调改为 success，全字段 Save 会把它退回 pending。
func UpdateTopUpExternalOrderID(tradeNo string, externalOrderID string) error {
	return DB.Model(&TopUp{}).
		Where("trade_no = ?", tradeNo).
		Update("external_order_id", externalOrderID).Error
}

// GetTopUpByExternalOrderID 按支付网关 + 外部单号查本地订单。
func GetTopUpByExternalOrderID(provider string, externalOrderID string) *TopUp {
	if provider == "" || externalOrderID == "" {
		return nil
	}
	var topUp TopUp
	if err := DB.Where("payment_provider = ? AND external_order_id = ?", provider, externalOrderID).First(&topUp).Error; err != nil {
		return nil
	}
	return &topUp
}

func GetTopUpByTradeNo(tradeNo string) *TopUp {
	var topUp *TopUp
	var err error
	err = DB.Where("trade_no = ?", tradeNo).First(&topUp).Error
	if err != nil {
		return nil
	}
	return topUp
}

func UpdatePendingTopUpStatus(tradeNo string, expectedPaymentProvider string, targetStatus string) error {
	if tradeNo == "" {
		return errors.New("未提供支付单号")
	}

	refCol := "`trade_no`"
	if common.UsingPostgreSQL {
		refCol = `"trade_no"`
	}

	return DB.Transaction(func(tx *gorm.DB) error {
		topUp := &TopUp{}
		if err := forUpdate(tx).Where(refCol+" = ?", tradeNo).First(topUp).Error; err != nil {
			return ErrTopUpNotFound
		}
		if expectedPaymentProvider != "" && topUp.PaymentProvider != expectedPaymentProvider {
			return ErrPaymentMethodMismatch
		}
		if topUp.Status != common.TopUpStatusPending {
			return ErrTopUpStatusInvalid
		}

		topUp.Status = targetStatus
		return tx.Save(topUp).Error
	})
}

// UpdatePendingTopUpPaymentMethod 在订单仍为 pending 时更新实际支付方式。
//
// 不能用 TopUp.Update()：那是 DB.Save 全字段写入，会把调用方手上那份可能
// 已过期的快照（Status 仍是 pending）整体写回。多副本部署时另一个副本可能
// 刚把订单结算成 success，被这次 Save 覆盖回 pending 后，回调重放就会
// 再执行一次 quota + ?，形成重复入账。这里用带条件的单字段更新。
func UpdatePendingTopUpPaymentMethod(tradeNo string, expectedPaymentProvider string, paymentMethod string) error {
	if tradeNo == "" {
		return errors.New("未提供支付单号")
	}

	refCol := "`trade_no`"
	if common.UsingPostgreSQL {
		refCol = `"trade_no"`
	}

	query := DB.Model(&TopUp{}).
		Where(refCol+" = ?", tradeNo).
		Where("status = ?", common.TopUpStatusPending)
	if expectedPaymentProvider != "" {
		query = query.Where("payment_provider = ?", expectedPaymentProvider)
	}
	return query.Update("payment_method", paymentMethod).Error
}

// TopUpQuotaForDisplayAmount 把前端提交的充值数量（按系统展示单位：
// 货币数量或 token 数量）换算成入账额度。下单时必须把结果写进订单的
// RequestedQuota，回调入账只认这个精确值。
func TopUpQuotaForDisplayAmount(amount int64) int64 {
	if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeTokens {
		if amount <= 0 {
			return 0
		}
		return amount
	}
	return int64(decimal.NewFromInt(amount).Mul(decimal.NewFromFloat(common.QuotaPerUnit)).IntPart())
}

// topUpQuotaToCredit 返回订单应发放的额度。RequestedQuota 为 0 的是新增该列
// 之前创建的历史订单，只能按 Amount（货币数量）× QuotaPerUnit 还原。
func topUpQuotaToCredit(topUp *TopUp) int64 {
	if topUp == nil {
		return 0
	}
	if topUp.RequestedQuota > 0 {
		return topUp.RequestedQuota
	}
	return int64(decimal.NewFromInt(topUp.Amount).Mul(decimal.NewFromFloat(common.QuotaPerUnit)).IntPart())
}

// creditUserQuotaForTopUp 在充值事务内把额度加到目标用户行。目标行不存在
// （例如用户已自助删除，只剩软删除墓碑）时 Update影响0行且不返回错误：
// 必须显式失败让整个事务回滚，否则订单被标记为已支付成功、额度却没有
// 入账，支付平台也因为收到成功应答不再重试。用户已删除的已付款订单应由
// 人工核对处理，而不是静默吞掉。
func creditUserQuotaForTopUp(tx *gorm.DB, userId int, quotaToAdd int) error {
	result := tx.Model(&User{}).Where("id = ?", userId).
		Update("quota", gorm.Expr("quota + ?", quotaToAdd))
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return errors.New("充值目标用户不存在")
	}
	return nil
}

func Recharge(referenceId string, customerId string, callerIp string) (err error) {
	return RechargeWithPaidAmount(referenceId, customerId, callerIp, -1)
}

// RechargeWithPaidAmount 完成 Stripe 充值入账。paidAmount 是支付网关确认的
// 实收金额，负数表示调用方没有提供、按订单金额入账。
//
// 促销码会让实收低于订单金额：按订单金额入账等于零支付换全额额度，所以
// 实收更少时按实收换算。实收更多（例如上游多收）时不发放超过订单承诺的
// 额度，差额需要人工处理。
func RechargeWithPaidAmount(referenceId string, customerId string, callerIp string, paidAmount float64) (err error) {
	if referenceId == "" {
		return errors.New("未提供支付单号")
	}

	var quota float64
	var rebateQuota int
	var inviterId int
	var completed bool
	topUp := &TopUp{}

	refCol := "`trade_no`"
	if common.UsingPostgreSQL {
		refCol = `"trade_no"`
	}

	err = DB.Transaction(func(tx *gorm.DB) error {
		err := forUpdate(tx).Where(refCol+" = ?", referenceId).First(topUp).Error
		if err != nil {
			return errors.New("充值订单不存在")
		}

		if topUp.PaymentProvider != PaymentProviderStripe {
			return ErrPaymentMethodMismatch
		}

		if topUp.Status == common.TopUpStatusSuccess {
			// 幂等：Stripe 会对同一个事件重放（回调超时、手动重发）。此前这里
			// 返回错误，处理器据此回 500，Stripe 继续重试，形成无限重试循环。
			// 已入账的订单直接当作成功，不重复发放。
			return nil
		}
		if topUp.Status != common.TopUpStatusPending {
			return errors.New("充值订单状态错误")
		}

		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		err = tx.Save(topUp).Error
		if err != nil {
			return err
		}

		creditedMoney := topUp.Money
		if paidAmount >= 0 && paidAmount < creditedMoney {
			creditedMoney = paidAmount
		} else if paidAmount > creditedMoney {
			common.SysLog(fmt.Sprintf("stripe topup paid %.2f exceeds order amount %.2f, crediting the order amount: trade_no=%s", paidAmount, topUp.Money, topUp.TradeNo))
		}
		quota = creditedMoney * common.QuotaPerUnit
		stripeUpdate := tx.Model(&User{}).Where("id = ?", topUp.UserId).
			Updates(map[string]interface{}{"stripe_customer": customerId, "quota": gorm.Expr("quota + ?", quota)})
		if stripeUpdate.Error != nil {
			return stripeUpdate.Error
		}
		if stripeUpdate.RowsAffected == 0 {
			return errors.New("充值目标用户不存在")
		}

		creditedQuota := int(decimal.NewFromFloat(creditedMoney).Mul(decimal.NewFromFloat(common.QuotaPerUnit)).IntPart())
		inviterId, rebateQuota, err = RewardInviterForTopUpWithMeta(tx, topUp.UserId, creditedQuota, InvitationRewardMeta{
			Source:    topUp.PaymentMethod,
			SourceRef: topUp.TradeNo,
		})
		if err != nil {
			return err
		}

		completed = true

		return nil
	})

	if err != nil {
		common.SysError("topup failed: " + err.Error())
		return errors.New("充值失败，请稍后重试")
	}
	if !completed {
		// 幂等重放：订单早已入账，不能再写一条额度为0的「充值成功」记录。
		return nil
	}

	InvalidateUserQuotaAfterRecharge(topUp.UserId)
	RecordTopupLog(topUp.UserId, fmt.Sprintf("使用在线充值成功，充值金额: %v，支付金额：%d", logger.FormatQuota(int(quota)), topUp.Amount), callerIp, topUp.PaymentMethod, PaymentProviderStripe)
	if rebateQuota > 0 {
		RecordInviteTopUpRebateLog(inviterId, rebateQuota, topUp.UserId)
	}

	return nil
}

func RechargeEpay(tradeNo string, callerIp string) (err error) {
	if tradeNo == "" {
		return errors.New("未提供支付单号")
	}

	var quotaToAdd int
	var rebateQuota int
	var inviterId int
	var completed bool
	topUp := &TopUp{}

	refCol := "`trade_no`"
	if common.UsingPostgreSQL {
		refCol = `"trade_no"`
	}

	err = DB.Transaction(func(tx *gorm.DB) error {
		err := forUpdate(tx).Where(refCol+" = ?", tradeNo).First(topUp).Error
		if err != nil {
			return errors.New("充值订单不存在")
		}

		if topUp.PaymentProvider != "" && topUp.PaymentProvider != PaymentProviderEpay {
			return ErrPaymentMethodMismatch
		}

		if topUp.Status == common.TopUpStatusSuccess {
			return nil
		}

		if topUp.Status != common.TopUpStatusPending {
			return errors.New("充值订单状态错误")
		}

		quotaToAdd = int(topUpQuotaToCredit(topUp))
		if quotaToAdd <= 0 {
			return errors.New("无效的充值额度")
		}

		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		if err := tx.Save(topUp).Error; err != nil {
			return err
		}

		if err := creditUserQuotaForTopUp(tx, topUp.UserId, quotaToAdd); err != nil {
			return err
		}

		inviterId, rebateQuota, err = RewardInviterForTopUpWithMeta(tx, topUp.UserId, quotaToAdd, InvitationRewardMeta{
			Source:    topUp.PaymentMethod,
			SourceRef: topUp.TradeNo,
		})
		if err != nil {
			return err
		}

		completed = true
		return nil
	})

	if err != nil {
		common.SysError("epay topup failed: " + err.Error())
		return errors.New("充值失败，请稍后重试")
	}

	if completed {
		InvalidateUserQuotaAfterRecharge(topUp.UserId)
		RecordTopupLog(topUp.UserId, fmt.Sprintf("使用在线充值成功，充值金额: %v，支付金额：%f", logger.LogQuota(quotaToAdd), topUp.Money), callerIp, topUp.PaymentMethod, PaymentProviderEpay)
		if rebateQuota > 0 {
			RecordInviteTopUpRebateLog(inviterId, rebateQuota, topUp.UserId)
		}
	}
	return nil
}

// topUpQueryWindowSeconds 限制充值记录查询的时间窗口（秒）。
const topUpQueryWindowSeconds int64 = 30 * 24 * 60 * 60

// topUpQueryCutoff 返回允许查询的最早 create_time（秒级 Unix 时间戳）。
func topUpQueryCutoff() int64 {
	return common.GetTimestamp() - topUpQueryWindowSeconds
}

func GetUserTopUps(userId int, pageInfo *common.PageInfo) (topups []*TopUp, total int64, err error) {
	// Start transaction
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	cutoff := topUpQueryCutoff()

	// Get total count within transaction
	err = tx.Model(&TopUp{}).Where("user_id = ? AND create_time >= ?", userId, cutoff).Count(&total).Error
	if err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	// Get paginated topups within same transaction
	err = tx.Where("user_id = ? AND create_time >= ?", userId, cutoff).Order("id desc").Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).Find(&topups).Error
	if err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	// Commit transaction
	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}

	return topups, total, nil
}

// GetAllTopUps 获取全平台的充值记录（管理员使用，不限制时间窗口）
func GetAllTopUps(pageInfo *common.PageInfo) (topups []*TopUp, total int64, err error) {
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	if err = tx.Model(&TopUp{}).Count(&total).Error; err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	if err = tx.Order("id desc").Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).Find(&topups).Error; err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}

	return topups, total, nil
}

// searchTopUpCountHardLimit 搜索充值记录时 COUNT 的安全上限，
// 防止对超大表执行无界 COUNT 触发 DoS。
const searchTopUpCountHardLimit = 10000

// SearchUserTopUps 按订单号搜索某用户的充值记录
func SearchUserTopUps(userId int, keyword string, pageInfo *common.PageInfo) (topups []*TopUp, total int64, err error) {
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	query := tx.Model(&TopUp{}).Where("user_id = ? AND create_time >= ?", userId, topUpQueryCutoff())
	if keyword != "" {
		pattern, perr := sanitizeLikePattern(keyword)
		if perr != nil {
			tx.Rollback()
			return nil, 0, perr
		}
		query = query.Where("trade_no LIKE ? ESCAPE '!'", pattern)
	}

	if err = query.Limit(searchTopUpCountHardLimit).Count(&total).Error; err != nil {
		tx.Rollback()
		common.SysError("failed to count search topups: " + err.Error())
		return nil, 0, errors.New("搜索充值记录失败")
	}

	if err = query.Order("id desc").Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).Find(&topups).Error; err != nil {
		tx.Rollback()
		common.SysError("failed to search topups: " + err.Error())
		return nil, 0, errors.New("搜索充值记录失败")
	}

	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}
	return topups, total, nil
}

// SearchAllTopUps 按订单号搜索全平台充值记录（管理员使用，不限制时间窗口）
func SearchAllTopUps(keyword string, pageInfo *common.PageInfo) (topups []*TopUp, total int64, err error) {
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	query := tx.Model(&TopUp{})
	if keyword != "" {
		pattern, perr := sanitizeLikePattern(keyword)
		if perr != nil {
			tx.Rollback()
			return nil, 0, perr
		}
		query = query.Where("trade_no LIKE ? ESCAPE '!'", pattern)
	}

	if err = query.Limit(searchTopUpCountHardLimit).Count(&total).Error; err != nil {
		tx.Rollback()
		common.SysError("failed to count search topups: " + err.Error())
		return nil, 0, errors.New("搜索充值记录失败")
	}

	if err = query.Order("id desc").Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).Find(&topups).Error; err != nil {
		tx.Rollback()
		common.SysError("failed to search topups: " + err.Error())
		return nil, 0, errors.New("搜索充值记录失败")
	}

	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}
	return topups, total, nil
}

// ManualCompleteTopUp 管理员手动完成订单并给用户充值
func ManualCompleteTopUp(tradeNo string, callerIp string) error {
	if tradeNo == "" {
		return errors.New("未提供订单号")
	}

	refCol := "`trade_no`"
	if common.UsingPostgreSQL {
		refCol = `"trade_no"`
	}

	var userId int
	var quotaToAdd int
	var rebateQuota int
	var inviterId int
	var payMoney float64
	var paymentMethod string
	var completed bool

	err := DB.Transaction(func(tx *gorm.DB) error {
		topUp := &TopUp{}
		// 行级锁，避免并发补单
		if err := forUpdate(tx).Where(refCol+" = ?", tradeNo).First(topUp).Error; err != nil {
			return errors.New("充值订单不存在")
		}

		// 幂等处理：已成功直接返回
		if topUp.Status == common.TopUpStatusSuccess {
			return nil
		}

		if topUp.Status != common.TopUpStatusPending {
			return errors.New("订单状态不是待支付，无法补单")
		}

		// 计算应充值额度：
		// - Stripe 订单：Money 代表经分组倍率换算后的美元数量，直接 * QuotaPerUnit
		// - 其他订单（如易支付）：Amount 为美元数量，* QuotaPerUnit
		if topUp.PaymentProvider == PaymentProviderStripe {
			dQuotaPerUnit := decimal.NewFromFloat(common.QuotaPerUnit)
			quotaToAdd = int(decimal.NewFromFloat(topUp.Money).Mul(dQuotaPerUnit).IntPart())
		} else {
			quotaToAdd = int(topUpQuotaToCredit(topUp))
		}
		if quotaToAdd <= 0 {
			return errors.New("无效的充值额度")
		}

		// 标记完成
		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		if err := tx.Save(topUp).Error; err != nil {
			return err
		}

		// 增加用户额度（立即写库，保持一致性）
		if err := creditUserQuotaForTopUp(tx, topUp.UserId, quotaToAdd); err != nil {
			return err
		}

		appliedInviterId, appliedRebateQuota, rebateErr := RewardInviterForTopUpWithMeta(tx, topUp.UserId, quotaToAdd, InvitationRewardMeta{
			Source:    "admin",
			SourceRef: topUp.TradeNo,
		})
		if rebateErr != nil {
			return rebateErr
		}
		inviterId = appliedInviterId
		rebateQuota = appliedRebateQuota

		userId = topUp.UserId
		payMoney = topUp.Money
		paymentMethod = topUp.PaymentMethod
		completed = true
		return nil
	})

	if err != nil {
		return err
	}

	// 事务外记录日志，避免阻塞
	if completed {
		InvalidateUserQuotaAfterRecharge(userId)
		RecordTopupLog(userId, fmt.Sprintf("管理员补单成功，充值金额: %v，支付金额：%f", logger.FormatQuota(quotaToAdd), payMoney), callerIp, paymentMethod, "admin")
		if rebateQuota > 0 {
			RecordInviteTopUpRebateLog(inviterId, rebateQuota, userId)
		}
	}
	return nil
}
func RechargeCreem(referenceId string, customerEmail string, customerName string, callerIp string) (err error) {
	if referenceId == "" {
		return errors.New("未提供支付单号")
	}

	var quota int64
	var rebateQuota int
	var inviterId int
	var completed bool
	topUp := &TopUp{}

	refCol := "`trade_no`"
	if common.UsingPostgreSQL {
		refCol = `"trade_no"`
	}

	err = DB.Transaction(func(tx *gorm.DB) error {
		err := forUpdate(tx).Where(refCol+" = ?", referenceId).First(topUp).Error
		if err != nil {
			return errors.New("充值订单不存在")
		}

		if topUp.PaymentProvider != PaymentProviderCreem {
			return ErrPaymentMethodMismatch
		}

		if topUp.Status == common.TopUpStatusSuccess {
			// 幂等：Creem 会重投同一个事件（超时、手动重发）。此前返回错误让
			// 处理器回 500，网关继续重试，形成无限重试与错误日志刷屏。
			return nil
		}
		if topUp.Status != common.TopUpStatusPending {
			return errors.New("充值订单状态错误")
		}

		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		err = tx.Save(topUp).Error
		if err != nil {
			return err
		}

		// Creem 直接使用 Amount 作为充值额度（整数）
		quota = topUp.Amount

		// 构建更新字段，优先使用邮箱，如果邮箱为空则使用用户名
		updateFields := map[string]interface{}{}

		// 如果有客户邮箱，尝试更新用户邮箱（仅当用户邮箱为空时）
		if customerEmail != "" {
			// 先检查用户当前邮箱是否为空
			var user User
			err = tx.Where("id = ?", topUp.UserId).First(&user).Error
			if err != nil {
				return err
			}

			// 如果用户邮箱为空，则更新为支付时使用的邮箱
			if user.Email == "" {
				updateFields["email"] = customerEmail
			}
		}

		if len(updateFields) > 0 {
			result := tx.Model(&User{}).Where("id = ?", topUp.UserId).Updates(updateFields)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 0 {
				return errors.New("充值目标用户不存在")
			}
		}
		if err := creditUserQuotaForTopUp(tx, topUp.UserId, int(quota)); err != nil {
			return err
		}

		inviterId, rebateQuota, err = RewardInviterForTopUpWithMeta(tx, topUp.UserId, int(quota), InvitationRewardMeta{
			Source:    topUp.PaymentMethod,
			SourceRef: topUp.TradeNo,
		})
		if err != nil {
			return err
		}

		completed = true

		return nil
	})

	if err != nil {
		common.SysError("creem topup failed: " + err.Error())
		return errors.New("充值失败，请稍后重试")
	}
	if !completed {
		//Creem 会重投同一事件；幂等重放不能再写额度为0的成功记录。
		return nil
	}

	InvalidateUserQuotaAfterRecharge(topUp.UserId)
	RecordTopupLog(topUp.UserId, fmt.Sprintf("使用Creem充值成功，充值额度: %v，支付金额：%.2f", quota, topUp.Money), callerIp, topUp.PaymentMethod, PaymentProviderCreem)
	if rebateQuota > 0 {
		RecordInviteTopUpRebateLog(inviterId, rebateQuota, topUp.UserId)
	}

	return nil
}

func RechargeWaffo(tradeNo string, callerIp string) (err error) {
	if tradeNo == "" {
		return errors.New("未提供支付单号")
	}

	var quotaToAdd int
	var rebateQuota int
	var inviterId int
	topUp := &TopUp{}

	refCol := "`trade_no`"
	if common.UsingPostgreSQL {
		refCol = `"trade_no"`
	}

	err = DB.Transaction(func(tx *gorm.DB) error {
		err := forUpdate(tx).Where(refCol+" = ?", tradeNo).First(topUp).Error
		if err != nil {
			return errors.New("充值订单不存在")
		}

		if topUp.PaymentProvider != PaymentProviderWaffo {
			return ErrPaymentMethodMismatch
		}

		if topUp.Status == common.TopUpStatusSuccess {
			return nil // 幂等：已成功直接返回
		}

		if topUp.Status != common.TopUpStatusPending {
			return errors.New("充值订单状态错误")
		}

		quotaToAdd = int(topUpQuotaToCredit(topUp))
		if quotaToAdd <= 0 {
			return errors.New("无效的充值额度")
		}

		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		if err := tx.Save(topUp).Error; err != nil {
			return err
		}

		if err := creditUserQuotaForTopUp(tx, topUp.UserId, quotaToAdd); err != nil {
			return err
		}

		inviterId, rebateQuota, err = RewardInviterForTopUpWithMeta(tx, topUp.UserId, quotaToAdd, InvitationRewardMeta{
			Source:    topUp.PaymentMethod,
			SourceRef: topUp.TradeNo,
		})
		if err != nil {
			return err
		}

		return nil
	})

	if err != nil {
		common.SysError("waffo topup failed: " + err.Error())
		return errors.New("充值失败，请稍后重试")
	}

	if quotaToAdd > 0 {
		InvalidateUserQuotaAfterRecharge(topUp.UserId)
		RecordTopupLog(topUp.UserId, fmt.Sprintf("Waffo充值成功，充值额度: %v，支付金额: %.2f", logger.FormatQuota(quotaToAdd), topUp.Money), callerIp, topUp.PaymentMethod, PaymentProviderWaffo)
		if rebateQuota > 0 {
			RecordInviteTopUpRebateLog(inviterId, rebateQuota, topUp.UserId)
		}
	}

	return nil
}

func RechargeWaffoPancake(tradeNo string) (err error) {
	if tradeNo == "" {
		return errors.New("未提供支付单号")
	}

	var quotaToAdd int
	var rebateQuota int
	var inviterId int
	topUp := &TopUp{}

	refCol := "`trade_no`"
	if common.UsingPostgreSQL {
		refCol = `"trade_no"`
	}

	err = DB.Transaction(func(tx *gorm.DB) error {
		err := forUpdate(tx).Where(refCol+" = ?", tradeNo).First(topUp).Error
		if err != nil {
			return errors.New("充值订单不存在")
		}

		if topUp.PaymentProvider != PaymentProviderWaffoPancake {
			return ErrPaymentMethodMismatch
		}

		if topUp.Status == common.TopUpStatusSuccess {
			return nil
		}

		if topUp.Status != common.TopUpStatusPending {
			return errors.New("充值订单状态错误")
		}

		quotaToAdd = int(topUpQuotaToCredit(topUp))
		if quotaToAdd <= 0 {
			return errors.New("无效的充值额度")
		}

		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		if err := tx.Save(topUp).Error; err != nil {
			return err
		}

		if err := creditUserQuotaForTopUp(tx, topUp.UserId, quotaToAdd); err != nil {
			return err
		}

		inviterId, rebateQuota, err = RewardInviterForTopUpWithMeta(tx, topUp.UserId, quotaToAdd, InvitationRewardMeta{
			Source:    topUp.PaymentMethod,
			SourceRef: topUp.TradeNo,
		})
		if err != nil {
			return err
		}

		return nil
	})

	if err != nil {
		common.SysError("waffo pancake topup failed: " + err.Error())
		return errors.New("充值失败，请稍后重试")
	}

	if quotaToAdd > 0 {
		InvalidateUserQuotaAfterRecharge(topUp.UserId)
		RecordLog(topUp.UserId, LogTypeTopup, fmt.Sprintf("Waffo Pancake充值成功，充值额度: %v，支付金额: %.2f", logger.FormatQuota(quotaToAdd), topUp.Money))
		if rebateQuota > 0 {
			RecordInviteTopUpRebateLog(inviterId, rebateQuota, topUp.UserId)
		}
	}

	return nil
}
