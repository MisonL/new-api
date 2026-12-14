package model

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// QuotaData 柱状图数据
type QuotaData struct {
	Id        int    `json:"id"`
	UserID    int    `json:"user_id" gorm:"index;index:idx_qdt_user_created_at,priority:1;uniqueIndex:uk_qdt_bucket,priority:1"`
	Username  string `json:"username" gorm:"index:idx_qdt_model_user_name,priority:2;index:idx_qdt_username_created_at,priority:1;size:64;default:'';uniqueIndex:uk_qdt_bucket,priority:2"`
	ModelName string `json:"model_name" gorm:"index:idx_qdt_model_user_name,priority:1;index:idx_qdt_created_model,priority:2;size:64;default:'';uniqueIndex:uk_qdt_bucket,priority:3"`
	CreatedAt int64  `json:"created_at" gorm:"bigint;index:idx_qdt_created_at,priority:2;index:idx_qdt_user_created_at,priority:2;index:idx_qdt_username_created_at,priority:2;index:idx_qdt_created_model,priority:1;uniqueIndex:uk_qdt_bucket,priority:4"`
	TokenUsed int    `json:"token_used" gorm:"default:0"`
	Count     int    `json:"count" gorm:"default:0"`
	Quota     int    `json:"quota" gorm:"default:0"`
}

// ChannelQuotaData represents dashboard chart data aggregated by channel and hour bucket.
type ChannelQuotaData struct {
	ChannelId   int    `json:"channel_id" gorm:"column:channel_id"`
	ChannelName string `json:"channel_name" gorm:"-"`
	CreatedAt   int64  `json:"created_at" gorm:"column:created_at"`
	TokenUsed   int    `json:"token_used" gorm:"column:token_used"`
	Count       int    `json:"count" gorm:"column:count"`
	Quota       int    `json:"quota" gorm:"column:quota"`
}

const (
	DashboardTimeHour = "hour"
	DashboardTimeDay  = "day"
	DashboardTimeWeek = "week"

	dashboardDayGranularityThresholdSeconds  int64 = 7 * 24 * 60 * 60
	dashboardWeekGranularityThresholdSeconds int64 = 90 * 24 * 60 * 60
	dashboardPostgresWorkMem                       = "64MB"
)

// NormalizeDashboardTimeGranularity keeps dashboard aggregation inputs bounded.
func NormalizeDashboardTimeGranularity(defaultTime string) string {
	switch defaultTime {
	case DashboardTimeDay, DashboardTimeWeek:
		return defaultTime
	default:
		return DashboardTimeHour
	}
}

// NormalizeDashboardTimeGranularityForRange prevents large custom ranges from returning too many chart buckets.
func NormalizeDashboardTimeGranularityForRange(defaultTime string, startTime int64, endTime int64) string {
	normalizedTime := NormalizeDashboardTimeGranularity(defaultTime)
	if endTime <= startTime {
		return normalizedTime
	}

	rangeSeconds := endTime - startTime
	if rangeSeconds > dashboardWeekGranularityThresholdSeconds {
		return DashboardTimeWeek
	}
	if rangeSeconds > dashboardDayGranularityThresholdSeconds && normalizedTime == DashboardTimeHour {
		return DashboardTimeDay
	}
	return normalizedTime
}

func dashboardGranularitySeconds(defaultTime string) int64 {
	switch NormalizeDashboardTimeGranularity(defaultTime) {
	case DashboardTimeDay:
		return 86400
	case DashboardTimeWeek:
		return 604800
	default:
		return 3600
	}
}

func getDashboardBucketExpression(db *gorm.DB, column string, defaultTime string) string {
	seconds := dashboardGranularitySeconds(defaultTime)
	switch db.Dialector.Name() {
	case common.DatabaseTypePostgreSQL:
		return fmt.Sprintf("((%s / %d) * %d)", column, seconds, seconds)
	case common.DatabaseTypeMySQL:
		return fmt.Sprintf("CAST(FLOOR(%s / %d) * %d AS SIGNED)", column, seconds, seconds)
	default:
		return fmt.Sprintf("CAST(%s / %d AS INTEGER) * %d", column, seconds, seconds)
	}
}

