package model

import (
	"fmt"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func migrationTimeoutTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	return db
}

// 另一个 master 超过等待上限仍持锁时，本进程不能假定迁移已完成就启动服务：
// 在未迁移的 schema 上服务会产生列缺失类运行时错误。必须让启动失败，由编排
// 层重试；持锁方崩溃时连接关闭、锁随之释放，重试即可成功。
func TestRunDBMigrationFailsWhenLockRemainsHeld(t *testing.T) {
	if !common.UsingSQLite {
		t.Skip("migration lock test currently only exercises the SQLite path")
	}
	db := migrationTimeoutTestDB(t)

	// 模拟另一个 master 持有迁移锁（SQLite 进程内锁）。
	require.True(t, migrateSQLiteLock.TryLock())
	t.Cleanup(func() { migrateSQLiteLock.Unlock() })

	migrateCalled := false
	err := runDBMigration("timeout", db, "local", false, func() error {
		migrateCalled = true
		return nil
	})

	require.Error(t, err, "锁被占用时迁移与启动必须失败，而不是跳过")
	require.Contains(t, err.Error(), "migration lock")
	require.False(t, migrateCalled, "未取得锁时不得执行迁移")
}

// 对照：锁空闲时迁移照常执行并成功。
func TestRunDBMigrationSucceedsWhenLockFree(t *testing.T) {
	if !common.UsingSQLite {
		t.Skip("migration lock test currently only exercises the SQLite path")
	}
	db := migrationTimeoutTestDB(t)

	migrateCalled := false
	err := runDBMigration("free", db, "local", false, func() error {
		migrateCalled = true
		return nil
	})
	require.NoError(t, err)
	require.True(t, migrateCalled)
}
