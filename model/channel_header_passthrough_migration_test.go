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

// 批内失败回滚该批：在它之前的批次已提交，失败批保持原值，游标停在批前，
// marker 不写；修好之后再次执行从断点续跑。
func TestBatchFailureRollsBackOnlyThatBatch(t *testing.T) {
	setupCodexPassthroughMigrationDB(t)
	previousBatchSize := codexPassthroughMigrationBatchSize
	codexPassthroughMigrationBatchSize = 2
	t.Cleanup(func() { codexPassthroughMigrationBatchSize = previousBatchSize })

	mixed := `{"operations":[{"mode":"pass_headers","value":["X-Custom-Trace","X-Codex-Turn-Metadata"],"keep_origin":true}]}`
	seedCodexPassthroughMigrationChannel(t, 1, "codex-cli", mixed)
	seedCodexPassthroughMigrationChannel(t, 2, "codex-cli", mixed)
	seedCodexPassthroughMigrationChannel(t, 3, "codex-cli", "{not-json")
	seedCodexPassthroughMigrationChannel(t, 4, "codex-cli", mixed)

	report, err := MigrateCodexPassthroughSources(false)
	require.NoError(t, err)
	require.Equal(t, 1, report.Failed)
	require.Equal(t, 2, report.Updated)
	require.Equal(t, 2, report.Backups)
	require.Contains(t, report.ErrorsByChannel[3], "param_override")

	var first, second, third, fourth Channel
	require.NoError(t, DB.First(&first, 1).Error)
	require.NoError(t, DB.First(&second, 2).Error)
	require.NoError(t, DB.First(&third, 3).Error)
	require.NoError(t, DB.First(&fourth, 4).Error)
	require.NotEqual(t, mixed, *first.ParamOverride, "第一批已提交")
	require.NotEqual(t, mixed, *second.ParamOverride)
	require.Equal(t, "{not-json", *third.ParamOverride, "失败批已回滚")
	require.Equal(t, mixed, *fourth.ParamOverride, "失败批里的其余渠道保持原值")

	var marker Option
	require.Error(t, DB.First(&marker, KeyColumn()+" = ?", migrationChannelCodexPassthroughSourceOptionKey).Error)
	require.Equal(t, 2, loadCodexPassthroughMigrationCursor())

	// 修好失败渠道后再次执行：从游标续跑，不再重复处理前两批。
	require.NoError(t, DB.Model(&Channel{}).Where("id = ?", 3).Update("param_override", mixed).Error)
	resumed, err := MigrateCodexPassthroughSources(false)
	require.NoError(t, err)
	require.Zero(t, resumed.Failed)
	require.Equal(t, 2, resumed.Updated, "只处理游标之后的两个渠道")
	require.NoError(t, DB.First(&marker, KeyColumn()+" = ?", migrationChannelCodexPassthroughSourceOptionKey).Error)
	require.Equal(t, "done", marker.Value)
}

// 恢复只按快照原样写回：迁移前的原文（含空白）必须逐字节还原，
// 反向删 source 不是等价的恢复路径（spec §5.10）。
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