func runDashboardAggregateQuery(db *gorm.DB, scan func(*gorm.DB) error) error {
	if db.Dialector.Name() != common.DatabaseTypePostgreSQL {
		return scan(db)
	}

	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SET LOCAL work_mem = '" + dashboardPostgresWorkMem + "'").Error; err != nil {
			return err
		}
		return scan(tx)
	})
}

func UpdateQuotaData() {
	for {
		if common.DataExportEnabled.Load() {
			common.SysLog("正在更新数据看板数据...")
			common.RunMaintenanceTickSafely("quota data flush", SaveQuotaDataCache)
		}
		time.Sleep(time.Duration(common.DataExportInterval) * time.Minute)
	}
}

var CacheQuotaData = make(map[quotaDataBucketKey]*QuotaData)
var CacheQuotaDataLock = sync.Mutex{}

// QuotaDataFlushBatch 记录一次看板刷盘批次是否已经提交。
//
// 刷盘是 SQL 层加法，写请求可能已经在数据库提交成功、客户端却只收到错误
// （连接中断、超时丢应答）。按旧逻辑这些条目会留在缓存里，下次重试把同一
// 笔用量再累加一遍。每次刷盘带一个唯一批次号，批号行与累加在同一事务里
// 写入：重试时批号已存在说明该批已经提交过，直接跳过累加。
type QuotaDataFlushBatch struct {
	Id           string `json:"id" gorm:"primaryKey;size:64"`
	AttemptToken string `json:"attempt_token" gorm:"size:64"`
	CreatedAt    int64  `json:"created_at" gorm:"bigint;index:idx_qdfb_created_at"`
}

// quotaDataFlushBatch 是待提交的一批桶增量。entries 在入批时从缓存整体
// 摘出，重试期间新产生的用量继续积累在 CacheQuotaData 里，互不干扰。
type quotaDataFlushBatch struct {
	id      string
	entries map[quotaDataBucketKey]*QuotaData
}

const (
	// 批号行只需覆盖紧随其后的重试窗口；进程重启后待重试批次本就不存在。
	quotaDataFlushBatchRetention       = 7 * 24 * time.Hour
	quotaDataFlushBatchCleanupInterval = time.Hour
)

var (
	pendingQuotaDataFlushes        []*quotaDataFlushBatch
	lastQuotaDataFlushBatchCleanup time.Time
	quotaDataFlushBatchCleanupMu   sync.Mutex
)

// quotaDataPendingBatchLimit 是待重试批次数上限。数据库长时间不可用时批次
// 按轮累积，超过上限合并成一批，内存占用收敛到「不同桶的数量」。
const quotaDataPendingBatchLimit = 8

// mergeQuotaDataFlushBatches 把多个待重试批次合并成一批（按桶求和），使用
// 新批号。取舍说明：批号去重能保护 lost-ack 重试不重复累加，合并会丢掉
// 旧批号——若某个被合并的批次其实已在服务端提交且回执丢失，其条目会被
// 再累加一次。看板统计因此可能偏高一次；对比之下，不合并会让内存随失败
// 轮数无界增长直至进程 OOM，统计路径接受前者。
func mergeQuotaDataFlushBatches(batches []*quotaDataFlushBatch) *quotaDataFlushBatch {
	merged := &quotaDataFlushBatch{id: common.GetUUID(), entries: make(map[quotaDataBucketKey]*QuotaData)}
	for _, batch := range batches {
		if batch == nil {
			continue
		}
		for key, entry := range batch.entries {
			if entry == nil {
				continue
			}
			existing, ok := merged.entries[key]
			if !ok {
				copied := *entry
				merged.entries[key] = &copied
				continue
			}
			existing.TokenUsed += entry.TokenUsed
			existing.Count += entry.Count
			existing.Quota += entry.Quota
		}
	}
	return merged
}

// quotaDataBucketKey 用小时桶的四个维度直接做 map key。此前用连字符拼成
// 字符串：用户 foo-bar 的模型 baz 与用户 foo 的模型 bar-baz 生成同一个键，
// 同一刷盘窗口内两笔用量会被并进同一个桶，总额虽在，模型与用户名维度记错。
type quotaDataBucketKey struct {
	userId    int
	username  string
	modelName string
	createdAt int64
}

