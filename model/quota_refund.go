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

// ClaimBillingComponentOnce 以 (scope, refId, component) 幂等登记一个「已处理」
// 标记，返回本次是否首次登记。用于金额之外、但仍须恰好一次的副作用（例如
// 任务结算的用量统计）：与资金/令牌增量共用同一张去重记录表，lost-ack 重试
// 不会重复执行。标记与副作用不在同一事务，崩溃窗口内可能丢一次副作用——这与
// 现状同级；但不再出现「资金幂等跳过导致统计永远缺失」的确定性路径。
func ClaimBillingComponentOnce(scope, refId, component string) (bool, error) {
	var won bool
	err := DB.Transaction(func(tx *gorm.DB) error {
		ok, err := insertRefundRecordOnce(tx, newRefundRecord(scope, refId, component+":claim", 0))
		if err != nil {
			return err
		}
		won = ok
		return nil
	})
	return won, err
}

// 记录保留期按 scope 区分。请求级记录（预留账本、冲刷去重）只活在一个请求
// 或分钟级重试窗口内，几天即死；任务级记录服务于「回退终态、稍后重试」的
// 退款/结算去重，重试可能被停机无限期推迟（进程停 7 天，恢复首轮轮询就要
// 用它判重），必须保留更久，否则重试会把已提交的资金腿再退一次。
const (
	quotaRefundRecordRequestRetention = 7 * 24 * time.Hour
	quotaRefundRecordTaskRetention    = 180 * 24 * time.Hour
)

// CleanupQuotaRefundRecords 按 scope 删除超过保留期的额度去重/预留记录。
// 调用方负责节流。
func CleanupQuotaRefundRecords(now time.Time) (int64, error) {
	var total int64
	requestCutoff := now.Add(-quotaRefundRecordRequestRetention).Unix()
	result := DB.Where("scope <> ? AND created_at < ?", "task", requestCutoff).Delete(&QuotaRefundRecord{})
	if result.Error != nil {
		return 0, result.Error
	}
	total += result.RowsAffected
	taskCutoff := now.Add(-quotaRefundRecordTaskRetention).Unix()
	result = DB.Where("scope = ? AND created_at < ?", "task", taskCutoff).Delete(&QuotaRefundRecord{})
	if result.Error != nil {
		return total, result.Error
	}
	return total + result.RowsAffected, nil
}

