// 进度游标是一次性断点续跑的中间态：跑完后没人再读它，也没有别的路径清理，留在
// options 里会让人以为还有一轮没跑完（CR-CODEX-HEADER-PASSTHROUGH-PHASE1-2026-12-20
// §遗留：cursor 选项完成后不清理）。
package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func countCodexPassthroughCursorRows(t *testing.T) int64 {
	t.Helper()
	var count int64
	require.NoError(t, DB.Model(&Option{}).
		Where(KeyColumn()+" = ?", migrationChannelCodexPassthroughCursorOptionKey).Count(&count).Error)
	return count
}

func TestMigrationClearsProgressCursorAfterCompletion(t *testing.T) {
	setupCodexPassthroughMigrationDB(t)
	seedCodexPassthroughMigrationChannel(t, 7, "codex-cli",
		`{"operations":[{"mode":"pass_headers","value":["X-Codex-Turn-Metadata"]}]}`)
	require.NoError(t, saveCodexPassthroughMigrationCursor(3))
	require.EqualValues(t, 1, countCodexPassthroughCursorRows(t))

	report, err := MigrateCodexPassthroughSources(false)
	require.NoError(t, err)
	require.Zero(t, report.Failed)
	require.True(t, CodexPassthroughSourceMigrationCompleted())
	require.Zero(t, countCodexPassthroughCursorRows(t), "完成后进度游标行应被删除")
	require.Zero(t, loadCodexPassthroughMigrationCursor())
}

// 预览与未完成都必须保留游标，否则断点续跑会从头再来一遍。
func TestMigrationDryRunKeepsProgressCursor(t *testing.T) {
	setupCodexPassthroughMigrationDB(t)
	seedCodexPassthroughMigrationChannel(t, 7, "codex-cli",
		`{"operations":[{"mode":"pass_headers","value":["X-Codex-Turn-Metadata"]}]}`)
	require.NoError(t, saveCodexPassthroughMigrationCursor(5))

	report, err := MigrateCodexPassthroughSources(true)
	require.NoError(t, err)
	require.Equal(t, 1, report.Scanned)
	require.False(t, CodexPassthroughSourceMigrationCompleted())
	require.Equal(t, 5, loadCodexPassthroughMigrationCursor(), "dry-run 不得推进或回收游标")
}