func logQuotaDataCache(userId int, username string, modelName string, quota int, createdAt int64, tokenUsed int) {
	key := quotaDataBucketKey{userId: userId, username: username, modelName: modelName, createdAt: createdAt}
	quotaData, ok := CacheQuotaData[key]
	if ok {
		quotaData.Count += 1
		quotaData.Quota += quota
		quotaData.TokenUsed += tokenUsed
	} else {
		quotaData = &QuotaData{
			UserID:    userId,
			Username:  username,
			ModelName: modelName,
			CreatedAt: createdAt,
			Count:     1,
			Quota:     quota,
			TokenUsed: tokenUsed,
		}
	}
	CacheQuotaData[key] = quotaData
}

func LogQuotaData(userId int, username string, modelName string, quota int, createdAt int64, tokenUsed int) {
	// 只精确到小时
	createdAt = createdAt - (createdAt % 3600)

	CacheQuotaDataLock.Lock()
	defer CacheQuotaDataLock.Unlock()
	logQuotaDataCache(userId, username, modelName, quota, createdAt, tokenUsed)
}

// SaveQuotaDataCache 把内存里的看板聚合刷进 quota_data。
//
// 只有真正写成功的条目才从缓存移除：这条路径同样是优雅关闭时的最后一次
// 落盘，一次数据库抖动就清空整个缓存会丢掉整窗（默认 5 分钟）的聚合，而且
// 没有任何重试机会。失败的条目保留在缓存里，等下一次定时器或下次关闭重试。
func SaveQuotaDataCache() {
	SaveQuotaDataCacheWithContext(context.Background())
}

// SaveQuotaDataCacheWithContext 与 SaveQuotaDataCache 相同，但用调用方的
// context 约束数据库调用。优雅关闭时给最后一次落盘一个上限：DB 不可用而
// 无限等待，关闭会被外部强杀，缓存同样丢失且没有明确的超时日志；带上限
// 后进程能在窗口内退出，并留下「超时、剩余条目待下次启动重试」的记录。
func SaveQuotaDataCacheWithContext(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	// 锁只保护内存缓存的交换：待写批次整体摘出后立即释放，DB 事务在锁外
	// 执行。此前在持锁期间跑无超时的数据库事务，DB 阻塞会让所有请求侧的
	// LogQuotaData 排队堆积，看板聚合随请求停摆。
	CacheQuotaDataLock.Lock()
	if batch := takeQuotaDataFlushBatchLocked(); batch != nil {
		pendingQuotaDataFlushes = append(pendingQuotaDataFlushes, batch)
	}
	batches := pendingQuotaDataFlushes
	pendingQuotaDataFlushes = nil
	CacheQuotaDataLock.Unlock()

	if len(batches) == 0 {
		return
	}
	savedEntries := 0
	failedEntries := 0
	kept := make([]*quotaDataFlushBatch, 0, len(batches))
	for _, batch := range batches {
		if err := flushQuotaDataBatchWithContext(ctx, batch); err != nil {
			common.SysLog(fmt.Sprintf("保存数据看板数据失败（保留待重试）: %s", err))
			kept = append(kept, batch)
			failedEntries += len(batch.entries)
			continue
		}
		savedEntries += len(batch.entries)
	}
	CacheQuotaDataLock.Lock()
	// 失败的批次放回队首（保持新旧顺序），与本轮进行期间新摘出的批次合并。
	if len(kept) > 0 {
		pendingQuotaDataFlushes = append(kept, pendingQuotaDataFlushes...)
		// 数据库长时间不可用时批次线性累积：超过上限就合并成一批（按桶
		// 求和），内存占用收敛到「不同桶的数量」而不是「失败的轮数」。
		if len(pendingQuotaDataFlushes) > quotaDataPendingBatchLimit {
			pendingQuotaDataFlushes = []*quotaDataFlushBatch{mergeQuotaDataFlushBatches(pendingQuotaDataFlushes)}
		}
	}
	allFlushed := len(pendingQuotaDataFlushes) == 0
	CacheQuotaDataLock.Unlock()
	if allFlushed {
		cleanupQuotaDataFlushBatches(ctx)
	}
	if failedEntries > 0 {
		common.SysLog(fmt.Sprintf("保存数据看板数据部分失败：成功 %d 条，待重试 %d 条", savedEntries, failedEntries))
		return
	}
	common.SysLog(fmt.Sprintf("保存数据看板数据成功，共保存%d条数据", savedEntries))
}

