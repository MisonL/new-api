package model

import (
	"errors"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// QuotaRefundRecord 记录一笔已经提交的额度退款，按「业务范围 + 资源 +
// 组成」去重，与额度累加在同一个事务里写入。
//
// 退款链路在写库失败时会回退任务终态并重试（lost-ack：语句已在服务端
// 提交、客户端只收到错误）。没有去重时重试会把同一笔预扣退第二次；有
// 记录后重试只补做未完成的组成部分（例如钱包已退、令牌未退）。
type QuotaRefundRecord struct {
	Scope        string `json:"scope" gorm:"primaryKey;size:32"`
	RefId        string `json:"ref_id" gorm:"primaryKey;size:128"`
	Component    string `json:"component" gorm:"primaryKey;size:128"`
	AttemptToken string `json:"attempt_token" gorm:"size:64"`
	Quota        int    `json:"quota"`
	CreatedAt    int64  `json:"created_at" gorm:"bigint;index:idx_qrr_created_at"`
}

// insertRefundRecordOnce 尝试写入本次退款的去重记录，返回本次调用是否赢得
// 写入权。判定不依赖 RowsAffected：MySQL 的 ON DUPLICATE KEY UPDATE 在
// CLIENT_FOUND_ROWS 下把「未变化的重复行」报成 1 行影响，用影响行数判断
// 会静默失效。这里改为回读 AttemptToken，只有读到本次写入的随机值才算赢。
func insertRefundRecordOnce(tx *gorm.DB, rec *QuotaRefundRecord) (bool, error) {
	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(rec).Error; err != nil {
		return false, err
	}
	var storedToken string
	if err := tx.Model(&QuotaRefundRecord{}).
		Where("scope = ? AND ref_id = ? AND component = ?", rec.Scope, rec.RefId, rec.Component).
		Pluck("attempt_token", &storedToken).Error; err != nil {
		return false, err
	}
	return storedToken == rec.AttemptToken, nil
}

func newRefundRecord(scope, refId, component string, quota int) *QuotaRefundRecord {
	return &QuotaRefundRecord{
		Scope:        scope,
		RefId:        refId,
		Component:    component,
		AttemptToken: common.GetUUID(),
		Quota:        quota,
		CreatedAt:    time.Now().Unix(),
	}
}

// RefundUserQuotaOnce 幂等地给用户钱包退还额度。applied 表示本次调用是否
// 真正完成了累加；applied=false 且 err=nil 表示这笔退款此前已经提交过。
func RefundUserQuotaOnce(scope, refId string, userId int, quota int) (applied bool, err error) {
	return ApplyUserQuotaDeltaOnce(scope, refId, "refund", userId, -quota)
}

// ApplyUserQuotaDeltaOnce 幂等地把一笔额度增量应用到用户钱包：delta > 0
// 表示扣费，delta < 0 表示退还。增量与去重记录在同一事务提交，lost-ack
// 后的重试只应用一次。
func ApplyUserQuotaDeltaOnce(scope, refId, component string, userId int, delta int) (applied bool, err error) {
	if delta == 0 {
		return false, nil
	}
	err = DB.Transaction(func(tx *gorm.DB) error {
		won, err := insertRefundRecordOnce(tx, newRefundRecord(scope, refId, component+":wallet", delta))
		if err != nil {
			return err
		}
		if !won {
			return nil
		}
		expr := "quota + ?"
		amount := -delta
		if delta > 0 {
			expr = "quota - ?"
			amount = delta
		}
		result := tx.Model(&User{}).Where("id = ?", userId).
			Update("quota", gorm.Expr(expr, amount))
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			// 目标行已不存在（并发硬删）：额度没有落点，回滚去重记录，
			// 让调用方按失败处理并受重试上限约束，而不是把「没有动到钱」
			// 记成已完成。
			return errors.New("quota adjustment target user row no longer exists")
		}
		applied = true
		return nil
	})
	if err != nil {
		return false, err
	}
	if applied {
		cacheAdjustUserQuotaAsync(userId, -delta)
	}
	return applied, nil
}

