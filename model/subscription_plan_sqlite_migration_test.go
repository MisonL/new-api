package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// 存量库的 subscription_plans 可能缺少后来新增的 NOT NULL 列。SQLite 拒绝
// 给已有行的表追加无默认值的 NOT NULL 列，迁移必须显式带 DEFAULT，否则服务
// 启动时 InitDB 失败。
func TestEnsureSubscriptionPlanTableSQLiteBackfillsLegacyTable(t *testing.T) {
	previous := DB
	DB = openTestDB(t)
	t.Cleanup(func() { DB = previous })

	// 模拟旧版表结构：只有 id/title，且已有行。
	require.NoError(t, DB.Exec("CREATE TABLE `subscription_plans` (`id` integer PRIMARY KEY AUTOINCREMENT, `title` varchar(128) NOT NULL)").Error)
	require.NoError(t, DB.Exec("INSERT INTO `subscription_plans` (`title`) VALUES ('legacy')").Error)

	require.NoError(t, ensureSubscriptionPlanTableSQLite(), "存量表补列必须成功")

	for _, col := range []string{"price_amount", "duration_value", "custom_seconds", "total_amount", "currency"} {
		require.True(t, DB.Migrator().HasColumn("subscription_plans", col), "缺少列 %s", col)
	}

	var title string
	var price float64
	require.NoError(t, DB.Raw("SELECT `title`, `price_amount` FROM `subscription_plans` LIMIT 1").Row().Scan(&title, &price))
	require.Equal(t, "legacy", title, "既有行不得被破坏")
	require.Zero(t, price, "新列应回填默认值 0")
}