// takeQuotaDataFlushBatchLocked 把当前缓存整体摘成一批待提交增量，并分配
// 批次号。调用方必须持有 CacheQuotaDataLock。
func takeQuotaDataFlushBatchLocked() *quotaDataFlushBatch {
	if len(CacheQuotaData) == 0 {
		return nil
	}
	entries := make(map[quotaDataBucketKey]*QuotaData, len(CacheQuotaData))
	for key, quotaData := range CacheQuotaData {
		entries[key] = quotaData
	}
	CacheQuotaData = make(map[quotaDataBucketKey]*QuotaData)
	return &quotaDataFlushBatch{id: common.GetUUID(), entries: entries}
}

// flushQuotaDataBatchWithContext 在一个事务里写入批次号和全部桶增量。
// 事务提交与应答之间仍可能丢失回执，但批号行与累加同时提交，重试时靠
// 批号已存在判定「这批已经应用过」，不会重复累加。
func flushQuotaDataBatchWithContext(ctx context.Context, batch *quotaDataFlushBatch) error {
	if batch == nil || len(batch.entries) == 0 {
		return nil
	}
	db := DB
	if ctx != nil {
		db = db.WithContext(ctx)
	}
	return db.Transaction(func(tx *gorm.DB) error {
		marker := &QuotaDataFlushBatch{Id: batch.id, AttemptToken: common.GetUUID(), CreatedAt: time.Now().Unix()}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(marker).Error; err != nil {
			return err
		}
		// 是否赢得本批写入权不用 RowsAffected 判定：MySQL 的
		// ON DUPLICATE KEY UPDATE 在 CLIENT_FOUND_ROWS 下把未变化的重复行
		// 报成 1 行影响，判定会静默失效、重试时重复累加。改为回读本次写入
		// 的随机 AttemptToken，只有读到自己的值才应用增量。
		var storedToken string
		if err := tx.Model(&QuotaDataFlushBatch{}).Where("id = ?", batch.id).
			Pluck("attempt_token", &storedToken).Error; err != nil {
			return err
		}
		if storedToken != marker.AttemptToken {
			return nil
		}
		for _, quotaData := range batch.entries {
			if err := upsertQuotaDataTx(tx, quotaData); err != nil {
				return err
			}
		}
		return nil
	})
}

// cleanupQuotaDataFlushBatches 清掉过期批号行。批号只在紧随其后的重试窗口
// 内有用；保留期远大于任何在途重试。调用方持有缓存锁，多实例各自清理
// 自己的批号行不会互相影响。
func cleanupQuotaDataFlushBatches(ctx context.Context) {
	// 并发冲刷都可能在 allFlushed 后进入这里：检查与推进时间戳必须互斥，
	// 否则两个 goroutine 同时通过检查、同时删。
	quotaDataFlushBatchCleanupMu.Lock()
	if !lastQuotaDataFlushBatchCleanup.IsZero() && time.Since(lastQuotaDataFlushBatchCleanup) < quotaDataFlushBatchCleanupInterval {
		quotaDataFlushBatchCleanupMu.Unlock()
		return
	}
	lastQuotaDataFlushBatchCleanup = time.Now()
	quotaDataFlushBatchCleanupMu.Unlock()
	cutoff := time.Now().Add(-quotaDataFlushBatchRetention).Unix()
	db := DB
	if ctx != nil {
		db = db.WithContext(ctx)
	}
	if err := db.Where("created_at < ?", cutoff).Delete(&QuotaDataFlushBatch{}).Error; err != nil {
		common.SysLog(fmt.Sprintf("清理看板刷盘批次记录失败: %s", err))
	}
}

// upsertQuotaData inserts one hourly bucket or, when the bucket row already
// exists, adds the deltas in SQL. The unique index on the bucket columns makes
// this atomic: two processes flushing the same bucket concurrently can no
// longer both take the "row not found" branch and insert duplicate rows.
func upsertQuotaData(quotaData *QuotaData) error {
	return upsertQuotaDataWithContext(context.Background(), quotaData)
}

