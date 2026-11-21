package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

// 兑换码额度由创建者任意指定。若允许创建者兑换自己的码，管理员就能绕过
// 补单与用户管理里的同级加额度护栏，直接给自己发无限额度。这里断言自兑
// 被拒绝且码保持可用，其他人兑换仍能正常入账。
func TestRedeemRejectsCreatorSelfRedeem(t *testing.T) {
	db := openTestDB(t, &User{}, &Redemption{}, &Log{})
	previousDB, previousLogDB := DB, LOG_DB
	DB, LOG_DB = db, db
	t.Cleanup(func() { DB, LOG_DB = previousDB, previousLogDB })

	require.NoError(t, db.Create(&User{
		Id: 9611, Username: "redeem-code-creator", AffCode: "creator-aff", Password: "test-password",
		Quota: 0, Group: "default", Status: common.UserStatusEnabled,
	}).Error)
	require.NoError(t, db.Create(&User{
		Id: 9612, Username: "redeem-code-recipient", AffCode: "recipient-aff", Password: "test-password",
		Quota: 0, Group: "default", Status: common.UserStatusEnabled,
	}).Error)

	code := &Redemption{
		UserId:      9611,
		Key:         "creator-self-redeem-code",
		Status:      common.RedemptionCodeStatusEnabled,
		Quota:       500,
		CreatedTime: common.GetTimestamp(),
	}
	require.NoError(t, db.Create(code).Error)

	_, err := Redeem(code.Key, 9611)
	require.Error(t, err, "创建者不得兑换自己生成的兑换码")

	var stored Redemption
	require.NoError(t, db.First(&stored, code.Id).Error)
	require.Equal(t, common.RedemptionCodeStatusEnabled, stored.Status,
		"被拒绝的自兑不得把兑换码标记为已使用")
	var creator User
	require.NoError(t, db.First(&creator, 9611).Error)
	require.Equal(t, 0, creator.Quota, "被拒绝的自兑不得给创建者加额度")

	quota, err := Redeem(code.Key, 9612)
	require.NoError(t, err)
	require.Equal(t, 500, quota)

	var recipient User
	require.NoError(t, db.First(&recipient, 9612).Error)
	require.Equal(t, 500, recipient.Quota)
	require.NoError(t, db.First(&stored, code.Id).Error)
	require.Equal(t, common.RedemptionCodeStatusUsed, stored.Status)
	require.Equal(t, 9612, stored.UsedUserId)
}
