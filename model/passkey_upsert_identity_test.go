package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func newPasskeyUsageTestDB(t *testing.T) {
	t.Helper()
	db := openTestDB(t, &PasskeyCredential{})
	previousDB := DB
	DB = db
	t.Cleanup(func() { DB = previousDB })
}

// 登录回写在 assertion 验证之后、2FA 门控之前。这期间管理员重置了该 Passkey
// （或用户换绑），未结束的登录请求若按旧实现「按 user_id 删了再插」，会把旧
// 凭证重新插回去，重置被无声撤销。登录回写必须只更新本次已验证的那条，凭证
// 已不存在时明确失败。
func TestUpdatePasskeyCredentialUsageDoesNotResurrectRemovedCredential(t *testing.T) {
	newPasskeyUsageTestDB(t)

	const userID = 8123
	original := &PasskeyCredential{
		UserID:       userID,
		CredentialID: "cred-removed-during-login",
		PublicKey:    "pk-old",
		SignCount:    1,
	}
	require.NoError(t, DB.Create(original).Error)

	require.NoError(t, DeletePasskeyByUserID(userID))

	err := UpdatePasskeyCredentialUsage(&PasskeyCredential{
		UserID:       userID,
		CredentialID: "cred-removed-during-login",
		PublicKey:    "pk-old",
		SignCount:    2,
	})
	require.Error(t, err, "write-back for a credential removed mid-login must fail, not re-insert it")

	var count int64
	require.NoError(t, DB.Unscoped().Model(&PasskeyCredential{}).Where("user_id = ?", userID).Count(&count).Error)
	require.Zero(t, count, "a credential deleted during the login flow must stay deleted")
}

// 凭证仍在时，登录回写要落计数与使用时间；换绑到别的新凭证后，旧凭证的回写
// 也不能把用户的当前凭证改掉。
func TestUpdatePasskeyCredentialUsageUpdatesOnlyTheVerifiedCredential(t *testing.T) {
	newPasskeyUsageTestDB(t)

	const userID = 8124
	require.NoError(t, DB.Create(&PasskeyCredential{
		UserID:       userID,
		CredentialID: "cred-old",
		PublicKey:    "pk-old",
		SignCount:    5,
	}).Error)
	require.NoError(t, DB.Create(&PasskeyCredential{
		UserID:       userID + 1,
		CredentialID: "cred-other-user",
		PublicKey:    "pk-other",
		SignCount:    1,
	}).Error)

	require.NoError(t, UpdatePasskeyCredentialUsage(&PasskeyCredential{
		UserID:       userID,
		CredentialID: "cred-old",
		PublicKey:    "pk-old",
		SignCount:    6,
	}))

	var stored PasskeyCredential
	require.NoError(t, DB.Where("credential_id = ?", "cred-old").First(&stored).Error)
	require.EqualValues(t, 6, stored.SignCount, "sign counter of the verified credential must be persisted")

	var other PasskeyCredential
	require.NoError(t, DB.Where("credential_id = ?", "cred-other-user").First(&other).Error)
	require.EqualValues(t, 1, other.SignCount, "another user's credential must be untouched")

	// 凭证不属于该用户（例如 userHandle 被伪造）时不得更新。
	err := UpdatePasskeyCredentialUsage(&PasskeyCredential{
		UserID:       userID + 2,
		CredentialID: "cred-old",
		SignCount:    99,
	})
	require.ErrorIs(t, err, ErrFriendlyPasskeyNotFound)
	require.NoError(t, DB.Where("credential_id = ?", "cred-old").First(&stored).Error)
	require.EqualValues(t, 6, stored.SignCount)
}

// 注册/换绑路径保持「替换」语义：写入后该用户只有新凭证一条。
func TestUpsertPasskeyCredentialReplacesUserCredential(t *testing.T) {
	newPasskeyUsageTestDB(t)

	const userID = 8125
	require.NoError(t, DB.Create(&PasskeyCredential{
		UserID:       userID,
		CredentialID: "cred-before-rebind",
		PublicKey:    "pk-old",
	}).Error)
	require.NoError(t, UpsertPasskeyCredential(&PasskeyCredential{
		UserID:       userID,
		CredentialID: "cred-after-rebind",
		PublicKey:    "pk-new",
	}))

	var stored []PasskeyCredential
	require.NoError(t, DB.Where("user_id = ?", userID).Find(&stored).Error)
	require.Len(t, stored, 1)
	require.Equal(t, "cred-after-rebind", stored[0].CredentialID)
}
