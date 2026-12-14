package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

// Update 用调用方手里的整对象快照回写。快照读出来之后管理员可能已禁用该
// 用户或调整角色，整对象回写会把旧 Status/Role 写回，等于回滚管理员的决定。
// 这两列必须只走显式的目标写入。
func TestUserUpdateDoesNotRevertConcurrentStatusChange(t *testing.T) {
	setupUserCacheStatusDB(t)
	user := User{Id: 401, Username: "stale-status", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default"}
	require.NoError(t, DB.Create(&user).Error)

	// 调用方读到的快照。
	snapshot := user
	// 管理员在读取之后禁用该用户。
	require.NoError(t, UpdateUserStatus(user.Id, common.UserStatusDisabled))

	// 用户随后保存资料。
	snapshot.DisplayName = "changed"
	require.NoError(t, snapshot.Update(false))

	var row User
	require.NoError(t, DB.First(&row, user.Id).Error)
	require.Equal(t, common.UserStatusDisabled, row.Status,
		"资料保存不得把并发发生的禁用回滚")
	require.Equal(t, "changed", row.DisplayName)
}

func TestUserUpdateDoesNotRevertConcurrentRoleChange(t *testing.T) {
	setupUserCacheStatusDB(t)
	user := User{Id: 402, Username: "stale-role", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default"}
	require.NoError(t, DB.Create(&user).Error)

	snapshot := user
	require.NoError(t, UpdateUserRole(user.Id, common.RoleAdminUser))

	snapshot.Remark = "edited"
	require.NoError(t, snapshot.Update(false))

	var row User
	require.NoError(t, DB.First(&row, user.Id).Error)
	require.Equal(t, common.RoleAdminUser, row.Role, "资料保存不得把并发发生的角色调整回滚")
	require.Equal(t, "edited", row.Remark)
}

// 目标写入自身必须落库，否则上面的保护会变成「谁也改不了」。
func TestUpdateUserStatusAndRolePersist(t *testing.T) {
	setupUserCacheStatusDB(t)
	user := User{Id: 403, Username: "target-writes", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default"}
	require.NoError(t, DB.Create(&user).Error)

	require.NoError(t, UpdateUserStatus(user.Id, common.UserStatusDisabled))
	require.NoError(t, UpdateUserRole(user.Id, common.RoleAdminUser))

	var row User
	require.NoError(t, DB.First(&row, user.Id).Error)
	require.Equal(t, common.UserStatusDisabled, row.Status)
	require.Equal(t, common.RoleAdminUser, row.Role)
}
