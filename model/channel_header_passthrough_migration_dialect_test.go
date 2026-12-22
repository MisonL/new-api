package model

import (
	neturl "net/url"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// 来源拆分迁移在 SQLite 内存库上全绿，但三处只能由真实库证明：
//   - marker 写入走 `DB.Save(&Option{})`，gorm 先 UPDATE、RowsAffected==0 才回退到
//     方言化的 upsert，MySQL/PostgreSQL 的回退形态与 SQLite 不同；marker 写不进去会让
//     保存期无限拒绝显式 `none` / `passthrough`；
//   - `options` 的 key 列在 MySQL 是保留字，谓词必须走 `KeyColumn()`；
//   - 快照表 `channel_param_override_snapshots` 是新表，`type:text` 与自增主键的 DDL
//     只能在真实方言下确认。
//
// 断言点与 SQLite 版一致：坏损渠道跳过而不卡死整批、批内写入失败整批回滚（含快照）。

func useCodexPassthroughMigrationPostgresDB(t *testing.T) {
	t.Helper()
	dsn := os.Getenv("NEW_API_POSTGRES_TEST_DSN")
	if dsn == "" {
		skipWithoutDSN(t, nil, "三库语义未覆盖，本机无真实 PostgreSQL")
	}

	dbName := "newapi_test_codex_" + strconv.FormatInt(time.Now().UnixNano()%1_000_000_000, 10)
	rootDB := openPostgresDialectTestDB(t, dsn)
	require.NoError(t, rootDB.Exec("CREATE DATABASE "+dbName).Error)
	t.Cleanup(func() {
		_ = rootDB.Exec("DROP DATABASE IF EXISTS " + dbName).Error
		closeGormDB(rootDB)
	})

	testDB := openPostgresDialectTestDB(t, postgresDSNWithDatabase(t, dsn, dbName))
	previousUsingSQLite := common.UsingSQLite
	previousUsingMySQL := common.UsingMySQL
	previousUsingPostgreSQL := common.UsingPostgreSQL
	previousDB := DB
	previousLogDB := LOG_DB
	common.UsingSQLite = false
	common.UsingMySQL = false
	common.UsingPostgreSQL = true
	DB = testDB
	LOG_DB = testDB
	initCol()
	t.Cleanup(func() {
		closeGormDB(testDB)
		common.UsingSQLite = previousUsingSQLite
		common.UsingMySQL = previousUsingMySQL
		common.UsingPostgreSQL = previousUsingPostgreSQL
		DB = previousDB
		LOG_DB = previousLogDB
		initCol()
	})
	require.NoError(t, DB.AutoMigrate(&Option{}, &Channel{}, &ChannelParamOverrideSnapshot{}))
}

func openPostgresDialectTestDB(t *testing.T, dsn string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(postgres.New(postgres.Config{
		DSN:                  dsn,
		PreferSimpleProtocol: true,
	}), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	return db
}

// postgresDSNWithDatabase 把 DSN 里的库名换成一次性测试库，其余参数保留。
func postgresDSNWithDatabase(t *testing.T, dsn string, dbName string) string {
	t.Helper()
	parsed, err := neturl.Parse(dsn)
	require.NoError(t, err)
	parsed.Path = "/" + dbName
	query := parsed.Query()
	query.Set("sslmode", "disable")
	parsed.RawQuery = query.Encode()
	return parsed.String()
}

func useCodexPassthroughMigrationMySQLDB(t *testing.T) {
	t.Helper()
	dsn := os.Getenv("NEW_API_TEST_MYSQL_DSN")
	if dsn == "" {
		skipWithoutDSN(t, nil, "三库语义未覆盖，本机无真实 MySQL")
	}
	db, err := gorm.Open(MySQLDialector(dsn), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)

	previousUsingSQLite := common.UsingSQLite
	previousUsingMySQL := common.UsingMySQL
	previousUsingPostgreSQL := common.UsingPostgreSQL
	previousDB := DB
	previousLogDB := LOG_DB
	common.UsingSQLite = false
	common.UsingMySQL = true
	common.UsingPostgreSQL = false
	DB = db
	LOG_DB = db
	initCol()
	t.Cleanup(func() {
		_ = db.Exec("DROP TABLE IF EXISTS channel_param_override_snapshots").Error
		_ = db.Exec("DROP TABLE IF EXISTS options").Error
		_ = db.Exec("DROP TABLE IF EXISTS channels").Error
		closeGormDB(db)
		common.UsingSQLite = previousUsingSQLite
		common.UsingMySQL = previousUsingMySQL
		common.UsingPostgreSQL = previousUsingPostgreSQL
		DB = previousDB
		LOG_DB = previousLogDB
		initCol()
	})
	require.NoError(t, db.Exec("DROP TABLE IF EXISTS channel_param_override_snapshots").Error)
	require.NoError(t, db.Exec("DROP TABLE IF EXISTS options").Error)
	require.NoError(t, db.Exec("DROP TABLE IF EXISTS channels").Error)
	require.NoError(t, DB.AutoMigrate(&Option{}, &Channel{}, &ChannelParamOverrideSnapshot{}))
}

// marker 必须真的落到真实库并可读回：这是保存期门禁唯一的放行依据。
func TestCodexPassthroughMigrationWritesMarkerOnPostgres(t *testing.T) {
	useCodexPassthroughMigrationPostgresDB(t)
	previousBatchSize := codexPassthroughMigrationBatchSize
	codexPassthroughMigrationBatchSize = 100
	t.Cleanup(func() { codexPassthroughMigrationBatchSize = previousBatchSize })

	mixed := `{"operations":[{"mode":"pass_headers","value":["X-Custom-Trace","X-Codex-Turn-Metadata"],"keep_origin":true}]}`
	seedCodexPassthroughMigrationChannel(t, 1, "codex-cli", mixed)
	seedCodexPassthroughMigrationChannel(t, 2, "codex-cli", "{not-json")
	seedCodexPassthroughMigrationChannel(t, 3, "codex-cli",
		`{"operations":[{"mode":"pass_headers","value":["X-Custom-Trace"],"keep_origin":true,"source":"template"}]}`)

	report, err := MigrateCodexPassthroughSources(false)
	require.NoError(t, err)
	require.Equal(t, 1, report.Unreadable, "坏损渠道跳过，不得卡住整批")
	require.Zero(t, report.Failed)

	var marker Option
	require.NoError(t, DB.First(&marker, KeyColumn()+" = ?", migrationChannelCodexPassthroughSourceOptionKey).Error)
	require.Equal(t, "done", marker.Value)

	// 混合操作按头名拆成两条，模板在前。
	var split Channel
	require.NoError(t, DB.First(&split, 1).Error)
	operations, ok := parseParamOverrideOperationsForDialectTest(t, *split.ParamOverride)
	require.True(t, ok)
	require.Len(t, operations, 2)
	require.True(t, operations[0].IsTemplateSourced())
	require.False(t, operations[1].IsTemplateSourced())

	// 只有自定义头名的 template 标记被降级为 manual（迁移同样按头名归属）。
	var downgraded Channel
	require.NoError(t, DB.First(&downgraded, 3).Error)
	operations, ok = parseParamOverrideOperationsForDialectTest(t, *downgraded.ParamOverride)
	require.True(t, ok)
	require.Len(t, operations, 1)
	require.False(t, operations[0].IsTemplateSourced())

	// 坏损渠道原文不动。
	var broken Channel
	require.NoError(t, DB.First(&broken, 2).Error)
	require.Equal(t, "{not-json", *broken.ParamOverride)

	// 快照保留原值，供回滚窗口按渠道手工还原。
	var snapshot ChannelParamOverrideSnapshot
	require.NoError(t, DB.Where("channel_id = ?", 1).First(&snapshot).Error)
	require.Equal(t, mixed, snapshot.ParamOverride)
}

// 写入失败必须整批回滚：同批已改写的渠道与已写入的快照一起撤销，游标停在批前。
func TestCodexPassthroughMigrationRollsBackBatchOnPostgresWriteFailure(t *testing.T) {
	useCodexPassthroughMigrationPostgresDB(t)
	previousBatchSize := codexPassthroughMigrationBatchSize
	codexPassthroughMigrationBatchSize = 2
	t.Cleanup(func() { codexPassthroughMigrationBatchSize = previousBatchSize })

	mixed := `{"operations":[{"mode":"pass_headers","value":["X-Custom-Trace","X-Codex-Turn-Metadata"],"keep_origin":true}]}`
	seedCodexPassthroughMigrationChannel(t, 1, "codex-cli", mixed)
	seedCodexPassthroughMigrationChannel(t, 2, "codex-cli", mixed)
	seedCodexPassthroughMigrationChannel(t, 3, "codex-cli", mixed)
	seedCodexPassthroughMigrationChannel(t, 4, "codex-cli", mixed)

	// 让第二批里 id=4 的 UPDATE 在数据库层失败（id=3 已在同批内先写入）。
	require.NoError(t, DB.Exec(`CREATE FUNCTION codex_passthrough_migration_boom() RETURNS trigger AS $$
	BEGIN
		RAISE EXCEPTION 'forced write failure';
	END;
	$$ LANGUAGE plpgsql`).Error)
	require.NoError(t, DB.Exec(`CREATE TRIGGER codex_passthrough_migration_boom_trigger
		BEFORE UPDATE ON channels
		FOR EACH ROW
		WHEN (OLD.id = 4)
		EXECUTE FUNCTION codex_passthrough_migration_boom()`).Error)
	t.Cleanup(func() {
		_ = DB.Exec(`DROP TRIGGER IF EXISTS codex_passthrough_migration_boom_trigger ON channels`).Error
		_ = DB.Exec(`DROP FUNCTION IF EXISTS codex_passthrough_migration_boom()`).Error
	})

	report, err := MigrateCodexPassthroughSources(false)
	require.NoError(t, err)
	require.Equal(t, 1, report.Failed)
	require.Contains(t, report.ErrorsByChannel[4], "param_override")

	var first, third Channel
	require.NoError(t, DB.First(&first, 1).Error)
	require.NoError(t, DB.First(&third, 3).Error)
	require.NotEqual(t, mixed, *first.ParamOverride, "第一批已提交")
	require.Equal(t, mixed, *third.ParamOverride, "失败批必须整体回滚，包括批内已成功的渠道")

	var rolledBackSnapshots int64
	require.NoError(t, DB.Model(&ChannelParamOverrideSnapshot{}).Where("channel_id = ?", 3).Count(&rolledBackSnapshots).Error)
	require.Zero(t, rolledBackSnapshots, "回滚批的快照写入也必须撤掉")

	var marker Option
	require.Error(t, DB.First(&marker, KeyColumn()+" = ?", migrationChannelCodexPassthroughSourceOptionKey).Error)
	require.Equal(t, 2, loadCodexPassthroughMigrationCursor())
}

// MySQL 与 SQLite 的差别在于 options.key 是保留字：谓词必须走 KeyColumn()，
// 而且 marker 的 upsert 回退形态不同。缺 DSN 时跳过。
func TestCodexPassthroughMigrationWritesMarkerOnMySQL(t *testing.T) {
	useCodexPassthroughMigrationMySQLDB(t)
	previousBatchSize := codexPassthroughMigrationBatchSize
	codexPassthroughMigrationBatchSize = 100
	t.Cleanup(func() { codexPassthroughMigrationBatchSize = previousBatchSize })

	mixed := `{"operations":[{"mode":"pass_headers","value":["X-Custom-Trace","X-Codex-Turn-Metadata"],"keep_origin":true}]}`
	seedCodexPassthroughMigrationChannel(t, 1, "codex-cli", mixed)
	seedCodexPassthroughMigrationChannel(t, 2, "codex-cli", "{not-json")

	report, err := MigrateCodexPassthroughSources(false)
	require.NoError(t, err)
	require.Equal(t, 1, report.Unreadable)

	var marker Option
	require.NoError(t, DB.First(&marker, KeyColumn()+" = ?", migrationChannelCodexPassthroughSourceOptionKey).Error)
	require.Equal(t, "done", marker.Value)

	var snapshot ChannelParamOverrideSnapshot
	require.NoError(t, DB.Where("channel_id = ?", 1).First(&snapshot).Error)
	require.Equal(t, mixed, snapshot.ParamOverride, "text 列必须原样存下 param_override")
}

func parseParamOverrideOperationsForDialectTest(t *testing.T, raw string) ([]relaycommon.ParamOperation, bool) {
	t.Helper()
	parsed := map[string]interface{}{}
	require.NoError(t, common.UnmarshalJsonStr(raw, &parsed))
	return relaycommon.ParseParamOperations(parsed)
}
