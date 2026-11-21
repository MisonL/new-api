package model

import (
	"fmt"
	"time"
)

// 软删除表用 composite unique (name, deleted_at) 对未删除行不约束：
// SQL 里 NULL 互不相等，两行 name 相同、deleted_at 均为 NULL 时索引判定
// 不冲突。PostgreSQL/SQLite 通过 where:deleted_at IS NULL 生成部分唯一索引
// 即可；MySQL 没有部分索引，用生成列 active_xxx_name（删除后坍缩为 NULL）
// 并在其上建 UNIQUE，恢复"未删除行内唯一"。
//
// 下面两个迁移沿用 prefill_groups 的同一套执行器接口与分支结构。

const (
	modelActiveNameColumn  = "active_model_name"
	modelMetaTable         = "models"
	modelMetaNameIndex     = "uk_model_name"
	vendorActiveNameColumn = "active_vendor_name"
	vendorMetaTable        = "vendors"
	vendorMetaNameIndex    = "uk_vendor_name"
)

// modelMetaColumns lists the table's ordinary columns in creation order so a
// pre-existing table can be brought up to date without a second AutoMigrate.
// 新增列必须同步加到这里：MySQL 分支不会调用 AutoMigrate，缺列的既有表
// 只能靠这份清单补齐。modelMetaColumnsIsCurrent 用例把它与 Model 对齐。
var modelMetaColumns = []string{
	"model_name",
	"description",
	"icon",
	"tags",
	"vendor_id",
	"endpoints",
	"status",
	"sync_official",
	"created_time",
	"updated_time",
	"deleted_at",
	"name_rule",
}

var vendorMetaColumns = []string{
	"name",
	"description",
	"icon",
	"status",
	"created_time",
	"updated_time",
	"deleted_at",
}

func migrateModelMetaUniqueIndex() error {
	dialect := ""
	if DB != nil && DB.Dialector != nil {
		dialect = DB.Dialector.Name()
	}
	return migrateSoftDeleteUniqueIndexWithExecutor(
		gormPrefillGroupMigrationExecutor{db: DB},
		dialect,
		&Model{},
		modelMetaTable,
		modelMetaNameIndex,
		modelActiveNameColumn,
		"model_name",
		modelMetaColumns,
		128,
	)
}

func migrateVendorMetaUniqueIndex() error {
	dialect := ""
	if DB != nil && DB.Dialector != nil {
		dialect = DB.Dialector.Name()
	}
	return migrateSoftDeleteUniqueIndexWithExecutor(
		gormPrefillGroupMigrationExecutor{db: DB},
		dialect,
		&Vendor{},
		vendorMetaTable,
		vendorMetaNameIndex,
		vendorActiveNameColumn,
		"name",
		vendorMetaColumns,
		128,
	)
}

// mergeDuplicateLiveRows软删除同名的重复未删除行，只保留 id最大的一条。
//
// 旧版本没有部分唯一索引，并发写入可能已经落下同名未删除行；升级时直接
// 建唯一索引会失败，让进程启动直接失败。保留最新一行与「最后一次写入
// 生效」一致，其余只软删除、不硬删，数据仍可找回。
func mergeDuplicateLiveRows(executor prefillGroupMigrationExecutor, table, sourceColumn string) error {
	db := executor.DB()
	if db == nil {
		return nil
	}
	var duplicates []struct {
		Name  string
		MaxId int64
	}
	if err := db.Table(table).
		Select(sourceColumn + " AS name, MAX(id) AS max_id").
		Where("deleted_at IS NULL").
		Group(sourceColumn).
		Having("COUNT(*) >1").
		Scan(&duplicates).Error; err != nil {
		return fmt.Errorf("failed to scan duplicate %s rows: %w", table, err)
	}
	for _, duplicate := range duplicates {
		if err := db.Table(table).
			Where(sourceColumn+" = ? AND deleted_at IS NULL AND id <> ?", duplicate.Name, duplicate.MaxId).
			UpdateColumn("deleted_at", time.Now()).Error; err != nil {
			return fmt.Errorf("failed to soft-delete duplicate %s row %q: %w", table, duplicate.Name, err)
		}
	}
	return nil
}

