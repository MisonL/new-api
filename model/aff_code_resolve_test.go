package model

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// 邀请码解析：空码与「查不到账号」都表示不带邀请人注册；数据库故障必须
// 如实返回错误，不能与无效邀请码混为一谈，否则注册会静默丢掉邀请关系。
func TestResolveInviterIdByAffCode(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&User{}))
	t.Cleanup(func() { DB.Exec("DELETE FROM users") })

	require.NoError(t, DB.Create(&User{
		Id:       9401,
		Username: "aff-inviter",
		Password: "Password123!",
		AffCode:  "AFF1",
		Quota:    0,
		Status:   1,
	}).Error)

	inviterId, err := ResolveInviterIdByAffCode("")
	require.NoError(t, err)
	require.Zero(t, inviterId)

	inviterId, err = ResolveInviterIdByAffCode("   ")
	require.NoError(t, err)
	require.Zero(t, inviterId)

	inviterId, err = ResolveInviterIdByAffCode("NOPE")
	require.NoError(t, err, "查不到账号的邀请码不是错误")
	require.Zero(t, inviterId)

	inviterId, err = ResolveInviterIdByAffCode(" AFF1 ")
	require.NoError(t, err)
	require.Equal(t, 9401, inviterId)

	const callbackName = "test:fail_aff_code_lookup"
	require.NoError(t, DB.Callback().Query().Before("gorm:query").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "users" {
			tx.AddError(errors.New("injected affiliate lookup failure"))
		}
	}))
	t.Cleanup(func() { _ = DB.Callback().Query().Remove(callbackName) })

	_, err = ResolveInviterIdByAffCode("AFF1")
	require.Error(t, err, "数据库故障必须向上返回，不能当成无效邀请码")
}
