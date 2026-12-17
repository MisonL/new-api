package model

import (
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Channel.Update 在非 SQLite 方言上通过 SELECT ... FOR UPDATE 读取服务端观测，
// 并以锁内行快照覆盖旧表单回传的机器写入字段。SQLite 上没有行锁，行为分支不同，
// 仅用 SQLite 测试无法证明 MySQL/PostgreSQL 上的真实锁路径。
// 仅在 NEW_API_TEST_MYSQL_DSN / NEW_API_POSTGRES_TEST_DSN 指向一次性库时运行。

func openChannelMergeMySQLDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("NEW_API_TEST_MYSQL_DSN")
	if dsn == "" {
		skipWithoutDSN(t, nil, "三库语义未覆盖，本机无真实数据库")
	}
	db, err := gorm.Open(MySQLDialector(dsn), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	return db
}

func openChannelMergePostgresDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := postgresSequenceTestDSN()
	if dsn == "" {
		skipWithoutDSN(t, nil, "三库语义未覆盖，本机无真实数据库")
	}
	return openPostgresSequenceTestDB(t, dsn)
}

func runChannelCapabilityMergeOnDialect(t *testing.T, db *gorm.DB) {
	t.Helper()
	previousDB := DB
	previousUsingSQLite := common.UsingSQLite
	DB = db
	// 强制非 SQLite 分支，验证真实的 FOR UPDATE 锁路径。
	common.UsingSQLite = false
	cleanupTables := func() {
		_ = DB.Exec("DROP TABLE IF EXISTS abilities").Error
		_ = DB.Exec("DROP TABLE IF EXISTS channels").Error
	}
	cleanupTables()
	t.Cleanup(func() {
		cleanupTables()
		DB = previousDB
		common.UsingSQLite = previousUsingSQLite
	})
	require.NoError(t, DB.AutoMigrate(&Channel{}, &Ability{}))

	channel := &Channel{
		Id: 8740, Name: "dialect-merge", Key: "test-key", Status: 1, Group: "default", Models: "gpt-6.1-sol",
	}
	channel.SetOtherSettings(dto.ChannelOtherSettings{
		ResponsesCapabilityRegistry: &dto.ResponsesChannelCapabilityRegistry{},
	})
	require.NoError(t, DB.Create(channel).Error)

	base := time.Now().UTC().Unix()
	record := dto.ResponsesEncryptedReplayObservation{
		Status:        dto.ResponsesEncryptedReplayObservationStatusRejected,
		ObservedAt:    base,
		EvidenceCount: dto.ResponsesEncryptedReplayRejectedEvidenceThreshold,
		EvidenceUsers: []int{21, 22},
	}
	settings := channel.GetOtherSettings()
	settings.ResponsesCapabilityRegistry.EncryptedReplay = &record
	settings.ResponsesCapabilityRegistry.Observed = &dto.ResponsesCapabilityObservation{
		ObservedAt: base, StatusCode: 413, Reason: "request too large",
	}
	settings.ResponsesCapabilityRegistry.Source = "observed_calls"
	channel.SetOtherSettings(settings)
	require.NoError(t, DB.Model(&Channel{}).Where("id = ?", channel.Id).
		Update("settings", channel.OtherSettings).Error)

	var current Channel
	require.NoError(t, DB.First(&current, channel.Id).Error)

	// 旧编辑表单：回传打开弹窗时的空 registry 快照并改名，不得抹掉机器观测。
	stale := current
	stale.SetOtherSettings(dto.ChannelOtherSettings{
		ResponsesCapabilityRegistry: &dto.ResponsesChannelCapabilityRegistry{},
	})
	stale.Name = "dialect-renamed"
	require.NoError(t, stale.Update())

	var persisted Channel
	require.NoError(t, DB.First(&persisted, channel.Id).Error)
	registry := persisted.GetOtherSettings().ResponsesCapabilityRegistry
	require.NotNil(t, registry)
	require.NotNil(t, registry.EncryptedReplay, "旧表单不得抹掉回放观测")
	require.Equal(t, dto.ResponsesEncryptedReplayRejectedEvidenceThreshold, registry.EncryptedReplay.EvidenceCount)
	require.NotNil(t, registry.Observed, "旧表单不得抹掉 413 观测")
	require.Equal(t, 413, registry.Observed.StatusCode)
	require.Equal(t, "observed_calls", registry.Source)
	require.Equal(t, "dialect-renamed", persisted.Name)

	// 空 settings 载荷不得重写整列。
	var beforeEmpty Channel
	require.NoError(t, DB.First(&beforeEmpty, channel.Id).Error)
	partial := &Channel{Id: channel.Id, Name: "dialect-no-settings"}
	require.NoError(t, partial.Update())
	require.NoError(t, DB.First(&persisted, channel.Id).Error)
	require.Equal(t, beforeEmpty.OtherSettings, persisted.OtherSettings,
		"省略 settings 的更新不得重写设置列")
}

func TestChannelUpdateKeepsServerOwnedObservationOnMySQL(t *testing.T) {
	runChannelCapabilityMergeOnDialect(t, openChannelMergeMySQLDB(t))
}

func TestChannelUpdateKeepsServerOwnedObservationOnPostgres(t *testing.T) {
	runChannelCapabilityMergeOnDialect(t, openChannelMergePostgresDB(t))
}
