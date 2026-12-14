package model

import (
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

// 周期序号与预留账本的语义探针默认只跑在 SQLite 内存库上。本文件把三件
// 只在真实数据库方言里才成立的事情钉住：
//   1) 预扣在同一事务内完成重置时，真实 MySQL/PG 的行锁路径把「重置后的」
//      序号写进记录（可空 bigint 在两库上的读写，NULL 与 0 必须能区分）；
//   2) 跨周期判定的行锁读（SELECT ... FOR UPDATE reset_seq）在两库上取到
//      最新值，同一秒的记录按序号而不是时间戳判定；
//   3) ApplySubscriptionDeltaOnce 的去重与净额在真实 REPEATABLE READ /
//      READ COMMITTED 下成立（insertRefundRecordOnce 的读回判定不依赖
//      RowsAffected）。
// 仅在 NEW_API_TEST_MYSQL_DSN / NEW_API_POSTGRES_TEST_DSN 指向一次性库时运行。
//
// MySQL 夹具共享同一库，PG 夹具每次用独立 schema；为兼容 -count>1，本文件的
// 每份夹具都用原子序号生成互不冲突的主键与 request_id。

var dialectFixtureSeq int64

func nextDialectSeq() int64 { return atomic.AddInt64(&dialectFixtureSeq, 1) }

func seedDialectFixture(t *testing.T, now int64, nextReset int64) (*SubscriptionPlan, *UserSubscription, int64) {
	t.Helper()
	seq := nextDialectSeq()
	plan := &SubscriptionPlan{
		Id: int(990000 + seq), Title: "reset-seq-" + strconv.FormatInt(seq, 10),
		DurationUnit: "day", DurationValue: 1, Enabled: true,
		TotalAmount: 1_000_000, QuotaResetPeriod: SubscriptionResetDaily,
	}
	require.NoError(t, DB.Create(plan).Error)
	sub := &UserSubscription{
		UserId: int(950000 + seq), PlanId: plan.Id, AmountTotal: 100_000, AmountUsed: 900,
		StartTime: now - 3*86400, EndTime: now + 30*86400, Status: "active",
		LastResetTime: now - 3*86400, NextResetTime: nextReset,
	}
	require.NoError(t, DB.Create(sub).Error)
	return plan, sub, seq
}

// 预扣事务内完成重置后，记录冻结的必须是重置后的序号，订阅用量先归零
// 再累加本次预扣。SQLite 探针同样断言这条，但真实库的行锁路径与可空列
// 读写（NULL 与 0 在两库上的区分）只有在方言实例上才算覆盖。
func verifyDialectFreezeAfterInlineReset(t *testing.T) {
	now := GetDBTimestamp()
	_, sub, seq := seedDialectFixture(t, now, now-60) // 已到期：预扣内联重置
	requestId := "dialect-freeze-" + strconv.FormatInt(seq, 10)

	res, err := PreConsumeUserSubscription(requestId, sub.UserId, "m", 0, 100)
	require.NoError(t, err)
	require.Equal(t, int64(100), res.AmountUsedAfter, "重置归零后只应累加本次预扣")

	var after UserSubscription
	require.NoError(t, DB.First(&after, sub.Id).Error)
	require.Equal(t, int64(1), after.ResetSeq, "真实库行锁路径推进了周期序号")

	var record SubscriptionPreConsumeRecord
	require.NoError(t, DB.Where("request_id = ?", requestId).First(&record).Error)
	require.NotNil(t, record.ResetSeq, "新预扣记录的序号列不能为 NULL")
	require.Equal(t, after.ResetSeq, *record.ResetSeq, "记录冻结的必须是重置后的序号")
}

// 同一秒的跨周期判定：last_reset_time == created_at，只有序号能分出先后。
// 判定读走 SELECT FOR UPDATE，写入走可空 bigint——两库都要真实跑一遍。
func verifyDialectSameSecondJudgment(t *testing.T) {
	const boundary = int64(1700000999)
	now := GetDBTimestamp()
	_, sub, seq := seedDialectFixture(t, now, 0)
	require.NoError(t, DB.Model(&UserSubscription{}).Where("id = ?", sub.Id).
		Updates(map[string]interface{}{
			"last_reset_time": boundary, "reset_seq": 2, "amount_used": 100,
			"next_reset_time": boundary + 86400,
		}).Error)

	record := &SubscriptionPreConsumeRecord{
		RequestId: "dialect-same-second-" + strconv.FormatInt(seq, 10),
		UserId:    sub.UserId, UserSubscriptionId: sub.Id,
		PreConsumed: 300, Status: "consumed", ResetSeq: int64Ptr(1),
	}
	require.NoError(t, DB.Create(record).Error)
	require.NoError(t, DB.Model(&SubscriptionPreConsumeRecord{}).Where("id = ?", record.Id).
		Update("created_at", boundary).Error)

	require.NoError(t, RefundSubscriptionPreConsume(record.RequestId))

	var after UserSubscription
	require.NoError(t, DB.First(&after, sub.Id).Error)
	require.Equal(t, int64(100), after.AmountUsed,
		"序号 1<2 必须判跨周期：同秒的时间戳相等，旧判定会误退")

	// 反向：序号相同（预扣在重置之后）时退款必须照常回落。
	record2 := &SubscriptionPreConsumeRecord{
		RequestId: "dialect-same-second-after-" + strconv.FormatInt(seq, 10),
		UserId:    sub.UserId, UserSubscriptionId: sub.Id,
		PreConsumed: 300, Status: "consumed", ResetSeq: int64Ptr(2),
	}
	require.NoError(t, DB.Create(record2).Error)
	require.NoError(t, DB.Model(&SubscriptionPreConsumeRecord{}).Where("id = ?", record2.Id).
		Update("created_at", boundary).Error)
	require.NoError(t, RefundSubscriptionPreConsume(record2.RequestId))
	require.NoError(t, DB.First(&after, sub.Id).Error)
	require.Equal(t, int64(0), after.AmountUsed, "同序号退款必须回落（100-300 夹到 0）")
}

// 历史迁移形态：记录序号为 NULL 时回退秒级时间戳判定；两库的 NULL 读写
// 必须与 *int64 语义一致。
func verifyDialectLegacyNullRecord(t *testing.T) {
	now := GetDBTimestamp()
	_, sub, seq := seedDialectFixture(t, now, 0)
	require.NoError(t, DB.Model(&UserSubscription{}).Where("id = ?", sub.Id).
		Updates(map[string]interface{}{"last_reset_time": now - 60, "reset_seq": 7, "amount_used": 100}).Error)

	record := &SubscriptionPreConsumeRecord{
		RequestId: "dialect-legacy-null-" + strconv.FormatInt(seq, 10),
		UserId:    sub.UserId, UserSubscriptionId: sub.Id,
		PreConsumed: 300, Status: "consumed",
	}
	require.NoError(t, DB.Create(record).Error)
	// 显式写 NULL，模拟迁移前不存在序号列的记录。
	require.NoError(t, DB.Model(&SubscriptionPreConsumeRecord{}).Where("id = ?", record.Id).
		Updates(map[string]interface{}{"created_at": now - 120, "reset_seq": nil}).Error)

	require.NoError(t, RefundSubscriptionPreConsume(record.RequestId))

	var stored SubscriptionPreConsumeRecord
	require.NoError(t, DB.Where("request_id = ?", record.RequestId).First(&stored).Error)
	require.Nil(t, stored.ResetSeq, "NULL 序号在两库上必须读回为 nil 指针")

	var after UserSubscription
	require.NoError(t, DB.First(&after, sub.Id).Error)
	require.Equal(t, int64(100), after.AmountUsed, "NULL 记录按时间戳判定跨周期（7>重置早于退款）")
}

// 预留账本的状态行语义：同一目标重复推进差额为 0（lost-ack 不双扣）、
// 回滚把状态写回旧值、回滚后重试同一目标能重新落账。状态行是先插入
// 再 FOR UPDATE 读取的，这两步在 MySQL 的 ON DUPLICATE KEY 与 PG 的
// READ COMMITTED + 行锁下才真正受检。
func verifyDialectReserveLedgerDedup(t *testing.T) {
	now := GetDBTimestamp()
	_, sub, seq := seedDialectFixture(t, now, 0)
	require.NoError(t, DB.Model(&UserSubscription{}).Where("id = ?", sub.Id).
		Updates(map[string]interface{}{"amount_used": 0, "next_reset_time": now + 86400}).Error)

	attempt := "dialect-ledger-attempt-" + strconv.FormatInt(seq, 10)

	previous, gap, err := ApplyReserveSubscriptionToTarget("billing-reserve", attempt, "", sub.Id, 40)
	require.NoError(t, err)
	require.Equal(t, int64(0), previous)
	require.Equal(t, int64(40), gap)

	previous, gap, err = ApplyReserveSubscriptionToTarget("billing-reserve", attempt, "", sub.Id, 40)
	require.NoError(t, err)
	require.Equal(t, int64(40), previous)
	require.Zero(t, gap, "同目标的 lost-ack 重试差额必须为 0")

	total, err := ReserveLegNet("billing-reserve", attempt, ReserveLegSubscription)
	require.NoError(t, err)
	require.Equal(t, int64(40), total, "状态行净额必须是单次 40")

	var after UserSubscription
	require.NoError(t, DB.First(&after, sub.Id).Error)
	require.Equal(t, int64(40), after.AmountUsed)

	// 回滚到旧值 0，随后重试同一目标必须重新落账。
	previous, gap, err = ApplyReserveSubscriptionToTarget("billing-reserve", attempt, "", sub.Id, 0)
	require.NoError(t, err)
	require.Equal(t, int64(40), previous)
	require.Equal(t, int64(-40), gap)
	require.NoError(t, DB.First(&after, sub.Id).Error)
	require.Equal(t, int64(0), after.AmountUsed, "回滚后订阅用量归零")

	previous, gap, err = ApplyReserveSubscriptionToTarget("billing-reserve", attempt, "", sub.Id, 40)
	require.NoError(t, err)
	require.Equal(t, int64(0), previous)
	require.Equal(t, int64(40), gap, "回滚后重试同一目标必须重新落账")
	require.NoError(t, DB.First(&after, sub.Id).Error)
	require.Equal(t, int64(40), after.AmountUsed)

	total, err = ReserveLegNet("billing-reserve", attempt, ReserveLegSubscription)
	require.NoError(t, err)
	require.Equal(t, int64(40), total)
}

func TestSubscriptionResetSeqDialectOnMySQL(t *testing.T) {
	db := openSubscriptionMySQLDB(t)
	require.NoError(t, db.AutoMigrate(&QuotaRefundRecord{}))
	// 方言标记是进程级全局：不还原会让后续 model 测试继续按 MySQL 方言
	// 拼 SQL，得到的通过或失败都不属于它们自己。
	previousSQLite := common.UsingSQLite
	previousMySQL := common.UsingMySQL
	previousPostgreSQL := common.UsingPostgreSQL
	t.Cleanup(func() {
		_ = db.Exec("DROP TABLE IF EXISTS quota_refund_records").Error
		common.UsingSQLite = previousSQLite
		common.UsingMySQL = previousMySQL
		common.UsingPostgreSQL = previousPostgreSQL
	})
	common.UsingSQLite = false
	common.UsingMySQL = true
	common.UsingPostgreSQL = false

	t.Run("freeze", verifyDialectFreezeAfterInlineReset)
	t.Run("same_second", verifyDialectSameSecondJudgment)
	t.Run("legacy_null", verifyDialectLegacyNullRecord)
	t.Run("ledger", verifyDialectReserveLedgerDedup)
}

func TestSubscriptionResetSeqDialectOnPostgres(t *testing.T) {
	setupSubscriptionPreConsumePostgresDB(t)
	require.NoError(t, DB.AutoMigrate(&QuotaRefundRecord{}))

	t.Run("freeze", verifyDialectFreezeAfterInlineReset)
	t.Run("same_second", verifyDialectSameSecondJudgment)
	t.Run("legacy_null", verifyDialectLegacyNullRecord)
	t.Run("ledger", verifyDialectReserveLedgerDedup)
}
