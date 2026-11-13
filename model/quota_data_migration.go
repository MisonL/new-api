package model

import (
	"fmt"
	"strings"

	"gorm.io/gorm"
)

// quotaDataBucketIndex is the unique index that makes one hourly dashboard
// bucket a single row. Before it existed, the flush path did "select then
// insert": two processes flushing the same bucket concurrently both saw no
// row and both inserted, and every later UPDATE matched both rows, doubling
// the dashboard numbers.
const quotaDataBucketIndex = "uk_qdt_bucket"

// migrateQuotaDataUniqueIndex merges pre-existing duplicate buckets and then
// creates the unique index. A deployment that has been running without the
// index may already hold duplicates; creating the index on that data would
// fail and abort startup, so the duplicates are summed into the oldest row
// first.
func migrateQuotaDataUniqueIndex() error {
	return migrateQuotaDataUniqueIndexWithExecutor(gormPrefillGroupMigrationExecutor{db: DB})
}

// migrateQuotaDataUniqueIndexWithExecutor 在传入执行器指向的库上完成"先合并
// 重复桶、再建唯一索引"。所有读写都必须走 executor.DB()：写死全局 DB 时，
// 传入替身或另一个库就会改错库——目标库的重复桶没被合并，随后的建索引必然
// 失败，而全局库里无关的行反而被改写。
func migrateQuotaDataUniqueIndexWithExecutor(executor prefillGroupMigrationExecutor) error {
	if !executor.HasTable(&QuotaData{}) {
		return executor.AutoMigrate(&QuotaData{})
	}

	db := executor.DB()

	// 存量库上的唯一索引不能交给 AutoMigrate：它对缺失索引发的是普通
	// CREATE INDEX，PostgreSQL 上整条语句期间持写锁，十 GB 级的聚合表上
	// 启动迁移即一次写阻塞。这里先按索引的最终状态判断，再按方言建索引：
	// PostgreSQL 用 CREATE UNIQUE INDEX CONCURRENTLY，其余交给 migrator。
	// INVALID 索引（并发建索引中途失败的残留）不承载约束，必须重建。
	state, err := lookupIndexState(db, "quota_data", quotaDataBucketIndex)
	if err != nil {
		return fmt.Errorf("failed to inspect quota_data unique index: %w", err)
	}
	if state.exists && state.valid {
		return executor.AutoMigrate(&QuotaData{})
	}

	// 合并查询读取全部模型列。旧库可能还没有 token_used（晚于本迁移引入的
	// 模型版本），缺列会让合并直接报错、InitDB 中断，而补列的 AutoMigrate
	// 排在所有合并之后，永远执行不到。先按需补列，再扫描合并。
	for _, column := range []string{"user_id", "username", "model_name", "created_at", "token_used", "count", "quota"} {
		if executor.HasColumn(&QuotaData{}, column) {
			continue
		}
		if err := executor.AddColumn(&QuotaData{}, column); err != nil {
			return fmt.Errorf("failed to add quota_data.%s: %w", column, err)
		}
	}

	var duplicates []struct {
		UserID    int
		Username  string
		ModelName string
		CreatedAt int64
	}
	query := db.Table("quota_data").
		Select("user_id, username, model_name, created_at").
		Group("user_id, username, model_name, created_at").
		Having("COUNT(*) > 1")
	if err := query.Scan(&duplicates).Error; err != nil {
		return fmt.Errorf("failed to scan duplicate quota_data buckets: %w", err)
	}
	for _, bucket := range duplicates {
		if err := mergeQuotaDataBucket(db, bucket.UserID, bucket.Username, bucket.ModelName, bucket.CreatedAt); err != nil {
			return fmt.Errorf("failed to merge duplicate quota_data bucket (%d,%s,%s,%d): %w",
				bucket.UserID, bucket.Username, bucket.ModelName, bucket.CreatedAt, err)
		}
	}

	// 同名 INVALID 索引还在时 CREATE ... CONCURRENTLY IF NOT EXISTS 会直接
	// 跳过它，唯一约束永远不会生效，因此先清掉残留再重建。
	if state.exists {
		if err := dropQuotaDataBucketIndex(db); err != nil {
			return fmt.Errorf("failed to drop invalid quota_data unique index: %w", err)
		}
	}
	if err := createQuotaDataBucketIndex(db); err != nil {
		return fmt.Errorf("failed to create quota_data unique index: %w", err)
	}
	return executor.AutoMigrate(&QuotaData{})
}