// ApplyTokenQuotaDeltaGuardedOnce 是 ApplyTokenQuotaDeltaOnce 的带守卫版本：
// delta > 0 时只有 remain_quota 足额时语句才生效，否则返回
// ErrTokenQuotaInsufficient，事务回滚（去重记录也不落库），调用方可按失败
// 处理。Reserve 的令牌预扣既需要准入守卫，又需要 lost-ack 重试幂等。
func ApplyTokenQuotaDeltaGuardedOnce(scope, refId, component string, tokenId int, tokenKey string, delta int) (applied bool, err error) {
	if delta == 0 {
		return false, nil
	}
	err = DB.Transaction(func(tx *gorm.DB) error {
		won, err := insertRefundRecordOnce(tx, newRefundRecord(scope, refId, component+":token", delta))
		if err != nil {
			return err
		}
		if !won {
			return nil
		}
		query := tx.Model(&Token{}).Where("id = ?", tokenId)
		if delta > 0 {
			query = query.Where("remain_quota >= ?", delta)
		}
		result := query.Updates(map[string]interface{}{
			"remain_quota":  gorm.Expr("remain_quota - ?", delta),
			"used_quota":    gorm.Expr("used_quota + ?", delta),
			"accessed_time": common.GetTimestamp(),
		})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			if delta > 0 {
				return ErrTokenQuotaInsufficient
			}
			return errors.New("quota adjustment target token row no longer exists")
		}
		applied = true
		return nil
	})
	if err != nil {
		return false, err
	}
	if applied {
		cacheAdjustTokenQuotaAsync(tokenKey, int64(-delta))
	}
	return applied, nil
}

// reserveAppliedTotal 汇总某个计费尝试在去重账本里已提交的预留净额。
// 预留（reserve:…）与回滚（reserve-rollback:…）计入同一净额；补充缺额
// （reserve-fill:…）同样计入，因为它把落后的那一条腿拉平到目标净额。
func reserveAppliedTotal(scope, refId, suffix string) (int64, error) {
	var total int64
	err := DB.Model(&QuotaRefundRecord{}).
		Where("scope = ? AND ref_id = ? AND component LIKE ?", scope, refId, "reserve%"+suffix).
		Select("COALESCE(SUM(quota), 0)").
		Scan(&total).Error
	return total, err
}

// SubscriptionReserveAppliedTotal 返回该计费尝试已提交的订阅侧预留净额。
func SubscriptionReserveAppliedTotal(scope, refId string) (int64, error) {
	return reserveAppliedTotal(scope, refId, ":sub")
}

// TokenReserveAppliedTotal 返回该计费尝试已提交的令牌侧预留净额。
func TokenReserveAppliedTotal(scope, refId string) (int64, error) {
	return reserveAppliedTotal(scope, refId, ":token")
}

// RefundTokenQuotaOnce 幂等地给令牌退还额度（remain_quota 增加、
// used_quota 减少），与 IncreaseTokenQuota 的列语义一致。
func RefundTokenQuotaOnce(scope, refId string, tokenId int, tokenKey string, quota int) (applied bool, err error) {
	return ApplyTokenQuotaDeltaOnce(scope, refId, "refund", tokenId, tokenKey, -quota)
}

// ApplyTokenQuotaDeltaOnce 幂等地把一笔额度增量应用到令牌：delta > 0 表示
// 扣费（remain_quota 减、used_quota 增），delta < 0 表示退还。
func ApplyTokenQuotaDeltaOnce(scope, refId, component string, tokenId int, tokenKey string, delta int) (applied bool, err error) {
	if delta == 0 {
		return false, nil
	}
	err = DB.Transaction(func(tx *gorm.DB) error {
		won, err := insertRefundRecordOnce(tx, newRefundRecord(scope, refId, component+":token", delta))
		if err != nil {
			return err
		}
		if !won {
			return nil
		}
		result := tx.Model(&Token{}).Where("id = ?", tokenId).Updates(
			map[string]interface{}{
				"remain_quota":  gorm.Expr("remain_quota - ?", delta),
				"used_quota":    gorm.Expr("used_quota + ?", delta),
				"accessed_time": common.GetTimestamp(),
			},
		)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return errors.New("quota adjustment target token row no longer exists")
		}
		applied = true
		return nil
	})
	if err != nil {
		return false, err
	}
	if applied {
		cacheAdjustTokenQuotaAsync(tokenKey, int64(-delta))
	}
	return applied, nil
}
