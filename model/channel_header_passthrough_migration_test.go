package model

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/stretchr/testify/require"
)

func setupCodexPassthroughMigrationDB(t *testing.T) {
	t.Helper()
	previousDB := DB
	previousLogDB := LOG_DB
	db := openTestDB(t, &Channel{}, &Option{}, &ChannelParamOverrideSnapshot{})
	DB = db
	LOG_DB = db
	t.Cleanup(func() {
		DB = previousDB
		LOG_DB = previousLogDB
	})
}

func codexPassthroughMigrationStrategyJSON(t *testing.T, profileID string) string {
	t.Helper()
	raw, err := common.Marshal(dto.ChannelOtherSettings{
		HeaderProfileStrategy: &dto.HeaderProfileStrategy{
			Enabled:            true,
			Mode:               dto.HeaderProfileModeFixed,
			SelectedProfileIDs: []string{profileID},
		},
	})
	require.NoError(t, err)
	return string(raw)
}

func parseParamOverrideForTest(t *testing.T, raw *string) map[string]interface{} {
	t.Helper()
	parsed := map[string]interface{}{}
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return parsed
	}
	require.NoError(t, common.UnmarshalJsonStr(*raw, &parsed))
	return parsed
}

func passHeaderNameSetForTest(t *testing.T, raw *string) map[string]struct{} {
	t.Helper()
	operations, ok := relaycommon.ParseParamOperations(parseParamOverrideForTest(t, raw))
	require.True(t, ok)
	names := map[string]struct{}{}
	for _, operation := range operations {
		if !strings.EqualFold(strings.TrimSpace(operation.Mode), "pass_headers") {
			continue
		}
		parsed, err := relaycommon.ParseHeaderPassThroughNames(operation.Value)
		require.NoError(t, err)
		for _, name := range parsed {
			names[name] = struct{}{}
		}
	}
	return names
}

func seedCodexPassthroughMigrationChannel(t *testing.T, id int, profileID string, paramOverride string) *Channel {
	t.Helper()
	override := paramOverride
	channel := &Channel{
		Id:            id,
		Name:          "codex-passthrough-migration",
		Key:           "sk-migration",
		Type:          1,
		Status:        common.ChannelStatusEnabled,
		OtherSettings: codexPassthroughMigrationStrategyJSON(t, profileID),
		ParamOverride: &override,
	}
	require.NoError(t, DB.Create(channel).Error)
	return channel
}

// 混合操作按头名归属拆成 template 与 manual 两条：template 在前，两条都保留
// keep_origin 等非来源字段，头名不增不减（spec §5.10）。
func TestMigrationSplitsMixedOperationIntoTemplateAndManual(t *testing.T) {
	setupCodexPassthroughMigrationDB(t)
	seedCodexPassthroughMigrationChannel(t, 1, "codex-cli",
		`{"operations":[{"mode":"pass_headers","value":["X-Custom-Trace","X-Codex-Turn-Metadata"],"keep_origin":true}]}`)

	report, err := MigrateCodexPassthroughSources(false)
	require.NoError(t, err)
	require.Equal(t, 1, report.Scanned)
	require.Equal(t, 1, report.Updated)
	require.Equal(t, 1, report.Split)
	require.Equal(t, 1, report.Backups)
	require.Zero(t, report.Failed)

	var stored Channel
	require.NoError(t, DB.First(&stored, 1).Error)
	operations, ok := relaycommon.ParseParamOperations(stored.GetParamOverride())
	require.True(t, ok)
	require.Len(t, operations, 2)

	require.True(t, operations[0].IsTemplateSourced())
	require.True(t, operations[0].KeepOrigin)
	templateNames, err := relaycommon.ParseHeaderPassThroughNames(operations[0].Value)
	require.NoError(t, err)
	require.Equal(t, []string{"x-codex-turn-metadata"}, templateNames)

	require.False(t, operations[1].IsTemplateSourced())
	require.True(t, operations[1].KeepOrigin)
	manualNames, err := relaycommon.ParseHeaderPassThroughNames(operations[1].Value)
	require.NoError(t, err)
	require.Equal(t, []string{"x-custom-trace"}, manualNames)

	require.Equal(t, map[string]struct{}{
		"x-codex-turn-metadata": {},
		"x-custom-trace":        {},
	}, passHeaderNameSetForTest(t, stored.ParamOverride))
}

