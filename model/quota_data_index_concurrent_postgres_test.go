package model

import (
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// quota_data 是看板的聚合表，长期部署可达数百万行。旧实现把唯一索引留给
// AutoMigrate：gorm 对缺失索引发的是普通 CREATE INDEX，PostgreSQL 上整条
// 语句期间持写锁，启动迁移即一次写阻塞。判据与 logs 索引一致：只有并发
// 形式才会在事务块里失败。
func TestQuotaDataUniqueIndexCreationIsConcurrentOnPostgres(t *testing.T) {
	dsn := postgresSequenceTestDSN()
	if dsn == "" {
		t.Skip("set NEW_API_POSTGRES_TEST_DSN or POSTGRES_TEST_DSN to run the PostgreSQL concurrent index test")
	}

	db, cleanup := openBareQuotaDataSchema(t, dsn, "quota_data_index_test_")
	defer cleanup()

	err := db.Transaction(func(tx *gorm.DB) error {
		return migrateQuotaDataUniqueIndexWithExecutor(gormPrefillGroupMigrationExecutor{db: tx})
	})
	require.ErrorContains(t, err, "CONCURRENTLY",
		"the unique index must be created with CREATE INDEX CONCURRENTLY; only the concurrent form fails inside a transaction")

	state, err := lookupIndexState(db, "quota_data", quotaDataBucketIndex)
	require.NoError(t, err)
	require.False(t, state.exists, "the failed in-transaction attempt must not leave the index behind")

	require.NoError(t, migrateQuotaDataUniqueIndexWithExecutor(gormPrefillGroupMigrationExecutor{db: db}),
		"the real startup path (outside a transaction) must succeed")
	state, err = lookupIndexState(db, "quota_data", quotaDataBucketIndex)
	require.NoError(t, err)
	require.True(t, state.exists)
	require.True(t, state.valid)
	require.Equal(t, []string{"user_id", "username", "model_name", "created_at"}, state.columns,
		"the index must be built with the declared columns in priority order")

	// 唯一约束必须真正生效：同一小时桶的第二次插入要被数据库拒绝。
	require.NoError(t, db.Exec(
		"INSERT INTO quota_data (user_id, username, model_name, created_at) VALUES (1, 'u', 'm', 3600)").Error)
	require.Error(t, db.Exec(
		"INSERT INTO quota_data (user_id, username, model_name, created_at) VALUES (1, 'u', 'm', 3600)").Error,
		"duplicate buckets must be rejected by the unique index")

	// 索引已有效时再次迁移必须是幂等的空操作。
	require.NoError(t, migrateQuotaDataUniqueIndexWithExecutor(gormPrefillGroupMigrationExecutor{db: db}))
}

// openBareQuotaDataSchema 建一个只有 quota_data 表、没有任何索引的临时
// schema：gorm 的 CreateTable 会连索引一起建，那样就分不清索引是哪条路径
// 建的。
func openBareQuotaDataSchema(t *testing.T, dsn string, prefix string) (*gorm.DB, func()) {
	t.Helper()

	schemaName := prefix + strconv.FormatInt(time.Now().UnixNano(), 10)
	rootDB := openPostgresSequenceTestDB(t, dsn)
	require.NoError(t, rootDB.Exec(fmt.Sprintf(`CREATE SCHEMA "%s"`, schemaName)).Error)

	db := openPostgresSequenceTestDB(t, postgresDSNWithSearchPath(t, dsn, schemaName))
	require.NoError(t, db.Exec(`CREATE TABLE quota_data (
		id bigserial PRIMARY KEY,
		user_id bigint,
		username varchar(64) DEFAULT '',
		model_name varchar(64) DEFAULT '',
		created_at bigint,
		count bigint DEFAULT 0,
		quota bigint DEFAULT 0,
		token_used bigint DEFAULT 0
	)`).Error)

	return db, func() {
		closeGormDB(db)
		_ = rootDB.Exec(fmt.Sprintf(`DROP SCHEMA IF EXISTS "%s" CASCADE`, schemaName)).Error
		closeGormDB(rootDB)
	}
}
