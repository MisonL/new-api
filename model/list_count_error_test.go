package model

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// 列表接口的 total 计数此前用 `_ = query.Count(&total).Error` 吞掉错误：DB
// 超时或连接中断时函数返回 0，接口仍 HTTP 200，分页信息显示 0 条，而随后的
// 取数可能正常返回若干行。计数必须把错误交给调用方，控制器据此返回失败。
//
// 只让聚合查询（dest 为 *int64）失败，列表取数（dest 为切片指针）保持正常，
// 这样签到统计里「取本月记录」先成功、随后的 Count/SUM 才失败，才能证明修复
// 前错误是被吞掉而不是提前返回。
func failAggregateQueriesOnTables(t *testing.T, tables ...string) {
	t.Helper()
	want := make(map[string]struct{}, len(tables))
	for _, table := range tables {
		want[table] = struct{}{}
	}
	callbackName := "test:fail_list_count"
	require.NoError(t, DB.Callback().Query().Before("gorm:query").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement == nil {
			return
		}
		if _, ok := want[tx.Statement.Table]; !ok {
			return
		}
		if _, isAggregate := tx.Statement.Dest.(*int64); isAggregate {
			tx.AddError(errors.New("injected list count failure"))
		}
	}))
	t.Cleanup(func() { _ = DB.Callback().Query().Remove(callbackName) })
}

func TestTaskListCountsPropagateErrors(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&Task{}, &Midjourney{}))
	failAggregateQueriesOnTables(t, "tasks", "midjourneys")

	// 先证明注入确实生效：否则下面的断言会因为注入没命中而空过。
	var probe int64
	require.Error(t, DB.Model(&Task{}).Count(&probe).Error, "聚合查询注入未生效")

	total, err := TaskCountAllTasks(SyncTaskQueryParams{})
	require.Error(t, err, "管理端任务计数失败必须返回错误")
	require.Zero(t, total)

	total, err = TaskCountAllUserTask(9101, SyncTaskQueryParams{})
	require.Error(t, err, "用户任务计数失败必须返回错误")
	require.Zero(t, total)

	total, err = CountAllTasks(TaskQueryParams{})
	require.Error(t, err, "管理端 MJ 计数失败必须返回错误")
	require.Zero(t, total)

	total, err = CountAllUserTask(9101, TaskQueryParams{})
	require.Error(t, err, "用户 MJ 计数失败必须返回错误")
	require.Zero(t, total)
}

func TestCheckinStatsPropagateErrors(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&Checkin{}))
	failAggregateQueriesOnTables(t, "checkins")

	// 列表取数不受注入影响，签到统计不能因为「本月没有记录」提前返回。
	var records []Checkin
	require.NoError(t, DB.Where("user_id = ?", 9101).Find(&records).Error)

	stats, err := GetUserCheckinStats(9101, "2026-11")
	require.Error(t, err, "签到统计查询失败必须返回错误，不能显示 0")
	require.Nil(t, stats)
}