// 迁移只重排、只加 source：跑第二遍结果一致，头名集合与原值相等。
func TestMigrationIsIdempotentAndDoesNotRewriteHeaderNames(t *testing.T) {
	setupCodexPassthroughMigrationDB(t)
	seedCodexPassthroughMigrationChannel(t, 1, "codex-cli",
		`{"operations":[{"mode":"pass_headers","value":["X-Custom-Trace","Session-Id","X-Codex-Window-Id"],"keep_origin":true}]}`)

	var before Channel
	require.NoError(t, DB.First(&before, 1).Error)
	originalNames := passHeaderNameSetForTest(t, before.ParamOverride)

	require.NoError(t, func() error {
		_, err := MigrateCodexPassthroughSources(false)
		return err
	}())
	var first Channel
	require.NoError(t, DB.First(&first, 1).Error)

	// 删掉完成 marker，模拟 marker 丢失后的重复执行。
	require.NoError(t, DB.Where(KeyColumn()+" = ?", migrationChannelCodexPassthroughSourceOptionKey).Delete(&Option{}).Error)
	secondReport, err := MigrateCodexPassthroughSources(false)
	require.NoError(t, err)
	require.Zero(t, secondReport.Updated, "已经拆分过的渠道不得再次改写")

	var second Channel
	require.NoError(t, DB.First(&second, 1).Error)
	require.Equal(t, *first.ParamOverride, *second.ParamOverride)
	require.Equal(t, originalNames, passHeaderNameSetForTest(t, second.ParamOverride))
}

// dry-run 只统计不写库：渠道原文、快照表与 marker 都保持原样。
func TestDryRunWritesNothing(t *testing.T) {
	setupCodexPassthroughMigrationDB(t)
	original := `{"operations":[{"mode":"pass_headers","value":["X-Custom-Trace","X-Codex-Turn-Metadata"],"keep_origin":true}]}`
	seedCodexPassthroughMigrationChannel(t, 1, "codex-cli", original)

	report, err := MigrateCodexPassthroughSources(true)
	require.NoError(t, err)
	require.Equal(t, 1, report.Updated)
	require.Zero(t, report.Backups)

	var stored Channel
	require.NoError(t, DB.First(&stored, 1).Error)
	require.Equal(t, original, *stored.ParamOverride)

	var snapshotCount int64
	require.NoError(t, DB.Model(&ChannelParamOverrideSnapshot{}).Count(&snapshotCount).Error)
	require.Zero(t, snapshotCount)

	var marker Option
	require.Error(t, DB.First(&marker, KeyColumn()+" = ?", migrationChannelCodexPassthroughSourceOptionKey).Error)
}

// 内容无法解析的渠道只跳过并登记，不阻断整批与后续渠道：一个 JSON 坏损的
// param_override 绝不能把全部署的迁移和保存期门禁永久卡住（评审 P2）。
func TestMigrationSkipsUnreadableChannelAndStillCompletes(t *testing.T) {
	setupCodexPassthroughMigrationDB(t)
	previousBatchSize := codexPassthroughMigrationBatchSize
	codexPassthroughMigrationBatchSize = 2
	t.Cleanup(func() { codexPassthroughMigrationBatchSize = previousBatchSize })

	mixed := `{"operations":[{"mode":"pass_headers","value":["X-Custom-Trace","X-Codex-Turn-Metadata"],"keep_origin":true}]}`
	seedCodexPassthroughMigrationChannel(t, 1, "codex-cli", mixed)
	seedCodexPassthroughMigrationChannel(t, 2, "codex-cli", "{not-json")
	seedCodexPassthroughMigrationChannel(t, 3, "codex-cli", mixed)

	report, err := MigrateCodexPassthroughSources(false)
	require.NoError(t, err)
	require.Equal(t, 1, report.Unreadable)
	require.Zero(t, report.Failed)
	require.Contains(t, report.ErrorsByChannel[2], "param_override")
	require.Equal(t, 3, report.Scanned)
	require.Equal(t, 2, report.Updated, "坏损渠道之外的两个渠道都要完成")

	var broken Channel
	require.NoError(t, DB.First(&broken, 2).Error)
	require.Equal(t, "{not-json", *broken.ParamOverride, "跳过不等于改写")

	var migrated Channel
	require.NoError(t, DB.First(&migrated, 3).Error)
	require.NotEqual(t, mixed, *migrated.ParamOverride, "游标必须越过坏损渠道继续推进")

	var marker Option
	require.NoError(t, DB.First(&marker, KeyColumn()+" = ?", migrationChannelCodexPassthroughSourceOptionKey).Error,
		"仅内容跳过时迁移仍应完成，否则保存期门禁无限拒绝显式模式")
}

