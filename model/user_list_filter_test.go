package model

import (
	"fmt"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// 用户表格的状态/角色/分组筛选只挂在 URL 上：前端只把 p / page_size 发给
// 服务端，筛选在已拉取的那一页内做，而分页总数来自全量用户数。结果是
// 「筛选后仍显示全量页码、翻页后可能是空页」，筛选与分页对不上。
//
// ListUsers 让服务端承担这三个筛选，Count 与取数用同一组条件，分页与总数
// 才能一致。
func TestListUsersAppliesStatusRoleGroupFilters(t *testing.T) {
	previousDB := DB
	// -count=N 会重跑同一函数：固定 DSN 的共享内存库跨轮存活，固定主键
	// 的播种行会让第二轮 Create 撞 users.id UNIQUE；每轮唯一 DSN 并关连接。
	dsn := fmt.Sprintf("file:list_users_filter_test_%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&User{}))
	DB = db
	t.Cleanup(func() {
		DB = previousDB
		if sqlDB, closeErr := db.DB(); closeErr == nil {
			_ = sqlDB.Close()
		}
	})
	KeyColumn()

	rows := []*User{
		{Id: 1, Username: "enabled-user", AffCode: "affenabled-user", Status: common.UserStatusEnabled, Role: common.RoleCommonUser, Group: "vip"},
		{Id: 2, Username: "disabled-user", AffCode: "affdisabled-user", Status: common.UserStatusDisabled, Role: common.RoleCommonUser, Group: "vip"},
		{Id: 3, Username: "enabled-admin", AffCode: "affenabled-admin", Status: common.UserStatusEnabled, Role: common.RoleAdminUser, Group: "default"},
		{Id: 4, Username: "disabled-admin", AffCode: "affdisabled-admin", Status: common.UserStatusDisabled, Role: common.RoleAdminUser, Group: "default"},
	}
	for _, row := range rows {
		require.NoError(t, DB.Create(row).Error)
	}
	// 软删除一行：列表默认应排除它，delete 筛选才返回。
	require.NoError(t, DB.Delete(&User{}, 4).Error)

	names := func(users []*User) []string {
		out := make([]string, 0, len(users))
		for _, u := range users {
			out = append(out, u.Username)
		}
		return out
	}

	// 未筛选时保持旧行为：软删除用户仍在列表里（前端显示「已删除」）。
	all, total, err := ListUsers(UserListFilter{}, 0, 50)
	require.NoError(t, err)
	require.EqualValues(t, 4, total)
	require.ElementsMatch(t, []string{"enabled-user", "disabled-user", "enabled-admin", "disabled-admin"}, names(all))

	disabled, total, err := ListUsers(UserListFilter{Status: []string{"2"}}, 0, 50)
	require.NoError(t, err)
	require.EqualValues(t, 1, total, "总数必须按筛选后的行数统计")
	require.Equal(t, []string{"disabled-user"}, names(disabled))

	// 角色筛选不隐含状态过滤，软删除的管理员也在结果里（与未筛选时的口径一致）。
	admins, total, err := ListUsers(UserListFilter{Role: []string{"10"}}, 0, 50)
	require.NoError(t, err)
	require.EqualValues(t, 2, total)
	require.ElementsMatch(t, []string{"enabled-admin", "disabled-admin"}, names(admins))

	vip, total, err := ListUsers(UserListFilter{Group: "vip"}, 0, 50)
	require.NoError(t, err)
	require.EqualValues(t, 2, total)
	require.ElementsMatch(t, []string{"enabled-user", "disabled-user"}, names(vip))

	deleted, total, err := ListUsers(UserListFilter{Status: []string{"deleted"}}, 0, 50)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Equal(t, []string{"disabled-admin"}, names(deleted))

	// 分页必须落在筛选后的结果上：第 1 页 1 条、第 2 页 1 条。
	page1, total, err := ListUsers(UserListFilter{Group: "vip"}, 0, 1)
	require.NoError(t, err)
	require.EqualValues(t, 2, total)
	require.Len(t, page1, 1)
	page2, _, err := ListUsers(UserListFilter{Group: "vip"}, 1, 1)
	require.NoError(t, err)
	require.Len(t, page2, 1)
	require.NotEqual(t, page1[0].Id, page2[0].Id)
}
