package model

import (
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	BatchUpdateTypeUserQuota = iota
	BatchUpdateTypeTokenQuota
	BatchUpdateTypeUsedQuota
	BatchUpdateTypeChannelUsedQuota
	BatchUpdateTypeRequestCount
	BatchUpdateTypeCount // if you add a new type, you need to add a new map and a new lock
)

var batchUpdateStores []map[int]int
var batchUpdateLocks []sync.Mutex

// batchUpdateRunMu serializes the periodic updater with the shutdown flush.
// Without it, CloseDB could run while a ticker-triggered write is still using
// the SQL connection pool.
var batchUpdateRunMu sync.Mutex

var batchUpdaterLifecycleMu sync.Mutex
var batchUpdaterStop chan struct{}
var batchUpdaterDone chan struct{}

type userBatchDelta struct {
	quota        int
	usedQuota    int
	requestCount int
}

func init() {
	for i := 0; i < BatchUpdateTypeCount; i++ {
		batchUpdateStores = append(batchUpdateStores, make(map[int]int))
		batchUpdateLocks = append(batchUpdateLocks, sync.Mutex{})
	}
}

func InitBatchUpdater() {
	batchUpdaterLifecycleMu.Lock()
	if batchUpdaterStop != nil {
		batchUpdaterLifecycleMu.Unlock()
		return
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	batchUpdaterStop = stop
	batchUpdaterDone = done
	batchUpdaterLifecycleMu.Unlock()

	go func() {
		defer close(done)
		interval := time.Duration(common.BatchUpdateInterval) * time.Second
		if interval <= 0 {
			interval = time.Second
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				runBatchUpdateSafely()
			case <-stop:
				return
			}
		}
	}()
}

// runBatchUpdateSafely runs one periodic batch and contains a panic inside the
// updater goroutine. This loop previously ran inside gopool, whose worker
// recovers per task; a plain goroutine must recover itself, otherwise a panic
// in a single batch write takes the whole process down — the opposite of what
// the crash-resilience work is for. The panicking batch is lost (it was already
// swapped out of the stores), so the error is logged loudly rather than
// swallowed.
func runBatchUpdateSafely() {
	defer func() {
		if r := recover(); r != nil {
			common.SysError(fmt.Sprintf("panic in batch update: %v", r))
		}
	}()
	batchUpdate()
}

// batchUpdaterStopWaitUpperBound 是等待写入协程收尾的上限。超时后返回并记录
// 错误，而不是永久挂起：FlushBatchUpdates 用 batchUpdateRunMu 与在途的写入
// 串行化，继续关闭仍不会与它并发写库；真正的兜底是进程外的终止信号。
// 无界等待会让一次数据库故障把整个关闭流程挂死，超时值之外的等待没有意义。
var batchUpdaterStopWaitUpperBound = 15 * time.Second

// StopBatchUpdater stops the periodic writer and waits for an in-flight batch
// to finish. Call it before FlushBatchUpdates and CloseDB during shutdown.
// It is safe to call when the updater was never started or was already stopped.
func StopBatchUpdater() {
	batchUpdaterLifecycleMu.Lock()
	stop := batchUpdaterStop
	done := batchUpdaterDone
	if stop == nil {
		batchUpdaterLifecycleMu.Unlock()
		return
	}
	batchUpdaterStop = nil
	batchUpdaterDone = nil
	close(stop)
	batchUpdaterLifecycleMu.Unlock()

	select {
	case <-done:
	case <-time.After(batchUpdaterStopWaitUpperBound):
		common.SysError(fmt.Sprintf(
			"batch updater did not stop within %s, continuing shutdown anyway",
			batchUpdaterStopWaitUpperBound,
		))
	}
}

// ErrQuotaTargetMissing 表示额度增量的目标行不存在：UPDATE语句本身没有
// 报错，但额度没有落点。RowsAffected==0在 MySQL上有歧义（默认 clientFoundRows
// 关闭时，命中行但值未变也报0），所以必须回探存在性再判定。
var ErrQuotaTargetMissing = errors.New("quota adjustment target row missing")