// 真正的写入失败必须整批回滚：同批内已经处理过的渠道既不能留下改写，也不能只留下
// 快照（否则回滚窗口里找不到原文）。失败者放在批内第二个，才能证明是回滚而不是没轮到。
func TestMigrationRollsBackWholeBatchOnWriteError(t *testing.T) {
	setupCodexPassthroughMigrationDB(t)
	previousBatchSize := codexPassthroughMigrationBatchSize
	codexPassthroughMigrationBatchSize = 2
	t.Cleanup(func() { codexPassthroughMigrationBatchSize = previousBatchSize })

	mixed := `{"operations":[{"mode":"pass_headers","value":["X-Custom-Trace","X-Codex-Turn-Metadata"],"keep_origin":true}]}`
	seedCodexPassthroughMigrationChannel(t, 1, "codex-cli", mixed)
	seedCodexPassthroughMigrationChannel(t, 2, "codex-cli", mixed)
	seedCodexPassthroughMigrationChannel(t, 3, "codex-cli", mixed)
	seedCodexPassthroughMigrationChannel(t, 4, "codex-cli", mixed)

	// 让第二批里 id=4 的 UPDATE 在数据库层失败（id=3 已在同批内先写入）。
	require.NoError(t, DB.Exec(`CREATE TRIGGER codex_passthrough_migration_boom BEFORE UPDATE ON channels FOR EACH ROW WHEN OLD.id = 4 BEGIN SELECT RAISE(ABORT, 'forced write failure'); END`).Error)
	t.Cleanup(func() {
		_ = DB.Exec(`DROP TRIGGER IF EXISTS codex_passthrough_migration_boom`).Error
	})

	report, err := MigrateCodexPassthroughSources(false)
	require.NoError(t, err)
	require.Equal(t, 1, report.Failed)
	require.Contains(t, report.ErrorsByChannel[4], "param_override")

	var first, third, fourth Channel
	require.NoError(t, DB.First(&first, 1).Error)
	require.NoError(t, DB.First(&third, 3).Error)
	require.NoError(t, DB.First(&fourth, 4).Error)
	require.NotEqual(t, mixed, *first.ParamOverride, "第一批已提交，不受影响")
	require.Equal(t, mixed, *third.ParamOverride, "失败批内的已成功渠道必须一起回滚")
	require.Equal(t, mixed, *fourth.ParamOverride)

	var rolledBackSnapshots int64
	require.NoError(t, DB.Model(&ChannelParamOverrideSnapshot{}).Where("channel_id = ?", 3).Count(&rolledBackSnapshots).Error)
	require.Zero(t, rolledBackSnapshots, "回滚批的快照写入也必须撤掉")

	var updatedCounter Option
	require.Error(t, DB.First(&updatedCounter, KeyColumn()+" = ?", migrationChannelCodexPassthroughSourceOptionKey).Error,
		"写入失败不得写 marker")
	require.Equal(t, 2, loadCodexPassthroughMigrationCursor(), "游标停在失败批之前")
}

func TestRestoreFromSnapshotIsByteIdentical(t *testing.T) {
	setupCodexPassthroughMigrationDB(t)
	original := `{"operations": [
  {"mode": "pass_headers", "value": ["X-Custom-Trace", "X-Codex-Turn-Metadata"], "keep_origin": true}
]}`
	seedCodexPassthroughMigrationChannel(t, 1, "codex-cli", original)

	_, err := MigrateCodexPassthroughSources(false)
	require.NoError(t, err)

	var migrated Channel
	require.NoError(t, DB.First(&migrated, 1).Error)
	require.NotEqual(t, original, *migrated.ParamOverride)

	var snapshot ChannelParamOverrideSnapshot
	require.NoError(t, DB.Where("channel_id = ?", 1).First(&snapshot).Error)
	require.Equal(t, original, snapshot.ParamOverride)

	require.NoError(t, DB.Model(&Channel{}).Where("id = ?", 1).Update("param_override", snapshot.ParamOverride).Error)
	var restored Channel
	require.NoError(t, DB.First(&restored, 1).Error)
	require.Equal(t, original, *restored.ParamOverride)
}

// 非 Codex profile 的渠道不在扫描范围内：不改写，也不进报告。
func TestMigrationLeavesNonCodexChannelUntouched(t *testing.T) {
	setupCodexPassthroughMigrationDB(t)
	original := `{"operations":[{"mode":"pass_headers","value":["X-Codex-Window-Id","Thread-Id"]}]}`
	seedCodexPassthroughMigrationChannel(t, 1, "claude-code", original)

	report, err := MigrateCodexPassthroughSources(false)
	require.NoError(t, err)
	require.Zero(t, report.Scanned)
	require.Zero(t, report.Updated)

	var stored Channel
	require.NoError(t, DB.First(&stored, 1).Error)
	require.Equal(t, original, *stored.ParamOverride)
}

// marker 未写之前保存期门禁按未完成处理；迁移完成后才放行。
func TestCodexPassthroughSourceMigrationCompletedFollowsMarker(t *testing.T) {
	setupCodexPassthroughMigrationDB(t)
	seedCodexPassthroughMigrationChannel(t, 1, "codex-cli",
		`{"operations":[{"mode":"pass_headers","value":["X-Codex-Window-Id"]}]}`)

	require.False(t, CodexPassthroughSourceMigrationCompleted())
	_, err := MigrateCodexPassthroughSources(false)
	require.NoError(t, err)
	require.True(t, CodexPassthroughSourceMigrationCompleted())

	require.NoError(t, DB.Where(KeyColumn()+" = ?", migrationChannelCodexPassthroughSourceOptionKey).Delete(&Option{}).Error)
	require.False(t, CodexPassthroughSourceMigrationCompleted())
}
