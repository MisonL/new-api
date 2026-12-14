package model

import (
	"errors"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// EditChannelByTag 此前先提交 channels 的 models/group，再逐个渠道在各自事务
// 里重建 ability 行。第二步失败时新分组已经落库、路由表还是旧值：新分组
// 找不到渠道，旧分组仍能选中，直到有人重新保存渠道。两步必须同一事务。
func TestEditChannelByTagRollsBackChannelWhenAbilitiesFail(t *testing.T) {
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

	tag := "edit-channel-tx-tag"
	channel := &Channel{
		Id:     90701,
		Name:   "edit-channel-tx",
		Key:    "test-key",
		Status: common.ChannelStatusEnabled,
		Models: "tx-model-a",
		Group:  "tx-group-a",
		Tag:    &tag,
	}
	require.NoError(t, db.Create(channel).Error)
	require.NoError(t, channel.UpdateAbilities(nil))

	var seeded []Ability
	require.NoError(t, db.Where("channel_id = ?", channel.Id).Find(&seeded).Error)
	require.Len(t, seeded, 1)

	const callbackName = "test:fail_ability_rebuild_insert"
	require.NoError(t, db.Callback().Create().Before("gorm:create").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "abilities" {
			tx.AddError(errors.New("injected ability rebuild failure"))
		}
	}))
	t.Cleanup(func() { _ = db.Callback().Create().Remove(callbackName) })

	newModels, newGroup := "tx-model-a,tx-model-b", "tx-group-b"
	err := EditChannelByTag(tag, nil, nil, &newModels, &newGroup, nil, nil, nil, nil)
	require.Error(t, err, "ability 重建失败必须让整体失败")
	require.NoError(t, db.Callback().Create().Remove(callbackName))

	var stored Channel
	require.NoError(t, db.First(&stored, channel.Id).Error)
	require.Equal(t, "tx-model-a", stored.Models, "models 必须与 ability 重建一起回滚")
	require.Equal(t, "tx-group-a", stored.Group, "group 必须与 ability 重建一起回滚")

	var abilities []Ability
	require.NoError(t, db.Where("channel_id = ?", channel.Id).Find(&abilities).Error)
	require.Len(t, abilities, 1, "回滚后旧 ability 行必须仍在")
	require.Equal(t, "tx-group-a", abilities[0].Group)
	require.Equal(t, "tx-model-a", abilities[0].Model)

	// 不注入失败时同一调用正常提交。
	require.NoError(t, EditChannelByTag(tag, nil, nil, &newModels, &newGroup, nil, nil, nil, nil))
	require.NoError(t, db.First(&stored, channel.Id).Error)
	require.Equal(t, "tx-group-b", stored.Group)
	abilities = nil
	require.NoError(t, db.Where("channel_id = ?", channel.Id).Find(&abilities).Error)
	require.Len(t, abilities, 2, "新分组与两个模型生成两行 ability")
}