// createQuotaDataBucketIndex 用与模型声明一致的名字、唯一性和列顺序建索引。
//
// PostgreSQL 上用 CREATE INDEX CONCURRENTLY：迁移不阻塞看板写入，也不阻塞
// 线上请求。CONCURRENTLY 不能进事务块、不能被预处理，因此走 Exec 的字面
// SQL；其他方言交给 migrator 的普通 DDL（表里还有重复桶的可能性由调用方
// 先合并消除）。
func createQuotaDataBucketIndex(db *gorm.DB) error {
	stmt := &gorm.Statement{DB: db}
	if err := stmt.Parse(&QuotaData{}); err != nil {
		return err
	}
	index := stmt.Schema.LookIndex(quotaDataBucketIndex)
	if index == nil {
		return fmt.Errorf("quota_data model does not declare index %s", quotaDataBucketIndex)
	}
	if !strings.EqualFold(index.Class, "UNIQUE") {
		// 这里的索引是看板去重的唯一兜底，声明一旦退化成普通索引，重复桶
		// 会重新累积而没有任何报错。
		return fmt.Errorf("index %s must be declared unique, got class %q", quotaDataBucketIndex, index.Class)
	}

	if !isPostgreSQL(db) {
		return db.Migrator().CreateIndex(&QuotaData{}, quotaDataBucketIndex)
	}

	columns := make([]string, 0, len(index.Fields))
	for _, field := range index.Fields {
		if field.Expression != "" {
			return fmt.Errorf("index %s uses an expression the explicit creation path does not support", quotaDataBucketIndex)
		}
		columns = append(columns, quoteIdentifier(field.DBName))
	}

	create := "CREATE " + index.Class + " INDEX CONCURRENTLY IF NOT EXISTS " +
		quoteIdentifier(index.Name) + " ON " + quoteIdentifier(stmt.Table) +
		" (" + strings.Join(columns, ", ") + ")"
	if err := db.Exec(create).Error; err != nil {
		// 多实例同时启动时，同名索引可能刚被另一个实例建完，PostgreSQL 对
		// 并发同名 CREATE INDEX 会报重复键。按最终状态判断：索引存在且可用
		// 就视为成功，其余错误原样返回。
		state, stateErr := lookupIndexState(db, stmt.Table, quotaDataBucketIndex)
		if stateErr == nil && state.exists && state.valid {
			return nil
		}
		return fmt.Errorf("create quota_data unique index concurrently: %w", err)
	}
	return nil
}

// dropQuotaDataBucketIndex 删除残留索引。PostgreSQL 上走 CONCURRENTLY，
// 避免在聚合表上持 ACCESS EXCLUSIVE 锁；其他方言本就不会出现 INVALID
// 索引，普通 DropIndex 即可。
func dropQuotaDataBucketIndex(db *gorm.DB) error {
	if isPostgreSQL(db) {
		return db.Exec("DROP INDEX CONCURRENTLY IF EXISTS " + quoteIdentifier(quotaDataBucketIndex)).Error
	}
	return db.Migrator().DropIndex(&QuotaData{}, quotaDataBucketIndex)
}

// mergeQuotaDataBucket sums every duplicate row of one bucket into the row with
// the smallest id, then deletes the rest.
func mergeQuotaDataBucket(db *gorm.DB, userId int, username, modelName string, createdAt int64) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var rows []QuotaData
		if err := tx.Where("user_id = ? AND username = ? AND model_name = ? AND created_at = ?",
			userId, username, modelName, createdAt).
			Order("id").
			Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) < 2 {
			return nil
		}
		count, quota, tokenUsed := 0, 0, 0
		ids := make([]int, 0, len(rows)-1)
		for index, row := range rows {
			count += row.Count
			quota += row.Quota
			tokenUsed += row.TokenUsed
			if index > 0 {
				ids = append(ids, row.Id)
			}
		}
		if err := tx.Model(&QuotaData{}).Where("id = ?", rows[0].Id).Updates(map[string]interface{}{
			"count":      count,
			"quota":      quota,
			"token_used": tokenUsed,
		}).Error; err != nil {
			return err
		}
		return tx.Where("id IN ?", ids).Delete(&QuotaData{}).Error
	})
}