// ClaimBillingComponentOnceWithTx 与 ClaimBillingComponentOnce 相同，但把
// 调用方的附加写入放进同一事务：标记与副作用同生共死，失败可整体重试，
// 不会出现「标记已提交、副作用未落」的窗口。
func ClaimBillingComponentOnceWithTx(scope, refId, component string, apply func(tx *gorm.DB) error) (bool, error) {
	var won bool
	err := DB.Transaction(func(tx *gorm.DB) error {
		ok, err := insertRefundRecordOnce(tx, newRefundRecord(scope, refId, component+":claim", 0))
		if err != nil {
			return err
		}
		won = ok
		if !ok || apply == nil {
			return nil
		}
		return apply(tx)
	})
	return won, err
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

// ---------------------------------------------------------------------------
// 预留状态行
// ---------------------------------------------------------------------------

// 预留账本按「腿」保存净额：每个计费尝试的每条腿只有一行状态，quota 列
// 保存当前已预留的净额（绝对值，不是流水累加）。状态行与额度变更在同一
// 事务内提交，因此：
//   - lost-ack 重试读到目标值，差额为 0，不会重复扣；
//   - 回滚把状态写回旧值，之后重试同一目标又能重新落账；
//   - 退款把状态归零，重试退款同样是差额 0。
//
// 早期实现用「reserve:<target> / reserve-rollback:<target>」这类一次性
// 去重记录累加净额，无法表达「同一目标先回滚再重试」，且回滚记录本身
// 第二次出现时会被去重吞掉。状态行是净额而不是流水，两个问题一并消失。
const (
	// ReserveLegWallet 表示用户钱包腿。
	ReserveLegWallet = "wallet"
	// ReserveLegSubscription 表示订阅腿。
	ReserveLegSubscription = "sub"
	// ReserveLegToken 表示令牌腿。
	ReserveLegToken = "token"

	reserveStateComponentPrefix = "reserve-state:"
)

func reserveStateComponent(leg string) string {
	return reserveStateComponentPrefix + leg
}

// readReserveStateForUpdate 读取某条腿的预留净额；没有状态行表示 0。
//
// 并发安全的前提是「行一定存在才能加锁」：SELECT ... FOR UPDATE 查不到行
// 时在 PostgreSQL 上不持有任何锁，两个事务会同时读到 0，各自按差额扣款后
// upsert 互相覆盖，钱扣两次而状态行只记一次。因此这里先插入 quota=0 的
// 初始化行（主键冲突即互斥，输的一方等待赢的一方提交），再加锁读——此后
// 行必然存在，行锁串行化同一条腿的并发推进。SQLite 无行锁，由事务写锁
// 与部署约定（同一 SQLite 库单进程）保证。
func readReserveStateForUpdate(tx *gorm.DB, scope, refId, leg string) (int64, error) {
	seed := &QuotaRefundRecord{
		Scope:        scope,
		RefId:        refId,
		Component:    reserveStateComponent(leg),
		AttemptToken: common.GetUUID(),
		Quota:        0,
		CreatedAt:    time.Now().Unix(),
	}
	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(seed).Error; err != nil {
		return 0, err
	}
	var rec QuotaRefundRecord
	if err := forUpdate(tx).
		Where("scope = ? AND ref_id = ? AND component = ?", scope, refId, reserveStateComponent(leg)).
		First(&rec).Error; err != nil {
		return 0, err
	}
	return int64(rec.Quota), nil
}

// writeReserveState 把某条腿的预留净额写成 absolute。upsert 依赖三库都
// 支持的 ON CONFLICT / ON DUPLICATE KEY 语义；与额度变更同事务提交。
func writeReserveState(tx *gorm.DB, scope, refId, leg string, absolute int64) error {
	rec := &QuotaRefundRecord{
		Scope:        scope,
		RefId:        refId,
		Component:    reserveStateComponent(leg),
		AttemptToken: common.GetUUID(),
		Quota:        int(absolute),
		CreatedAt:    time.Now().Unix(),
	}
	return tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "scope"}, {Name: "ref_id"}, {Name: "component"}},
		DoUpdates: clause.AssignmentColumns([]string{"quota", "attempt_token", "created_at"}),
	}).Create(rec).Error
}

// ReserveLegNet 返回某条腿当前已预留的净额（只读，不加锁）。结算与退款
// 用它判断资金实际占用的额度，避免按可能落后的会话字段重复收退。
func ReserveLegNet(scope, refId, leg string) (int64, error) {
	var rec QuotaRefundRecord
	err := DB.Where("scope = ? AND ref_id = ? AND component = ?", scope, refId, reserveStateComponent(leg)).
		First(&rec).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return 0, nil
		}
		return 0, err
	}
	return int64(rec.Quota), nil
}

// ApplyReserveWalletToTarget 在单个事务内把钱包腿的预留净额推进到 target，
// 并对用户额度施加差额。previous 是推进前的净额，调用方在后续步骤失败时
// 用它回滚。target < previous 表示退还。
func ApplyReserveWalletToTarget(scope, refId string, userId int, target int64) (previous int64, gap int64, err error) {
	// 批量更新器尚未落库的增量必须计入可用额度：quota 列可能还没反映最近的
	// 扣减（待落库增量为负时），只看 DB 会让预留守卫放行一个实际会透支的预留。
	pendingQuota := int64(pendingUserQuotaDelta(userId))
	err = DB.Transaction(func(tx *gorm.DB) error {
		current, err := readReserveStateForUpdate(tx, scope, refId, ReserveLegWallet)
		if err != nil {
			return err
		}
		previous = current
		gap = target - current
		if gap == 0 {
			return nil
		}
		if gap > 0 {
			requiredQuota := gap - pendingQuota
			if requiredQuota < 0 {
				requiredQuota = 0
			}
			result := tx.Model(&User{}).Where("id = ? AND quota >= ?", userId, requiredQuota).
				Update("quota", gorm.Expr("quota - ?", gap))
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 0 {
				// 区分「余额不足」与「用户行已不存在」：前者是可预期的拒绝，
				// 后者是数据异常，不能被当成额度不足静默吞掉。
				var count int64
				if err := tx.Model(&User{}).Where("id = ?", userId).Count(&count).Error; err != nil {
					return err
				}
				if count == 0 {
					return errors.New("quota adjustment target user row no longer exists")
				}
				return ErrUserQuotaInsufficient
			}
		} else {
			result := tx.Model(&User{}).Where("id = ?", userId).
				Update("quota", gorm.Expr("quota - ?", gap))
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 0 {
				return errors.New("quota adjustment target user row no longer exists")
			}
		}
		return writeReserveState(tx, scope, refId, ReserveLegWallet, target)
	})
	if err != nil {
		return previous, 0, err
	}
	if gap != 0 {
		cacheAdjustUserQuotaAsync(userId, int(-gap))
	}
	return previous, gap, nil
}