func upsertQuotaDataWithContext(ctx context.Context, quotaData *QuotaData) error {
	if quotaData == nil {
		return errors.New("quota data is nil")
	}
	db := DB
	if ctx != nil {
		db = db.WithContext(ctx)
	}
	return upsertQuotaDataTx(db, quotaData)
}

func upsertQuotaDataTx(tx *gorm.DB, quotaData *QuotaData) error {
	return tx.Clauses(clause.OnConflict{
		Columns: []clause.Column{
			{Name: "user_id"},
			{Name: "username"},
			{Name: "model_name"},
			{Name: "created_at"},
		},
		DoUpdates: clause.Assignments(map[string]interface{}{
			"count":      gorm.Expr("quota_data.count + ?", quotaData.Count),
			"quota":      gorm.Expr("quota_data.quota + ?", quotaData.Quota),
			"token_used": gorm.Expr("quota_data.token_used + ?", quotaData.TokenUsed),
		}),
	}).Table("quota_data").Create(quotaData).Error
}

func getQuotaDataGroupedByModel(baseQuery *gorm.DB, defaultTime string) (quotaData []*QuotaData, err error) {
	var quotaDatas []*QuotaData
	bucketExpression := getDashboardBucketExpression(DB, "created_at", defaultTime)
	err = runDashboardAggregateQuery(baseQuery, func(tx *gorm.DB) error {
		return tx.Select(
			fmt.Sprintf(
				"model_name, COALESCE(sum(count), 0) as count, COALESCE(sum(quota), 0) as quota, COALESCE(sum(token_used), 0) as token_used, %s as created_at",
				bucketExpression,
			),
		).
			Group(fmt.Sprintf("model_name, %s", bucketExpression)).
			Find(&quotaDatas).Error
	})
	return quotaDatas, err
}

func GetQuotaDataByUsername(username string, startTime int64, endTime int64, defaultTime string) (quotaData []*QuotaData, err error) {
	baseQuery := DB.Table("quota_data").
		Where("username = ? and created_at >= ? and created_at <= ?", username, startTime, endTime)
	return getQuotaDataGroupedByModel(baseQuery, defaultTime)
}

func GetQuotaDataByUserId(userId int, startTime int64, endTime int64, defaultTime string) (quotaData []*QuotaData, err error) {
	baseQuery := DB.Table("quota_data").
		Where("user_id = ? and created_at >= ? and created_at <= ?", userId, startTime, endTime)
	return getQuotaDataGroupedByModel(baseQuery, defaultTime)
}

func GetQuotaDataGroupByUser(startTime int64, endTime int64, defaultTime string) (quotaData []*QuotaData, err error) {
	var quotaDatas []*QuotaData
	bucketExpression := getDashboardBucketExpression(DB, "created_at", defaultTime)
	err = runDashboardAggregateQuery(DB.Table("quota_data"), func(tx *gorm.DB) error {
		return tx.Select(
			fmt.Sprintf(
				"username, %s as created_at, COALESCE(sum(count), 0) as count, COALESCE(sum(quota), 0) as quota, COALESCE(sum(token_used), 0) as token_used",
				bucketExpression,
			),
		).
			Where("created_at >= ? and created_at <= ?", startTime, endTime).
			Group(fmt.Sprintf("username, %s", bucketExpression)).
			Find(&quotaDatas).Error
	})
	return quotaDatas, err
}

func GetAllQuotaDates(startTime int64, endTime int64, username string, defaultTime string) (quotaData []*QuotaData, err error) {
	if username != "" {
		return GetQuotaDataByUsername(username, startTime, endTime, defaultTime)
	}
	baseQuery := DB.Table("quota_data").
		Where("created_at >= ? and created_at <= ?", startTime, endTime)
	return getQuotaDataGroupedByModel(baseQuery, defaultTime)
}