// 用 dest 模型而不是裸表名：软删除可见性必须与 UPDATE 的作用域一致，
// 否则对墓碑行的探活会把「没更新到」误判成「值没变」。
func quotaTargetExists(dest interface{}, id int) bool {
	var count int64
	if err := DB.Model(dest).Where("id = ?", id).Count(&count).Error; err != nil {
		// 回探失败按存在处理：不能因为探测语句出错就把一次可能成功的扣减
		// 判死，真正的写入错误已由调用方处理。
		return true
	}
	return count > 0
}

// recordMissingTarget 为刷盘时目标行已不存在的增量留下持久化对账记录：
// 请求路径已按扣费成功应答，内存增量被丢弃后没有任何库内痕迹。用户与
// 令牌是计费主账本必须落错误日志；渠道 used_quota 只影响统计，stderr 足够。
func recordMissingTarget(kind string, id int, delta int, err error) {
	common.SysError(fmt.Sprintf("batch update dropped: %s %d missing, delta=%d, error=%s", kind, id, delta, err.Error()))
	if kind == "channel" {
		return
	}
	RecordLog(0, LogTypeError, fmt.Sprintf("批量额度刷盘丢账: target=%s id=%d delta=%d，请求路径已按成功扣费，需人工核对回补", kind, id, delta))
}

func addNewRecord(type_ int, id int, value int) {
	batchUpdateLocks[type_].Lock()
	defer batchUpdateLocks[type_].Unlock()
	if _, ok := batchUpdateStores[type_][id]; !ok {
		batchUpdateStores[type_][id] = value
	} else {
		batchUpdateStores[type_][id] += value
	}
}

// FlushBatchUpdates writes the counters accumulated in memory to the database.
// It is called on graceful shutdown so quota charged during the final batch
// interval is not lost, and is safe to call at any time: batchUpdate swaps each
// store out under its lock before writing, so a concurrent ticker call and this
// one cannot double-apply a delta, and a call with nothing pending returns
// without touching the database.
//
// After StopBatchUpdater the periodic writer is gone, so the only thing that can
// hold batchUpdateRunMu here is an in-flight batch from before shutdown. If that
// write hangs on a dead database, blocking here forever would hang the whole
// shutdown, so the wait is bounded: the in-flight write carries its own already
// swapped deltas, and losing them is the same failure as that write failing.
func FlushBatchUpdates() {
	_ = FlushBatchUpdatesReportingPending()
}

