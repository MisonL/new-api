package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func int64Ptr(v int64) *int64 { return &v }

// 周期序号（reset_seq）用于替代秒级时间戳判断预扣记录属于哪个周期。
// 同一秒内「预扣先、重置后」与「重置先、预扣后」在 last_reset_time 上
// 无法区分：两者都会出现 last_reset_time == record.created_at。序号由
// 重置事务在行锁内自增，预扣记录冻结当时的序号，二者的相对大小给出
// 确定的先后。

// 预扣先、重置后（同一秒）：退款不得冲掉新周期用量。
// 时间戳判定在这里得到 false（相等不算跨周期），只有序号能识别。
func TestRefundSubscriptionPreConsumeDetectsSameSecondReset(t *testing.T) {
	db := openTestDB(t, &UserSubscription{}, &SubscriptionPreConsumeRecord{})
	previous := DB
	DB = db
	t.Cleanup(func() { DB = previous })

	const sameSecond = int64(1700000000)
	sub := &UserSubscription{
		UserId:        1,
		PlanId:        1,
		AmountTotal:   100000,
		AmountUsed:    100, // 新周期已经产生的用量
		Status:        "active",
		StartTime:     sameSecond - 30*86400,
		LastResetTime: sameSecond,
		ResetSeq:      2,
	}
	require.NoError(t, db.Create(sub).Error)

	// 记录在周期 1 预扣（冻结序号 1），重置发生在同一秒，把序号推进到 2。
	record := &SubscriptionPreConsumeRecord{
		RequestId:          "req-same-second-reset",
		UserId:             1,
		UserSubscriptionId: sub.Id,
		PreConsumed:        300,
		Status:             "consumed",
		ResetSeq:           int64Ptr(1),
	}
	require.NoError(t, db.Create(record).Error)
	require.NoError(t, db.Model(&SubscriptionPreConsumeRecord{}).
		Where("id = ?", record.Id).Update("created_at", sameSecond).Error)

	require.NoError(t, RefundSubscriptionPreConsume("req-same-second-reset"))

	var after UserSubscription
	require.NoError(t, db.First(&after, sub.Id).Error)
	require.Equal(t, int64(100), after.AmountUsed,
		"同一秒内重置先于退款时，退款不得冲掉新周期用量")

	var afterRecord SubscriptionPreConsumeRecord
	require.NoError(t, db.Where("request_id = ?", "req-same-second-reset").First(&afterRecord).Error)
	require.Equal(t, "refunded", afterRecord.Status)
}

// 重置先、预扣后（同一秒）：退款必须照常生效。
// 只按时间戳会误判成跨周期（相等时按旧逻辑不判跨，但若用 >= 则误伤），
// 序号判定要求同周期退款不被吞掉。
func TestRefundSubscriptionPreConsumeSameSecondResetBeforePreConsume(t *testing.T) {
	db := openTestDB(t, &UserSubscription{}, &SubscriptionPreConsumeRecord{})
	previous := DB
	DB = db
	t.Cleanup(func() { DB = previous })

	const sameSecond = int64(1700000000)
	sub := &UserSubscription{
		UserId:        1,
		PlanId:        1,
		AmountTotal:   100000,
		AmountUsed:    500,
		Status:        "active",
		StartTime:     sameSecond - 30*86400,
		LastResetTime: sameSecond,
		ResetSeq:      2,
	}
	require.NoError(t, db.Create(sub).Error)

	record := &SubscriptionPreConsumeRecord{
		RequestId:          "req-same-second-after-reset",
		UserId:             1,
		UserSubscriptionId: sub.Id,
		PreConsumed:        300,
		Status:             "consumed",
		ResetSeq:           int64Ptr(2),
	}
	require.NoError(t, db.Create(record).Error)
	require.NoError(t, db.Model(&SubscriptionPreConsumeRecord{}).
		Where("id = ?", record.Id).Update("created_at", sameSecond).Error)

	require.NoError(t, RefundSubscriptionPreConsume("req-same-second-after-reset"))

	var after UserSubscription
	require.NoError(t, db.First(&after, sub.Id).Error)
	require.Equal(t, int64(200), after.AmountUsed, "同周期退款必须照常回落")
}