// migrateSoftDeleteUniqueIndexWithExecutor brings a soft-deleted table's name
// uniqueness to "unique among live rows" on all three dialects.
func migrateSoftDeleteUniqueIndexWithExecutor(
	executor prefillGroupMigrationExecutor,
	dialect string,
	model interface{},
	table string,
	indexName string,
	activeColumn string,
	sourceColumn string,
	columns []string,
	maxLen int,
) error {
	if !executor.HasTable(model) {
		if err := executor.AutoMigrate(model); err != nil {
			return err
		}
		// PG/SQLite 的驱动把 where 条件写进 DDL，建表即得部分唯一索引；
		// MySQL 必须继续走生成列分支。
		if dialect != "mysql" {
			return nil
		}
	}

	if dialect != "mysql" {
		// 非 MySQL：确保表结构里有模型声明的部分唯一索引。AutoMigrate 会
		// 按 gorm tag 的 where 条件重建索引。
		//索引尚不存在时，存量表可能有旧版本并发写入留下的同名未删除行，
		//必须先合并，否则建唯一索引失败会让启动直接失败。
		if !executor.HasIndex(model, indexName) {
			if err := mergeDuplicateLiveRows(executor, table, sourceColumn); err != nil {
				return err
			}
		}
		if err := executor.AutoMigrate(model); err != nil {
			return err
		}
		return dropLegacySoftDeleteUniqueIndex(executor, dialect, model, table, indexName+"_delete_at")
	}

	// 不能在这里再调一次 AutoMigrate：表已存在时 gorm 会进入
	// MigrateColumnUnique，把 name 列上的唯一索引误认成约束并尝试删除。
	for _, column := range columns {
		if executor.HasColumn(model, column) {
			continue
		}
		if err := executor.AddColumn(model, column); err != nil {
			return fmt.Errorf("failed to add %s.%s: %w", table, column, err)
		}
	}

	hasActive, err := executor.TableHasColumn(table, activeColumn)
	if err != nil {
		return fmt.Errorf("failed to inspect %s.%s: %w", table, activeColumn, err)
	}
	if !hasActive {
		if err := executor.Exec(fmt.Sprintf(
			"ALTER TABLE `%s` ADD COLUMN `%s` varchar(%d) GENERATED ALWAYS AS (IF(`deleted_at` IS NULL, `%s`, NULL)) STORED",
			table, activeColumn, maxLen, sourceColumn,
		)); err != nil {
			return fmt.Errorf("failed to add %s.%s: %w", table, activeColumn, err)
		}
	}

	covers, err := executor.IndexCoversColumn(table, indexName, activeColumn)
	if err != nil {
		return fmt.Errorf("failed to inspect %s index %s: %w", table, indexName, err)
	}
	if !covers {
		//建唯一索引前先合并同名未删除行：旧库没有这个约束，同名行会让
		// CREATE UNIQUE INDEX失败并让启动失败。
		if err := mergeDuplicateLiveRows(executor, table, sourceColumn); err != nil {
			return err
		}
		if executor.HasIndex(model, indexName) {
			if err := executor.Exec("ALTER TABLE `" + table + "` DROP INDEX `" + indexName + "`"); err != nil {
				return fmt.Errorf("failed to drop degraded %s index %s: %w", table, indexName, err)
			}
		}
		if err := executor.Exec("CREATE UNIQUE INDEX `" + indexName + "` ON `" + table + "` (`" + activeColumn + "`)"); err != nil {
			return fmt.Errorf("failed to create %s unique index on %s: %w", table, activeColumn, err)
		}
	}
	return dropLegacySoftDeleteUniqueIndex(executor, dialect, model, table, indexName+"_delete_at")
}

// dropLegacySoftDeleteUniqueIndex 删除软删除表上旧的复合唯一索引
// (name, deleted_at)。该索引对未删除行没有约束力：SQL 里 NULL 互不相等，
// 两行同名、deleted_at 均为 NULL 时不冲突；它只白白增加每次写入的维护开销，
// 并在两行软删除时间戳相同时错误地阻止同名重建。改为部分唯一索引后就该清掉，
// 否则旧库升级后它会一直留着。索引不存在时是空操作。
func dropLegacySoftDeleteUniqueIndex(executor prefillGroupMigrationExecutor, dialect string, model interface{}, table, indexName string) error {
	if !executor.HasIndex(model, indexName) {
		return nil
	}
	stmt := fmt.Sprintf("DROP INDEX IF EXISTS \"%s\"", indexName)
	if dialect == "mysql" {
		stmt = fmt.Sprintf("ALTER TABLE `%s` DROP INDEX `%s`", table, indexName)
	}
	if err := executor.Exec(stmt); err != nil {
		return fmt.Errorf("failed to drop legacy %s index %s: %w", table, indexName, err)
	}
	return nil
}