// FlushBatchUpdatesReportingPending 与 FlushBatchUpdates 相同，但把「刷盘后仍
// 留在内存里的增量条数」返回给调用方。关闭流程必须把这个数记成错误：periodic
// writer 已经停止，留在内存里的增量不会再有人消费，重启即永久丢失，而此前这条
// 路径是静默的。
func FlushBatchUpdatesReportingPending() int64 {
	deadline := time.Now().Add(batchUpdaterStopWaitUpperBound)
	for {
		if batchUpdateRunMu.TryLock() {
			defer batchUpdateRunMu.Unlock()
			batchUpdateOnce()
			return PendingBatchUpdateCount()
		}
		if time.Now().After(deadline) {
			common.SysError(fmt.Sprintf(
				"flush skipped: previous batch write still running after %s",
				batchUpdaterStopWaitUpperBound,
			))
			return PendingBatchUpdateCount()
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// PendingBatchUpdateCount 返回当前仍留在内存里的批量增量条数。
func PendingBatchUpdateCount() int64 {
	var pending int64
	for i := 0; i < BatchUpdateTypeCount; i++ {
		batchUpdateLocks[i].Lock()
		pending += int64(len(batchUpdateStores[i]))
		batchUpdateLocks[i].Unlock()
	}
	pendingCycleMu.Lock()
	pending += pendingBatchRetry.entryCount()
	pendingCycleMu.Unlock()
	return pending
}

func batchUpdate() {
	batchUpdateRunMu.Lock()
	defer batchUpdateRunMu.Unlock()

	batchUpdateOnce()
}

// batchUpdateCycle 是一个已从内存队列摘出的刷盘批次。批号与尝试令牌在
// 首次提交时生成，失败重试沿用同一对值，配合标记行保证恰好应用一次。
type batchUpdateCycle struct {
	batchId    string
	stores     []map[int]int
	userDeltas map[int]userBatchDelta
}

func (c *batchUpdateCycle) entryCount() int64 {
	if c == nil {
		return 0
	}
	return int64(len(c.userDeltas)) +
		int64(len(c.stores[BatchUpdateTypeTokenQuota])) +
		int64(len(c.stores[BatchUpdateTypeChannelUsedQuota]))
}

var errBatchUpdateAlreadyApplied = errors.New("batch update cycle already applied")

// pendingBatchRetry 是上一次刷盘失败、等待整批重试的周期。与内存队列分开
// 保存：重新入队会丢掉批号，重试就无法分辨「已提交但回执丢失」与「未提交」。
// 仅由 batchUpdateRunMu 的持有者修改；读取计数走 pendingCycleMu。
var (
	pendingCycleMu    sync.Mutex
	pendingBatchRetry *batchUpdateCycle
)

func pendingUserBatchDeltaTx(tx *gorm.DB, id int, delta userBatchDelta) error {
	updates := map[string]interface{}{}
	if delta.quota != 0 {
		updates["quota"] = gorm.Expr("quota + ?", delta.quota)
	}
	if delta.usedQuota != 0 {
		updates["used_quota"] = gorm.Expr("used_quota + ?", delta.usedQuota)
	}
	if delta.requestCount != 0 {
		updates["request_count"] = gorm.Expr("request_count + ?", delta.requestCount)
	}
	if len(updates) == 0 {
		return nil
	}
	result := tx.Model(&User{}).Where("id = ?", id).Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 && !quotaTargetExistsTx(tx, &User{}, id) {
		return fmt.Errorf("%w: user %d", ErrQuotaTargetMissing, id)
	}
	return nil
}

func increaseTokenQuotaTx(tx *gorm.DB, id int, quota int) error {
	result := tx.Model(&Token{}).Where("id = ?", id).Updates(
		map[string]interface{}{
			"remain_quota":  gorm.Expr("remain_quota + ?", quota),
			"used_quota":    gorm.Expr("used_quota - ?", quota),
			"accessed_time": common.GetTimestamp(),
		},
	)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 && !quotaTargetExistsTx(tx, &Token{}, id) {
		return fmt.Errorf("%w: token %d", ErrQuotaTargetMissing, id)
	}
	return nil
}

func updateChannelUsedQuotaTx(tx *gorm.DB, id int, quota int) error {
	result := tx.Model(&Channel{}).Where("id = ?", id).Update("used_quota", gorm.Expr("used_quota + ?", quota))
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 && !quotaTargetExistsTx(tx, &Channel{}, id) {
		return fmt.Errorf("%w: channel %d", ErrQuotaTargetMissing, id)
	}
	return nil
}

func quotaTargetExistsTx(tx *gorm.DB, dest interface{}, id int) bool {
	var count int64
	if err := tx.Model(dest).Where("id = ?", id).Count(&count).Error; err != nil {
		// 与 quotaTargetExists 同语义：探测失败按存在处理。
		return true
	}
	return count > 0
}

// applyBatchUpdateCycle 把一批增量放在一个事务里应用，提交与幂等标记同生共死。
// 提交成功但回执丢失时，用同一批号重试会读到别人的 AttemptToken，据此跳过
// （errBatchUpdateAlreadyApplied）；事务回滚则标记行一起消失，重试正常应用。
func applyBatchUpdateCycle(cycle *batchUpdateCycle) (missing []missingBatchTarget, err error) {
	// 令牌每次尝试新生成：批号跨重试稳定，令牌标识「这一次尝试」。首次
	// 提交会插入标记行；提交成功但回执丢失后的重试读到的是上一次的令牌，
	// 据此跳过；若首次尝试回滚，标记行随事务消失，重试插入自己的令牌后
	// 正常应用。与 QuotaDataFlushBatch 的判定方式一致。
	attemptToken := common.GetUUID()
	err = DB.Transaction(func(tx *gorm.DB) error {
		marker := &BatchUpdateFlushBatch{Id: cycle.batchId, AttemptToken: attemptToken, CreatedAt: common.GetTimestamp()}
		if createErr := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(marker).Error; createErr != nil {
			return createErr
		}
		var storedToken string
		if readErr := tx.Model(&BatchUpdateFlushBatch{}).Where("id = ?", cycle.batchId).
			Pluck("attempt_token", &storedToken).Error; readErr != nil {
			return readErr
		}
		if storedToken != attemptToken {
			return errBatchUpdateAlreadyApplied
		}
		// 历史标记清理：一小时后不再需要（同批重试窗口远小于此）。
		_ = tx.Where("created_at < ?", common.GetTimestamp()-3600).Delete(&BatchUpdateFlushBatch{}).Error
		for userId, delta := range cycle.userDeltas {
			if updateErr := pendingUserBatchDeltaTx(tx, userId, delta); updateErr != nil {
				if errors.Is(updateErr, ErrQuotaTargetMissing) {
					missing = append(missing, missingBatchTarget{kind: "user", id: userId, delta: delta.quota, err: updateErr})
					continue
				}
				return updateErr
			}
		}
		for key, value := range cycle.stores[BatchUpdateTypeTokenQuota] {
			if updateErr := increaseTokenQuotaTx(tx, key, value); updateErr != nil {
				if errors.Is(updateErr, ErrQuotaTargetMissing) {
					missing = append(missing, missingBatchTarget{kind: "token", id: key, delta: value, err: updateErr})
					continue
				}
				return updateErr
			}
		}
		for key, value := range cycle.stores[BatchUpdateTypeChannelUsedQuota] {
			if updateErr := updateChannelUsedQuotaTx(tx, key, value); updateErr != nil {
				if errors.Is(updateErr, ErrQuotaTargetMissing) {
					missing = append(missing, missingBatchTarget{kind: "channel", id: key, delta: value, err: updateErr})
					continue
				}
				return updateErr
			}
		}
		return nil
	})
	return missing, err
}

type missingBatchTarget struct {
	kind  string
	id    int
	delta int
	err   error
}

func batchUpdateOnce() {
	// 1) 先整批重试上一轮失败的周期（沿用同一批号与尝试令牌）。
	pendingCycleMu.Lock()
	retryCycle := pendingBatchRetry
	pendingCycleMu.Unlock()
	if retryCycle != nil && DB != nil {
		missing, err := applyBatchUpdateCycle(retryCycle)
		if err == nil || errors.Is(err, errBatchUpdateAlreadyApplied) {
			pendingCycleMu.Lock()
			if pendingBatchRetry == retryCycle {
				pendingBatchRetry = nil
			}
			pendingCycleMu.Unlock()
			for _, entry := range missing {
				recordMissingTarget(entry.kind, entry.id, entry.delta, entry.err)
			}
			common.SysLog("batch update finished (retried cycle)")
		} else {
			common.SysLog("failed to retry batch update cycle: " + err.Error())
			return // 保持待重试周期，本轮不再摘新数据
		}
	}

	// 2) 从内存队列摘出新周期。
	stores := make([]map[int]int, BatchUpdateTypeCount)
	hasData := false
	for i := 0; i < BatchUpdateTypeCount; i++ {
		batchUpdateLocks[i].Lock()
		stores[i] = batchUpdateStores[i]
		batchUpdateStores[i] = make(map[int]int)
		if len(stores[i]) > 0 {
			hasData = true
		}
		batchUpdateLocks[i].Unlock()
	}
	if !hasData {
		return
	}

	cycle := &batchUpdateCycle{
		batchId:    common.GetUUID(),
		stores:     stores,
		userDeltas: collectUserBatchDeltas(stores),
	}
	if DB == nil {
		// 数据库未就绪：挂成待重试周期（计入 pending），不能静默丢弃。
		// 已有一个挂起周期时不能覆盖它（会静默丢掉上一批）：把本批并回内存
		// 队列，等数据库就绪后统一摘取。
		pendingCycleMu.Lock()
		existing := pendingBatchRetry
		if existing == nil {
			pendingBatchRetry = cycle
		}
		pendingCycleMu.Unlock()
		if existing != nil {
			requeueBatchUpdates(stores)
		}
		common.SysError("batch update skipped: database is not initialized")
		return
	}

	// 冲刷去重记录一小时后不再需要（重试窗口远小于此），随周期顺带清理。
	// 必须放在 DB==nil 保护之后：DB 未就绪时调用会解引用空句柄。
	_ = DB.Where("scope = ? AND created_at < ?", batchFlushScope, common.GetTimestamp()-3600).
		Delete(&QuotaRefundRecord{}).Error

	missing, err := applyBatchUpdateCycle(cycle)
	if err != nil && !errors.Is(err, errBatchUpdateAlreadyApplied) {
		// 整个周期留待下次整批重试；不计入内存队列（避免重复应用），
		// 计数由 PendingBatchUpdateCount 报出。
		pendingCycleMu.Lock()
		pendingBatchRetry = cycle
		pendingCycleMu.Unlock()
		common.SysLog("failed to batch update counters; cycle kept for retry: " + err.Error())
		return
	}
	for _, entry := range missing {
		recordMissingTarget(entry.kind, entry.id, entry.delta, entry.err)
	}
	common.SysLog("batch update finished")
}

func requeueUserBatchDelta(id int, delta userBatchDelta) {
	requeueBatchDelta(BatchUpdateTypeUserQuota, id, delta.quota)
	requeueBatchDelta(BatchUpdateTypeUsedQuota, id, delta.usedQuota)
	requeueBatchDelta(BatchUpdateTypeRequestCount, id, delta.requestCount)
}

func requeueBatchUpdates(stores []map[int]int) {
	for type_, records := range stores {
		for id, value := range records {
			requeueBatchDelta(type_, id, value)
		}
	}
}

func requeueBatchDelta(type_ int, id int, value int) {
	if value == 0 {
		return
	}
	batchUpdateLocks[type_].Lock()
	batchUpdateStores[type_][id] += value
	batchUpdateLocks[type_].Unlock()
}

func collectUserBatchDeltas(stores []map[int]int) map[int]userBatchDelta {
	userDeltas := make(map[int]userBatchDelta)
	for key, value := range stores[BatchUpdateTypeUserQuota] {
		delta := userDeltas[key]
		delta.quota += value
		userDeltas[key] = delta
	}
	for key, value := range stores[BatchUpdateTypeUsedQuota] {
		delta := userDeltas[key]
		delta.usedQuota += value
		userDeltas[key] = delta
	}
	for key, value := range stores[BatchUpdateTypeRequestCount] {
		delta := userDeltas[key]
		delta.requestCount += value
		userDeltas[key] = delta
	}
	return userDeltas
}

func updateUserBatchDelta(id int, delta userBatchDelta) error {
	updates := map[string]interface{}{}
	if delta.quota != 0 {
		updates["quota"] = gorm.Expr("quota + ?", delta.quota)
	}
	if delta.usedQuota != 0 {
		updates["used_quota"] = gorm.Expr("used_quota + ?", delta.usedQuota)
	}
	if delta.requestCount != 0 {
		updates["request_count"] = gorm.Expr("request_count + ?", delta.requestCount)
	}
	if len(updates) == 0 {
		return nil
	}
	result := DB.Model(&User{}).Where("id = ?", id).Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	// 同increaseUserQuota：0行且回探不存在才是丢账。
	if result.RowsAffected == 0 && !quotaTargetExists(&User{}, id) {
		return fmt.Errorf("%w: user %d", ErrQuotaTargetMissing, id)
	}
	return nil
}

// pendingUserQuotaDelta 读取用户尚未落库的额度增量（只读）：内存队列 +
// 上一轮失败后挂起的待重试周期。漏掉后者时，DB 写入失败期间额度展示与
// 预留判定会暂时看不到这批增量。
func pendingUserQuotaDelta(userId int) int {
	batchUpdateLocks[BatchUpdateTypeUserQuota].Lock()
	delta := batchUpdateStores[BatchUpdateTypeUserQuota][userId]
	batchUpdateLocks[BatchUpdateTypeUserQuota].Unlock()
	pendingCycleMu.Lock()
	cycle := pendingBatchRetry
	pendingCycleMu.Unlock()
	if cycle != nil {
		// 挂起周期在摘下后不再被写入，读其 stores 无需队列锁。
		delta += cycle.stores[BatchUpdateTypeUserQuota][userId]
	}
	return delta
}

// takeUserQuotaDelta 取走该用户待落盘的额度增量（swap-before-write 定向版）。
func takeUserQuotaDelta(userId int) int {
	batchUpdateLocks[BatchUpdateTypeUserQuota].Lock()
	defer batchUpdateLocks[BatchUpdateTypeUserQuota].Unlock()
	delta := batchUpdateStores[BatchUpdateTypeUserQuota][userId]
	delete(batchUpdateStores[BatchUpdateTypeUserQuota], userId)
	return delta
}

// batchFlushScope 是定向冲刷幂等记录的 scope：一次性增量与去重记录同事务
// 提交，lost-ack 后带同一尝试令牌重试只应用一次。
const batchFlushScope = "batch-flush"

var (
	batchFlushTokenMu sync.Mutex
	batchFlushOps     = map[int]map[int]batchFlushOp{} // type -> id -> 未结操作
)

// batchFlushOp 是一次失败冲刷留下的不可变重试操作：令牌与它对应的增量。
// 令牌只能与原始增量绑定——若下一次冲刷把期间新增的增量并入旧令牌整体
// 去重，旧事务已提交（lost-ack）时新增部分会被一并跳过，形成少扣。
type batchFlushOp struct {
	token string
	delta int
}

// takeBatchFlushOp 取出未结操作；调用方必须先结清它再处理新增量。
func takeBatchFlushOp(type_ int, id int) (batchFlushOp, bool) {
	batchFlushTokenMu.Lock()
	defer batchFlushTokenMu.Unlock()
	op, ok := batchFlushOps[type_][id]
	if ok {
		delete(batchFlushOps[type_], id)
	}
	return op, ok
}

func putBatchFlushOp(type_ int, id int, op batchFlushOp) {
	batchFlushTokenMu.Lock()
	defer batchFlushTokenMu.Unlock()
	if batchFlushOps[type_] == nil {
		batchFlushOps[type_] = map[int]batchFlushOp{}
	}
	batchFlushOps[type_][id] = op
}

// applyBatchFlushDeltaOnce 以 (type, id, token) 为幂等键把一笔冲刷增量写入
// DB，增量与去重记录在同一事务提交。普通重试与 lost-ack 重试走同一路径：
// 记录已存在说明上次已提交，直接视为成功，不会把同一笔增量扣两次。
func applyBatchFlushDeltaOnce(type_ int, id int, delta int, token string) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		won, err := insertRefundRecordOnce(tx, newRefundRecord(batchFlushScope, strconv.Itoa(id), "flush:"+token, delta))
		if err != nil {
			return err
		}
		if !won {
			return nil
		}
		switch type_ {
		case BatchUpdateTypeUserQuota:
			result := tx.Model(&User{}).Where("id = ?", id).Update("quota", gorm.Expr("quota + ?", delta))
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 0 && !quotaTargetExistsTx(tx, &User{}, id) {
				return fmt.Errorf("%w: user %d", ErrQuotaTargetMissing, id)
			}
		case BatchUpdateTypeTokenQuota:
			result := tx.Model(&Token{}).Where("id = ?", id).Updates(map[string]interface{}{
				"remain_quota":  gorm.Expr("remain_quota + ?", delta),
				"used_quota":    gorm.Expr("used_quota - ?", delta),
				"accessed_time": common.GetTimestamp(),
			})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 0 && !quotaTargetExistsTx(tx, &Token{}, id) {
				return fmt.Errorf("%w: token %d", ErrQuotaTargetMissing, id)
			}
		}
		return nil
	})
}

