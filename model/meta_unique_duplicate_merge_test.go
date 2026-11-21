package model

import (
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// legacyModelMetaRow建出「没有唯一索引的旧版 models表」，用于模拟升级前
// 已经存在的同名未删除行。
type legacyModelMetaRow struct {
	Id        int
	ModelName string `gorm:"column:model_name;size:128;not null"`
	DeletedAt gorm.DeletedAt
}

func (legacyModelMetaRow) TableName() string { return "models" }

// 旧版本没有部分唯一索引，并发写入可能已经落下同名未删除行。升级时直接
// 建唯一索引会失败并让进程启动失败；迁移必须先合并重复行。
func TestMigrateModelMetaUniqueIndexMergesDuplicateLiveRows(t *testing.T) {
	db := openTestDB(t, &legacyModelMetaRow{})
	previous := DB
	DB = db
	t.Cleanup(func() { DB = previous })

	require.False(t, db.Migrator().HasIndex(&Model{}, modelMetaNameIndex),
		"前置：旧表没有新的部分唯一索引")
	require.NoError(t, db.Exec(
		`INSERT INTO models (model_name) VALUES ('dup-model'), ('dup-model'), ('unique-model')`).Error)

	require.NoError(t, migrateModelMetaUniqueIndex())

	var live int64
	require.NoError(t, db.Table("models").
		Where("model_name = ? AND deleted_at IS NULL", "dup-model").Count(&live).Error)
	require.Equal(t, int64(1), live, "同名未删除行必须合并到一行")

	var kept struct{ Id int }
	require.NoError(t, db.Table("models").Select("id").
		Where("model_name = ? AND deleted_at IS NULL", "dup-model").Scan(&kept).Error)
	var maxId int
	require.NoError(t, db.Table("models").Select("MAX(id)").
		Where("model_name = ?", "dup-model").Scan(&maxId).Error)
	require.Equal(t, maxId, kept.Id, "保留 id最大的一行")
	require.True(t, db.Migrator().HasIndex(&Model{}, modelMetaNameIndex))
}