// 迁移前的记录没有序号（NULL）：判定回退到秒级时间戳，旧语义不能变。
func TestRefundSubscriptionPreConsumeLegacyRecordFallsBackToTimestamp(t *testing.T) {
	db := openTestDB(t, &UserSubscription{}, &SubscriptionPreConsumeRecord{})
	previous := DB
	DB = db
	t.Cleanup(func() { DB = previous })

	const resetAt = int64(1700000000)
	sub := &UserSubscription{
		UserId:        1,
		PlanId:        1,
		AmountTotal:   100000,
		AmountUsed:    100,
		Status:        "active",
		StartTime:     resetAt - 30*86400,
		LastResetTime: resetAt,
		ResetSeq:      3,
	}
	require.NoError(t, db.Create(sub).Error)

	record := &SubscriptionPreConsumeRecord{
		RequestId:          "req-legacy-record",
		UserId:             1,
		UserSubscriptionId: sub.Id,
		PreConsumed:        300,
		Status:             "consumed",
	}
	require.NoError(t, db.Create(record).Error)
	require.NoError(t, db.Model(&SubscriptionPreConsumeRecord{}).
		Where("id = ?", record.Id).Updates(map[string]interface{}{
		"created_at": resetAt - 60,
		"reset_seq":  nil,
	}).Error)

	require.NoError(t, RefundSubscriptionPreConsume("req-legacy-record"))

	var after UserSubscription
	require.NoError(t, db.First(&after, sub.Id).Error)
	require.Equal(t, int64(100), after.AmountUsed,
		"序号为 NULL 的历史记录仍按 last_reset_time > created_at 判定跨周期")
}

// 预扣在同一事务内完成重置时，冻结的是重置后的序号。
func TestPreConsumeRecordsResetSeqAfterInlineReset(t *testing.T) {
	db := openTestDB(t, &UserSubscription{}, &SubscriptionPreConsumeRecord{}, &SubscriptionPlan{})
	previous := DB
	DB = db
	t.Cleanup(func() { DB = previous })

	now := GetDBTimestamp()
	plan := &SubscriptionPlan{
		Id:               990501,
		Title:            "reset-seq-inline",
		DurationUnit:     "month",
		DurationValue:    1,
		Enabled:          true,
		TotalAmount:      1_000_000,
		QuotaResetPeriod: SubscriptionResetDaily,
	}
	require.NoError(t, db.Create(plan).Error)

	sub := &UserSubscription{
		UserId:        77,
		PlanId:        plan.Id,
		AmountTotal:   100_000,
		AmountUsed:    9_000,
		StartTime:     now - 3*86400,
		EndTime:       now + 30*86400,
		Status:        "active",
		LastResetTime: now - 3*86400,
		NextResetTime: now - 86400, // 已到期：预扣事务内会先重置
		ResetSeq:      4,
	}
	require.NoError(t, db.Create(sub).Error)

	res, err := PreConsumeUserSubscription("req-inline-reset", 77, "m", 0, 100)
	require.NoError(t, err)
	require.Equal(t, int64(100), res.PreConsumed)
	require.Equal(t, int64(100), res.AmountUsedAfter, "重置后用量归零再累加本次预扣")

	var after UserSubscription
	require.NoError(t, db.First(&after, sub.Id).Error)
	require.Equal(t, int64(5), after.ResetSeq, "重置必须在行锁内推进周期序号")

	var record SubscriptionPreConsumeRecord
	require.NoError(t, db.Where("request_id = ?", "req-inline-reset").First(&record).Error)
	require.NotNil(t, record.ResetSeq, "新记录必须冻结非空周期序号")
	require.Equal(t, int64(5), *record.ResetSeq, "冻结的必须是重置后的序号")
}

