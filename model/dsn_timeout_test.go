package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// 数据库 DSN 必须带连接建立超时：驱动默认无超时，DB 网络黑洞时每个连接
// 建立都无界挂起。回归点：旧实现只在 MySQL 分支补 parseTime，两个分支
// 都没有任何超时参数。
func TestEnsureMySQLDialTimeout(t *testing.T) {
	require.Equal(t,
		"user:pass@tcp(db:3306)/new-api?timeout=10s",
		ensureMySQLDialTimeout("user:pass@tcp(db:3306)/new-api"))
	require.Equal(t,
		"user:pass@tcp(db:3306)/new-api?parseTime=true&timeout=10s",
		ensureMySQLDialTimeout("user:pass@tcp(db:3306)/new-api?parseTime=true"))
	require.Equal(t,
		"user:pa?ss@tcp(db:3306)/db?charset=utf8&timeout=10s",
		ensureMySQLDialTimeout("user:pa?ss@tcp(db:3306)/db?charset=utf8"),
		"密码里的 '?' 不得被当成分隔符")
	require.Equal(t,
		"user:pass@tcp(db:3306)/new-api?timeout=3s",
		ensureMySQLDialTimeout("user:pass@tcp(db:3306)/new-api?timeout=3s"),
		"显式配置不得覆盖")
}

func TestEnsurePostgresConnectTimeout(t *testing.T) {
	require.Equal(t,
		"postgres://user:pass@db:5432/new-api?connect_timeout=10&sslmode=disable",
		ensurePostgresConnectTimeout("postgres://user:pass@db:5432/new-api?sslmode=disable"))
	// 无查询串的 DSN：参数必须作为查询串追加，不能粘进库名（曾导致启动失败）。
	require.Equal(t,
		"postgres://user:pass@db:5432/new-api?connect_timeout=10",
		ensurePostgresConnectTimeout("postgres://user:pass@db:5432/new-api"))
	require.Equal(t,
		"postgres://user:pass@db:5432/new-api?connect_timeout=3",
		ensurePostgresConnectTimeout("postgres://user:pass@db:5432/new-api?connect_timeout=3"),
		"显式配置不得覆盖")
}
