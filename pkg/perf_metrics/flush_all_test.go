package perfmetrics

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// 定时循环只落已完成的桶；进程关闭时当前桶没有下一次机会。关闭路径必须
// 能显式把当前桶也刷进数据库，否则每次重启丢掉至多一个刷盘周期的样本。
func TestFlushAllPersistsCurrentBucket(t *testing.T) {
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousSQLite := common.UsingSQLite
	common.UsingSQLite = true
	// 每个用例实例用独立 DSN 并在清理时关闭连接：共享缓存的具名内存库
	// 会跨 -count 轮次存活，上一轮落盘的行会让本轮"定时路径不提前落盘"
	// 的断言读到残留数据。
	dsn := fmt.Sprintf("file:perf_metrics_flush_all_%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	model.DB = db
	model.LOG_DB = db
	require.NotEmpty(t, model.KeyColumn(), "group 列名由 KeyColumn 初始化，缺省会让 ON CONFLICT 生成空列")
	require.NoError(t, db.AutoMigrate(&model.PerfMetric{}))
	hotBuckets = &sync.Map{}
	t.Cleanup(func() {
		if sqlDB, closeErr := db.DB(); closeErr == nil {
			_ = sqlDB.Close()
		}
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.UsingSQLite = previousSQLite
		hotBuckets = &sync.Map{}
	})

	bucket := &atomicBucket{}
	bucket.add(Sample{Model: "gpt-test", Group: "default", LatencyMs: 120, Success: true})
	hotBuckets.Store(bucketKey{model: "gpt-test", group: "default", bucketTs: bucketStart(time.Now().Unix())}, bucket)

	// 定时路径只处理已完成的桶：当前桶必须仍留在内存里。
	flushCompletedBuckets()
	var count int64
	require.NoError(t, db.Model(&model.PerfMetric{}).Count(&count).Error)
	require.Zero(t, count, "定时路径不得提前落当前桶")

	FlushAll()

	var rows []model.PerfMetric
	require.NoError(t, db.Find(&rows).Error)
	require.Len(t, rows, 1, "关闭路径必须把当前桶落盘")
	require.EqualValues(t, 1, rows[0].RequestCount)
}
