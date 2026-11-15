package service

import (
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

// 后台 token 刷新是「读凭证 -> 外部换 token（数秒）-> 写回」。期间管理员
// 换成另一套凭证时，无条件按 id 写回会把新凭证整块覆盖成旧账号刷新后的
// 结果，已切换的账号重新变成渠道凭证。写回必须比对刷新开始时读到的那一份。
func TestWriteBackCodexCredentialSkipsWhenKeyChanged(t *testing.T) {
	db := setupChannelSelectTestDB(t)

	originalKey := `{"access_token":"old","refresh_token":"old-refresh"}`
	channel := model.Channel{
		Type:   1,
		Name:   "codex-writeback",
		Key:    originalKey,
		Status: 1,
	}
	require.NoError(t, db.Create(&channel).Error)

	// 模拟管理员在刷新过程中保存了另一套凭证。
	adminKey := `{"access_token":"new-admin","refresh_token":"new-admin-refresh"}`
	require.NoError(t, db.Model(&model.Channel{}).Where("id = ?", channel.Id).Update("key", adminKey).Error)

	err := writeBackCodexCredential(channel.Id, originalKey, `{"access_token":"refreshed","refresh_token":"refreshed"}`)
	require.Error(t, err, "stale refresh must not overwrite credentials saved during the refresh")

	var stored model.Channel
	require.NoError(t, db.First(&stored, channel.Id).Error)
	require.Equal(t, adminKey, stored.Key, "the administrator's credentials must be preserved")
}

func TestWriteBackCodexCredentialWritesWhenKeyUnchanged(t *testing.T) {
	db := setupChannelSelectTestDB(t)

	originalKey := `{"access_token":"old","refresh_token":"old-refresh"}`
	channel := model.Channel{
		Type:   1,
		Name:   "codex-writeback-ok",
		Key:    originalKey,
		Status: 1,
	}
	require.NoError(t, db.Create(&channel).Error)

	refreshed := `{"access_token":"refreshed","refresh_token":"refreshed"}`
	require.NoError(t, writeBackCodexCredential(channel.Id, originalKey, refreshed))

	var stored model.Channel
	require.NoError(t, db.First(&stored, channel.Id).Error)
	require.Equal(t, refreshed, stored.Key)
}
