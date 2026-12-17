package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
)

// UpdateSettingOnly 必须只改 setting 列。偏好保存是「读整行 → 改 setting →
// 写回」，若走整对象 Update，管理员在两次读取之间禁用或降权用户时，调用方
// 手里的旧 Status/Role 会被一并写回数据库并重新进缓存。
func TestUpdateSettingOnlyDoesNotRevertConcurrentStatusOrRole(t *testing.T) {
	previousDB := DB
	DB = openTestDB(t, &User{})
	t.Cleanup(func() { DB = previousDB })

	require.NoError(t, DB.Create(&User{
		Id: 701, Username: "pref-user", Role: common.RoleCommonUser,
		Status: common.UserStatusEnabled, Group: "default",
	}).Error)

	// 调用方读到的是启用、普通用户。
	snapshot, err := GetUserById(701, false)
	require.NoError(t, err)
	require.Equal(t, common.UserStatusEnabled, snapshot.Status)

	// 管理员在两次读取之间禁用并降权。
	require.NoError(t, DB.Model(&User{}).Where("id = ?", 701).Updates(map[string]interface{}{
		"status":         common.UserStatusDisabled,
		"role":           common.RoleAdminUser,
		"schema_version": 2,
	}).Error)

	// 偏好保存。
	require.NoError(t, snapshot.UpdateSettingOnly(dto.UserSetting{SidebarModules: "{}"}))

	var stored User
	require.NoError(t, DB.First(&stored, 701).Error)
	require.Equal(t, common.UserStatusDisabled, stored.Status, "偏好保存不得把禁用改回启用")
	require.Equal(t, common.RoleAdminUser, stored.Role, "偏好保存不得把角色写回旧值")
	require.Contains(t, stored.Setting, "sidebar_modules")
	require.Equal(t, int64(3), stored.SchemaVersion, "偏好保存必须递增版本号")
}