// ApplyReserveSubscriptionToTarget 在单个事务内把订阅腿的预留净额推进到
// target。正向差额按订阅用量落账；负向差额走跨周期守卫：周期已重置时
// 旧周期的预留已被抹掉，不能再冲减新周期用量，状态行归零表示这笔预留
// 在本周期不存在。
func ApplyReserveSubscriptionToTarget(scope, refId, requestId string, userSubscriptionId int, target int64) (previous int64, gap int64, err error) {
	if userSubscriptionId <= 0 {
		return 0, 0, errors.New("invalid userSubscriptionId")
	}
	preConsume, hasRecord, err := preConsumeRecordPeriod(requestId, userSubscriptionId)
	if err != nil {
		return 0, 0, err
	}
	err = DB.Transaction(func(tx *gorm.DB) error {
		current, err := readReserveStateForUpdate(tx, scope, refId, ReserveLegSubscription)
		if err != nil {
			return err
		}
		previous = current
		gap = target - current
		if gap == 0 {
			return nil
		}
		if gap < 0 && hasRecord {
			// 与 applyUserSubscriptionDeltaForRequest 相同的加锁顺序：周期
			// 归属必须在行锁之后判定。
			lockedReset, lockedSeq, err := lockSubscriptionResetState(tx, userSubscriptionId)
			if err != nil {
				return err
			}
			if subscriptionResetAfterPreConsume(preConsume.ResetSeq, preConsume.CreatedAt, lockedSeq, lockedReset) {
				return writeReserveState(tx, scope, refId, ReserveLegSubscription, 0)
			}
		}
		if err := applyUserSubscriptionDeltaTx(tx, userSubscriptionId, gap, false); err != nil {
			return err
		}
		return writeReserveState(tx, scope, refId, ReserveLegSubscription, target)
	})
	if err != nil {
		return previous, 0, err
	}
	return previous, gap, nil
}

// ApplyReserveTokenToTarget 在单个事务内把令牌腿的预留净额推进到 target。
// guarded 为 true 时正向差额带 remain_quota 守卫（有限额令牌的准入检查）。
func ApplyReserveTokenToTarget(scope, refId string, tokenId int, tokenKey string, target int64, guarded bool) (previous int64, gap int64, err error) {
	err = DB.Transaction(func(tx *gorm.DB) error {
		current, err := readReserveStateForUpdate(tx, scope, refId, ReserveLegToken)
		if err != nil {
			return err
		}
		previous = current
		gap = target - current
		if gap == 0 {
			return nil
		}
		query := tx.Model(&Token{}).Where("id = ?", tokenId)
		if gap > 0 && guarded {
			query = query.Where("remain_quota >= ?", gap)
		}
		result := query.Updates(map[string]interface{}{
			"remain_quota":  gorm.Expr("remain_quota - ?", gap),
			"used_quota":    gorm.Expr("used_quota + ?", gap),
			"accessed_time": common.GetTimestamp(),
		})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			if gap > 0 && guarded {
				var count int64
				if err := tx.Model(&Token{}).Where("id = ?", tokenId).Count(&count).Error; err != nil {
					return err
				}
				if count == 0 {
					return errors.New("quota adjustment target token row no longer exists")
				}
				return ErrTokenQuotaInsufficient
			}
			return errors.New("quota adjustment target token row no longer exists")
		}
		return writeReserveState(tx, scope, refId, ReserveLegToken, target)
	})
	if err != nil {
		return previous, 0, err
	}
	if gap != 0 {
		cacheAdjustTokenQuotaAsync(tokenKey, -gap)
	}
	return previous, gap, nil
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