// flushBatchDeltaOnce 冲刷一笔增量，返回仍未落库、需要放回队列的额度。
// 上次失败的操作先按它自己的令牌结清（lost-ack 时去重记录让这次调用变成
// 空操作），本次新摘出的部分再用新令牌单独结清：旧令牌永远不会覆盖期间
// 新增的增量。任何一步失败时，未结清部分保存为不可变操作并作为 remaining
// 返回，调用方把它放回队列，维持「操作增量 ⊆ 队列总额」的不变量。
func flushBatchDeltaOnce(type_ int, id int, delta int) (int, error) {
	if op, ok := takeBatchFlushOp(type_, id); ok {
		if err := applyBatchFlushDeltaOnce(type_, id, op.delta, op.token); err != nil {
			putBatchFlushOp(type_, id, op)
			return delta, err
		}
		delta -= op.delta
	}
	if delta == 0 {
		return 0, nil
	}
	token := common.GetUUID()
	if err := applyBatchFlushDeltaOnce(type_, id, delta, token); err != nil {
		putBatchFlushOp(type_, id, batchFlushOp{token: token, delta: delta})
		return delta, err
	}
	return 0, nil
}

// flushUserQuotaDelta 把该用户待落盘的额度增量先写库。写失败时把增量放回
// 队列并返回错误：调用方（守卫扣减）必须失败而不是按陈旧 DB 值继续判定。
// 重试与首次写入同样幂等（见 flushBatchDeltaOnce）。
// batchFlushLocks 按目标 id 分片串行化整个冲刷流程（摘取→应用→保存/重排）。
// takeUserQuotaDelta 只保证摘取原子：两个并发冲刷如果交错在「A 已摘取、
// 未保存操作」与「B 摘取新到达的增量」之间，各自保存操作时后者会覆盖前者，
// 队列总额与去重令牌对不上，lost-ack 时可能重复扣减。分片锁覆盖整个窗口。
var batchFlushLocks [64]sync.Mutex

