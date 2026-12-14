package model

import (
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// InsertWithTx 的两条语句必须同进同退：第二步失败时半成品行会让模型以
// 默认 status/sync_official 留在库里。
func TestModelInsertWithTxRollsBackOnStatusWriteFailure(t *testing.T) {
	previousDB := DB
	DB = openTestDB(t, &Model{})
	t.Cleanup(func() { DB = previousDB })

	require.NoError(t, DB.Create(&Model{Id: 6001, ModelName: "existing", Status: 1, SyncOfficial: 1}).Error)

	mi := &Model{Id: 6001, ModelName: "half-created", Status: 0, SyncOfficial: 1}
	err := DB.Transaction(func(tx *gorm.DB) error { return mi.InsertWithTx(tx) })
	require.Error(t, err)

	var count int64
	require.NoError(t, DB.Model(&Model{}).Where("model_name = ?", "half-created").Count(&count).Error)
	require.Zero(t, count)
}
