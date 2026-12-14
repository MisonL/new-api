package model

import (
	"context"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// 批次号去重依赖「冲突时零行影响」：PostgreSQL 的 ON CONFLICT DO NOTHING
// 与 SQLite 语义一致，但不同驱动的 RowsAffected 回报方式必须实测，
// 否则幂等判断在真实库上可能永远成立或永远不成立。
func TestQuotaDataFlushBatchOnPostgres(t *testing.T) {
	dsn := postgresSequenceTestDSN()
	if dsn == "" {
		skipWithoutDSN(t, nil, "三库语义未覆盖，本机无真实数据库")
	}
	schemaName := "quota_data_flush_batch_test_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	rootDB := openPostgresSequenceTestDB(t, dsn)
	require.NoError(t, rootDB.Exec(fmt.Sprintf(`CREATE SCHEMA "%s"`, schemaName)).Error)
	t.Cleanup(func() {
		_ = rootDB.Exec(fmt.Sprintf(`DROP SCHEMA IF EXISTS "%s" CASCADE`, schemaName)).Error
		closeGormDB(rootDB)
	})
	testDB := openPostgresSequenceTestDB(t, postgresDSNWithSearchPath(t, dsn, schemaName))
	setupPostgresSequenceModelDB(t, testDB)
	t.Cleanup(resetQuotaDataFlushState)

	require.NoError(t, migrateQuotaDataUniqueIndex())
	require.NoError(t, testDB.AutoMigrate(&QuotaDataFlushBatch{}))

	batch := &quotaDataFlushBatch{
		id: "pg-batch-once",
		entries: map[quotaDataBucketKey]*QuotaData{
			{userId: 11, username: "u11", modelName: "m11", createdAt: 3600}: {
				UserID: 11, Username: "u11", ModelName: "m11", CreatedAt: 3600, Count: 1, Quota: 10, TokenUsed: 1,
			},
		},
	}
	require.NoError(t, flushQuotaDataBatchWithContext(context.Background(), batch))
	require.NoError(t, flushQuotaDataBatchWithContext(context.Background(), batch))

	var row QuotaData
	require.NoError(t, testDB.Where("user_id = ?", 11).First(&row).Error)
	require.Equal(t, 1, row.Count, "PostgreSQL 上同一批重试不得重复累加")
	require.Equal(t, 10, row.Quota)
}