func lockBatchFlush(id int) func() {
	mutex := &batchFlushLocks[((id%64)+64)%64]
	mutex.Lock()
	return mutex.Unlock
}

func flushUserQuotaDelta(userId int) error {
	unlock := lockBatchFlush(userId)
	defer unlock()
	delta := takeUserQuotaDelta(userId)
	remaining, err := flushBatchDeltaOnce(BatchUpdateTypeUserQuota, userId, delta)
	if remaining != 0 {
		requeueBatchDelta(BatchUpdateTypeUserQuota, userId, remaining)
	}
	return err
}

// takeTokenQuotaDelta / flushTokenQuotaDelta 与用户侧同构，按令牌 id 定向落盘。
func takeTokenQuotaDelta(tokenId int) int {
	batchUpdateLocks[BatchUpdateTypeTokenQuota].Lock()
	defer batchUpdateLocks[BatchUpdateTypeTokenQuota].Unlock()
	delta := batchUpdateStores[BatchUpdateTypeTokenQuota][tokenId]
	delete(batchUpdateStores[BatchUpdateTypeTokenQuota], tokenId)
	return delta
}

func flushTokenQuotaDelta(tokenId int) error {
	unlock := lockBatchFlush(tokenId)
	defer unlock()
	delta := takeTokenQuotaDelta(tokenId)
	remaining, err := flushBatchDeltaOnce(BatchUpdateTypeTokenQuota, tokenId, delta)
	if remaining != 0 {
		requeueBatchDelta(BatchUpdateTypeTokenQuota, tokenId, remaining)
	}
	return err
}

func RecordExist(err error) (bool, error) {
	if err == nil {
		return true, nil
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	return false, err
}

func shouldUpdateRedis(fromDB bool, err error) bool {
	return common.RedisEnabled && fromDB && err == nil
}