func attachChannelNames(channelData []*ChannelQuotaData) error {
	if len(channelData) == 0 {
		return nil
	}

	channelIds := make(map[int]struct{})
	for _, item := range channelData {
		if item.ChannelId != 0 {
			channelIds[item.ChannelId] = struct{}{}
		}
	}

	if len(channelIds) == 0 {
		return nil
	}

	ids := make([]int, 0, len(channelIds))
	for id := range channelIds {
		ids = append(ids, id)
	}

	channelNames := make(map[int]string, len(ids))
	for _, id := range ids {
		if common.MemoryCacheEnabled {
			if channel, err := CacheGetChannel(id); err == nil && channel != nil {
				channelNames[id] = channel.Name
			}
		}
	}

	if len(channelNames) < len(ids) {
		missingIDs := make([]int, 0, len(ids)-len(channelNames))
		for _, id := range ids {
			if _, ok := channelNames[id]; !ok {
				missingIDs = append(missingIDs, id)
			}
		}
		if len(missingIDs) == 0 {
			goto assignChannelNames
		}
		type channelRow struct {
			Id   int    `gorm:"column:id"`
			Name string `gorm:"column:name"`
		}
		rows := make([]channelRow, 0, len(missingIDs))
		if err := DB.Table("channels").Select("id, name").Where("id IN ?", missingIDs).Find(&rows).Error; err != nil {
			return err
		}
		for _, row := range rows {
			channelNames[row.Id] = row.Name
		}
	}

assignChannelNames:
	for _, item := range channelData {
		if name, ok := channelNames[item.ChannelId]; ok && name != "" {
			item.ChannelName = name
			continue
		}
		if item.ChannelId == 0 {
			continue
		}
		item.ChannelName = fmt.Sprintf("Channel #%d", item.ChannelId)
	}
	return nil
}

// getChannelQuotaData aggregates usage logs by channel and hour bucket for dashboard charts.
func getChannelQuotaData(baseQuery *gorm.DB, defaultTime string) (channelData []*ChannelQuotaData, err error) {
	var channelDatas []*ChannelQuotaData
	bucketExpression := getDashboardBucketExpression(LOG_DB, "created_at", defaultTime)
	err = runDashboardAggregateQuery(baseQuery, func(tx *gorm.DB) error {
		return tx.Select(
			fmt.Sprintf(
				"channel_id, COALESCE(sum(quota), 0) as quota, COALESCE(sum(prompt_tokens), 0) + COALESCE(sum(completion_tokens), 0) as token_used, count(*) as count, %s as created_at",
				bucketExpression,
			),
		).
			Group(fmt.Sprintf("channel_id, %s", bucketExpression)).
			Find(&channelDatas).Error
	})
	if err != nil {
		return nil, err
	}
	if err = attachChannelNames(channelDatas); err != nil {
		return nil, err
	}
	return channelDatas, nil
}

// GetChannelQuotaDataByUsername returns dashboard channel aggregates for the selected admin filter.
func GetChannelQuotaDataByUsername(username string, startTime int64, endTime int64, defaultTime string) (channelData []*ChannelQuotaData, err error) {
	baseQuery := LOG_DB.Table("logs").
		Where("type = ?", LogTypeConsume).
		Where("username = ? AND created_at >= ? AND created_at <= ?", username, startTime, endTime)
	return getChannelQuotaData(baseQuery, defaultTime)
}

// GetChannelQuotaDataByUserId returns dashboard channel aggregates for a single user.
func GetChannelQuotaDataByUserId(userId int, startTime int64, endTime int64, defaultTime string) (channelData []*ChannelQuotaData, err error) {
	baseQuery := LOG_DB.Table("logs").
		Where("type = ?", LogTypeConsume).
		Where("user_id = ? AND created_at >= ? AND created_at <= ?", userId, startTime, endTime)
	return getChannelQuotaData(baseQuery, defaultTime)
}

// GetAllChannelQuotaData returns dashboard channel aggregates across all users or one username.
func GetAllChannelQuotaData(startTime int64, endTime int64, username string, defaultTime string) (channelData []*ChannelQuotaData, err error) {
	if username != "" {
		return GetChannelQuotaDataByUsername(username, startTime, endTime, defaultTime)
	}
	baseQuery := LOG_DB.Table("logs").
		Where("type = ?", LogTypeConsume).
		Where("created_at >= ? AND created_at <= ?", startTime, endTime)
	return getChannelQuotaData(baseQuery, defaultTime)
}
