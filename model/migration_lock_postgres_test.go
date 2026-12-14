package model

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// 迁移锁在 PostgreSQL 上走 database/sql 的原生 SQL，占位符必须是 $1。
// 写成 ? 时 pgx 会报 "unused argument: 0"，acquireMigrationLock 返回错误，
// runDBMigration 把错误上交 InitDB，进程直接退出——生产 PG 因此起不来。
// 仅在对 NEW_API_TEST_POSTGRES_DSN 指向一次性库时运行。
func TestAcquireMigrationLockOnPostgres(t *testing.T) {
	dsn := os.Getenv("NEW_API_TEST_POSTGRES_DSN")
	if dsn == "" {
		skipWithoutDSN(t, nil, "三库语义未覆盖，本机无真实数据库")
	}
	db, err := gorm.Open(postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true}), &gorm.Config{})
	require.NoError(t, err)

	previous := common.UsingPostgreSQL
	common.UsingPostgreSQL = true
	t.Cleanup(func() { common.UsingPostgreSQL = previous })

	release, acquired, lockErr := acquireMigrationLock(db, "local", false)
	require.NoError(t, lockErr, "PostgreSQL 迁移锁的 SQL 必须能被 pgx 执行")
	require.True(t, acquired)
	require.NotNil(t, release)
	release()

	// 释放后同一进程可以再次拿到锁。
	release2, acquired2, lockErr2 := acquireMigrationLock(db, "local", false)
	require.NoError(t, lockErr2)
	require.True(t, acquired2)
	release2()
}

// 主库与日志库是两个独立库时，两把锁必须互不阻塞：同进程分别获取两者都应
// 成功且可同时持有，从而不存在跨库的环等。仅当 NEW_API_TEST_POSTGRES_DSN
// 与 NEW_API_TEST_POSTGRES_LOG_DSN 指向不同库时运行。
func TestMigrationLockMainAndLogDoNotBlockEachOther(t *testing.T) {
	mainDSN := os.Getenv("NEW_API_TEST_POSTGRES_DSN")
	logDSN := os.Getenv("NEW_API_TEST_POSTGRES_LOG_DSN")
	if mainDSN == "" || logDSN == "" {
		skipWithoutDSN(t, []string{"NEW_API_TEST_POSTGRES_DSN", "NEW_API_TEST_POSTGRES_LOG_DSN"}, "三库语义未覆盖，本机无真实数据库")
	}
	mainDB, err := gorm.Open(postgres.New(postgres.Config{DSN: mainDSN, PreferSimpleProtocol: true}), &gorm.Config{})
	require.NoError(t, err)
	logDB, err := gorm.Open(postgres.New(postgres.Config{DSN: logDSN, PreferSimpleProtocol: true}), &gorm.Config{})
	require.NoError(t, err)

	previous := common.UsingPostgreSQL
	common.UsingPostgreSQL = true
	t.Cleanup(func() { common.UsingPostgreSQL = previous })

	releaseMain, okMain, errMain := acquireMigrationLock(mainDB, mainDSN, false)
	require.NoError(t, errMain)
	require.True(t, okMain)
	// 在持有主库锁的情况下获取日志库锁：若两者共用一把键，这里在单进程内
	// 仍可重入（advisory lock 同会话可重入）；真正保证不同库互不阻塞的是键
	// 不同，已在 TestMigrationLockIsScopedPerDatabase 覆盖。本测试验证真实
	// 执行路径不报错。
	releaseLog, okLog, errLog := acquireMigrationLock(logDB, logDSN, true)
	require.NoError(t, errLog)
	require.True(t, okLog)

	releaseLog()
	releaseMain()
}

// 另一会话持有 advisory lock 时，acquireMigrationLock 必须在
// MIGRATION_LOCK_TIMEOUT_SECONDS 内等待而不是立即返回 acquired=false，
// 对方释放后立刻取得锁。
func TestAcquireMigrationLockOnPostgresWaitsForHolder(t *testing.T) {
	dsn := os.Getenv("NEW_API_TEST_POSTGRES_DSN")
	if dsn == "" {
		skipWithoutDSN(t, nil, "三库语义未覆盖，本机无真实数据库")
	}
	db, err := gorm.Open(postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true}), &gorm.Config{})
	require.NoError(t, err)
	previous := common.UsingPostgreSQL
	common.UsingPostgreSQL = true
	t.Cleanup(func() { common.UsingPostgreSQL = previous })
	require.NoError(t, os.Setenv("MIGRATION_LOCK_TIMEOUT_SECONDS", "10"))
	t.Cleanup(func() { _ = os.Unsetenv("MIGRATION_LOCK_TIMEOUT_SECONDS") })

	key := migrationAdvisoryLockKeyFor("local")
	holder, err := db.DB()
	require.NoError(t, err)
	holderConn, err := holder.Conn(context.Background())
	require.NoError(t, err)
	var held bool
	require.NoError(t, holderConn.QueryRowContext(context.Background(), "SELECT pg_try_advisory_lock($1)", key).Scan(&held))
	require.True(t, held)

	released := make(chan struct{})
	go func() {
		time.Sleep(2 * time.Second)
		var ok bool
		_ = holderConn.QueryRowContext(context.Background(), "SELECT pg_advisory_unlock($1)", key).Scan(&ok)
		close(released)
	}()

	start := time.Now()
	_, acquired, lockErr := acquireMigrationLock(db, "local", false)
	require.NoError(t, lockErr)
	<-released
	require.True(t, acquired, "持锁方释放后必须取得锁")
	require.GreaterOrEqual(t, time.Since(start), time.Second, "必须等待持锁方而不是立即跳过")
}

// 真实 PG 上验证新的超时语义：另一会话持 advisory lock 超过等待上限时，
// runDBMigration 必须返回错误（启动失败），不得在未迁移的库上继续；持锁方
// 释放后重试立即成功。仅在对 NEW_API_TEST_POSTGRES_DSN 指向一次性库时运行。
func TestRunDBMigrationFailsWhenPostgresLockTimesOut(t *testing.T) {
	dsn := os.Getenv("NEW_API_TEST_POSTGRES_DSN")
	if dsn == "" {
		skipWithoutDSN(t, nil, "三库语义未覆盖，本机无真实数据库")
	}
	db, err := gorm.Open(postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true}), &gorm.Config{})
	require.NoError(t, err)
	holderDB, err := gorm.Open(postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true}), &gorm.Config{})
	require.NoError(t, err)

	previous := common.UsingPostgreSQL
	common.UsingPostgreSQL = true
	t.Cleanup(func() { common.UsingPostgreSQL = previous })
	t.Setenv("MIGRATION_LOCK_TIMEOUT_SECONDS", "1")

	release, acquired, lockErr := acquireMigrationLock(holderDB, dsn, false)
	require.NoError(t, lockErr)
	require.True(t, acquired, "前置条件：测试连接应能先取得迁移锁")

	migrateCalled := false
	err = runDBMigration("pg-timeout", db, dsn, false, func() error {
		migrateCalled = true
		return nil
	})
	require.Error(t, err, "持锁方未释放时启动必须失败")
	require.Contains(t, err.Error(), "migration lock")
	require.False(t, migrateCalled, "未取得锁时不得执行迁移")

	release()
	err = runDBMigration("pg-retry", db, dsn, false, func() error {
		migrateCalled = true
		return nil
	})
	require.NoError(t, err, "持锁方释放后重试必须成功")
	require.True(t, migrateCalled)
}
