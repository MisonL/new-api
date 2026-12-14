package model

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// Model.Insert 先把记录 Create 进库（GORM 对 status/sync_official 的零值套用
// default:1），再用第二条 UPDATE 写回真实的 0。两步不在同一事务里时，第二步
// 失败会留下一条默认启用、参与官方同步的半成品行：管理员看到接口报错，却不知
// 道模型已经被创建。这里注入一次更新失败，断言创建被整体回滚。
func TestModelInsertRollsBackWhenStatusWriteBackFails(t *testing.T) {
	db := openTestDB(t, &Model{})
	previousDB := DB
	DB = db
	t.Cleanup(func() { DB = previousDB })

	callbackName := "test:fail_model_status_writeback"
	require.NoError(t, DB.Callback().Update().Before("gorm:update").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "models" {
			tx.AddError(errors.New("injected models update failure"))
		}
	}))
	t.Cleanup(func() { _ = DB.Callback().Update().Remove(callbackName) })

	mi := &Model{ModelName: "tx-probe-model", Status: 0, SyncOfficial: 0}
	err := mi.Insert()
	require.Error(t, err, "状态回写失败必须向调用方报错")

	var count int64
	require.NoError(t, DB.Model(&Model{}).Where("model_name = ?", "tx-probe-model").Count(&count).Error)
	require.Zero(t, count, "状态回写失败时创建必须回滚，不能留下默认启用的半成品行")
}
