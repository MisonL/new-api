package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// 身份检查必须包含软删除行：墓碑身份保持占用，硬删是唯一释放路径。
// IsOidcIdAlreadyTaken此前是唯一用 scoped查询的检查，已注销账户的
// OIDC ID可以被他人在注册/登录时重新认领。
func TestIsOidcIdAlreadyTakenIncludesSoftDeletedUsers(t *testing.T) {
	db := openTestDB(t, &User{})
	previous := DB
	DB = db
	t.Cleanup(func() { DB = previous })

	user := &User{Id: 9301, Username: "oidc-tombstone", OidcId: "oidc-tombstone-id", Status: 1}
	require.NoError(t, db.Create(user).Error)
	require.NoError(t, db.Delete(user).Error)

	require.True(t, IsOidcIdAlreadyTaken("oidc-tombstone-id"),
		"软删除账户的 OIDC ID不得被重新认领")
	require.False(t, IsOidcIdAlreadyTaken("oidc-fresh-id"))
}
