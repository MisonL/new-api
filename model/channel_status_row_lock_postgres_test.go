package model

import (
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// 多副本下两个进程同时禁用同一多密钥渠道的不同 key：各自读出同一份
// channel_info 再整对象写回，后写者抹掉先写者的禁用状态，那个 key 在渠道
// 恢复前一直被路由选中。读-改-写带行锁后，第二个写者会等第一个提交再读。
// SQLite 没有行锁覆盖不到这个语义，必须用真实 PostgreSQL 验证等待行为。
func TestUpdateChannelStatusWaitsForRowLockOnPostgres(t *testing.T) {
	dsn := postgresSequenceTestDSN()
	if dsn == "" {
		skipWithoutDSN(t, nil, "三库语义未覆盖，本机无真实数据库")
	}
	schemaName := "channel_status_lock_test_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	rootDB := openPostgresSequenceTestDB(t, dsn)
	require.NoError(t, rootDB.Exec(fmt.Sprintf(`CREATE SCHEMA "%s"`, schemaName)).Error)
	t.Cleanup(func() {
		_ = rootDB.Exec(fmt.Sprintf(`DROP SCHEMA IF EXISTS "%s" CASCADE`, schemaName)).Error
		closeGormDB(rootDB)
	})
	testDB := openPostgresSequenceTestDB(t, postgresDSNWithSearchPath(t, dsn, schemaName))
	setupPostgresSequenceModelDB(t, testDB)
	previousMemoryCache := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = false
	t.Cleanup(func() { common.MemoryCacheEnabled = previousMemoryCache })
	require.NoError(t, testDB.AutoMigrate(&Channel{}, &Ability{}))

	channel := &Channel{
		Id:      90801,
		Name:    "row-lock-probe",
		Key:     "key-a\nkey-b\n",
		Status:  common.ChannelStatusEnabled,
		Models:  "row-lock-model",
		Group:   "default",
		ChannelInfo: ChannelInfo{
			IsMultiKey:   true,
			MultiKeySize: 2,
		},
	}
	require.NoError(t, testDB.Create(channel).Error)

	// 另一个事务先禁用 key 0 但暂不提交，模拟另一副本正在读-改-写。
	// 没有行锁时本例程读到的是旧快照，随后的整对象写回会抹掉 key 0 的
	// 禁用状态；有行锁时读取会等对方提交，再在最新状态上叠加。
	otherDB := openPostgresSequenceTestDB(t, postgresDSNWithSearchPath(t, dsn, schemaName))
	t.Cleanup(func() { closeGormDB(otherDB) })
	holder := otherDB.Begin()
	require.NoError(t, holder.Error)
	require.NoError(t, holder.Clauses(clause.Locking{Strength: "UPDATE"}).
		First(&Channel{}, "id = ?", channel.Id).Error)
	require.NoError(t, holder.Model(&Channel{}).Where("id = ?", channel.Id).Updates(&Channel{
		ChannelInfo: ChannelInfo{
			IsMultiKey:         true,
			MultiKeySize:       2,
			MultiKeyStatusList: map[int]int{0: common.ChannelStatusManuallyDisabled},
		},
	}).Error)
	released := make(chan struct{})
	go func() {
		time.Sleep(800 * time.Millisecond)
		_ = holder.Commit().Error
		close(released)
	}()

	updated := UpdateChannelStatus(channel.Id, "key-b", common.ChannelStatusManuallyDisabled, "key b failed")
	<-released

	require.True(t, updated)

	var stored Channel
	require.NoError(t, testDB.First(&stored, channel.Id).Error)
	require.Equal(t, common.ChannelStatusManuallyDisabled, stored.ChannelInfo.MultiKeyStatusList[0],
		"并发事务已提交的 key 0 禁用状态不得被整对象覆盖写抹掉")
	require.Equal(t, common.ChannelStatusManuallyDisabled, stored.ChannelInfo.MultiKeyStatusList[1])
	require.Equal(t, common.ChannelStatusAutoDisabled, stored.Status, "全部 key 禁用后渠道整体禁用")
}

// 单副本下连续禁用不同 key 必须逐条累积，不能被整对象覆盖写抹掉。
func TestUpdateChannelStatusAccumulatesMultiKeyDisables(t *testing.T) {
	previousDB, previousLogDB := DB, LOG_DB
	previousSQLite, previousPostgres := common.UsingSQLite, common.UsingPostgreSQL
	previousMemoryCache := common.MemoryCacheEnabled
	t.Cleanup(func() {
		DB, LOG_DB = previousDB, previousLogDB
		common.UsingSQLite, common.UsingPostgreSQL = previousSQLite, previousPostgres
		common.MemoryCacheEnabled = previousMemoryCache
		initCol()
	})

	common.UsingSQLite = true
	common.UsingPostgreSQL = false
	common.MemoryCacheEnabled = false
	db := openTestDB(t, &Channel{}, &Ability{})
	DB, LOG_DB = db, db
	initCol()

	channel := &Channel{
		Id:      90802,
		Name:    "accumulate-probe",
		Key:     "key-a\nkey-b\n",
		Status:  common.ChannelStatusEnabled,
		Models:  "accumulate-model",
		Group:   "default",
		ChannelInfo: ChannelInfo{
			IsMultiKey:   true,
			MultiKeySize: 2,
		},
	}
	require.NoError(t, db.Create(channel).Error)

	require.True(t, UpdateChannelStatus(channel.Id, "key-a", common.ChannelStatusManuallyDisabled, "a failed"))
	require.True(t, UpdateChannelStatus(channel.Id, "key-b", common.ChannelStatusManuallyDisabled, "b failed"))

	var stored Channel
	require.NoError(t, db.First(&stored, channel.Id).Error)
	require.Equal(t, common.ChannelStatusManuallyDisabled, stored.ChannelInfo.MultiKeyStatusList[0])
	require.Equal(t, common.ChannelStatusManuallyDisabled, stored.ChannelInfo.MultiKeyStatusList[1])
	require.Equal(t, common.ChannelStatusAutoDisabled, stored.Status, "全部 key 禁用后渠道整体禁用")
}

var _ = gorm.ErrRecordNotFound