// ResetDueSubscriptions 推进序号；而后到达的、属于旧序号的结算负增量
// 必须被判定为跨周期，不能冲掉新周期用量。
func TestSettleDeltaForRequestUsesResetSeqAcrossSameSecond(t *testing.T) {
	db := openTestDB(t, &UserSubscription{}, &SubscriptionPreConsumeRecord{})
	previous := DB
	DB = db
	t.Cleanup(func() { DB = previous })

	const resetAt = int64(1700000000)
	sub := &UserSubscription{
		UserId:        1,
		PlanId:        1,
		AmountTotal:   100000,
		AmountUsed:    150,
		Status:        "active",
		StartTime:     resetAt - 30*86400,
		LastResetTime: resetAt,
		ResetSeq:      7,
	}
	require.NoError(t, db.Create(sub).Error)

	record := &SubscriptionPreConsumeRecord{
		RequestId:          "req-settle-same-second-seq",
		UserId:             1,
		UserSubscriptionId: sub.Id,
		PreConsumed:        300,
		Status:             "consumed",
		ResetSeq:           int64Ptr(6),
	}
	require.NoError(t, db.Create(record).Error)
	require.NoError(t, db.Model(&SubscriptionPreConsumeRecord{}).
		Where("id = ?", record.Id).Update("created_at", resetAt).Error)

	require.NoError(t, SettleUserSubscriptionDeltaForRequest("req-settle-same-second-seq", sub.Id, -200))

	var after UserSubscription
	require.NoError(t, db.First(&after, sub.Id).Error)
	require.Equal(t, int64(150), after.AmountUsed, "旧序号的结算负增量不得冲掉新周期用量")
}

// ApplySubscriptionDeltaOnce 共用同一判定：负增量同样按序号识别跨周期。
func TestApplySubscriptionDeltaOnceUsesResetSeqAcrossSameSecond(t *testing.T) {
	db := openTestDB(t, &UserSubscription{}, &SubscriptionPreConsumeRecord{}, &QuotaRefundRecord{})
	previous := DB
	DB = db
	t.Cleanup(func() { DB = previous })

	const resetAt = int64(1700000000)
	sub := &UserSubscription{
		UserId:        1,
		PlanId:        1,
		AmountTotal:   100000,
		AmountUsed:    150,
		Status:        "active",
		StartTime:     resetAt - 30*86400,
		LastResetTime: resetAt,
		ResetSeq:      7,
	}
	require.NoError(t, db.Create(sub).Error)

	record := &SubscriptionPreConsumeRecord{
		RequestId:          "req-delta-once-same-second",
		UserId:             1,
		UserSubscriptionId: sub.Id,
		PreConsumed:        300,
		Status:             "consumed",
		ResetSeq:           int64Ptr(6),
	}
	require.NoError(t, db.Create(record).Error)
	require.NoError(t, db.Model(&SubscriptionPreConsumeRecord{}).
		Where("id = ?", record.Id).Update("created_at", resetAt).Error)

	applied, err := ApplySubscriptionDeltaOnce("task", "task-1", "refund", "req-delta-once-same-second", sub.Id, -300, false)
	require.NoError(t, err)
	require.True(t, applied, "跨周期的负增量仍算处理完成，重试不得重复尝试")

	var after UserSubscription
	require.NoError(t, db.First(&after, sub.Id).Error)
	require.Equal(t, int64(150), after.AmountUsed, "旧序号的负增量不得冲掉新周期用量")
}

// 迁移回填：存量订阅统一写入周期序号 1，使「序号为 NULL」的预扣记录
// 唯一地表示迁移前写入。回填必须幂等。
func TestBackfillSubscriptionResetSeq(t *testing.T) {
	db := openTestDB(t, &UserSubscription{})
	previous := DB
	DB = db
	t.Cleanup(func() { DB = previous })

	legacy := &UserSubscription{UserId: 1, PlanId: 1, AmountTotal: 1000, Status: "active"}
	require.NoError(t, db.Create(legacy).Error)
	// 模拟列加入前的老数据
	require.NoError(t, db.Exec("UPDATE user_subscriptions SET reset_seq = 0 WHERE id = ?", legacy.Id).Error)

	require.NoError(t, backfillSubscriptionResetSeq(db))
	require.NoError(t, backfillSubscriptionResetSeq(db), "回填必须幂等")

	var after UserSubscription
	require.NoError(t, db.First(&after, legacy.Id).Error)
	require.Equal(t, int64(1), after.ResetSeq)

	// 已有更高序号的订阅不能被回填覆盖。
	advanced := &UserSubscription{UserId: 2, PlanId: 1, AmountTotal: 1000, Status: "active", ResetSeq: 9}
	require.NoError(t, db.Create(advanced).Error)
	require.NotZero(t, advanced.Id)
	require.NoError(t, backfillSubscriptionResetSeq(db))
	// 不能用已装载 legacy 行的 after 复用查询：GORM 的 First 会把目标结构
	// 上已有的非零主键并入条件，查不到另一行。
	var reloaded UserSubscription
	require.NoError(t, db.First(&reloaded, advanced.Id).Error)
	require.Equal(t, int64(9), reloaded.ResetSeq)
}
