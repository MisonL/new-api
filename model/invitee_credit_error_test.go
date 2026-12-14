package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

// 邀请赠额发放失败时不能一边报错一边留下「赠送成功」的系统日志：用户实际
// 一分没拿到，日志却会让人以为已经给过，而这条赠送没有自动补发路径。
func TestCreditInviteeQuotaSkipsLogWhenCreditFails(t *testing.T) {
	db := openTestDB(t, &User{}, &Log{})
	previousDB := DB
	previousLogDB := LOG_DB
	DB = db
	LOG_DB = db
	previousQuotaForInvitee := common.QuotaForInvitee
	common.QuotaForInvitee = 100000
	t.Cleanup(func() {
		DB = previousDB
		LOG_DB = previousLogDB
		common.QuotaForInvitee = previousQuotaForInvitee
	})

	invitee := User{Username: "invitee-lost-credit", Password: "Password123!", Role: common.RoleCommonUser, Status: common.UserStatusEnabled}
	require.NoError(t, DB.Create(&invitee).Error)

	// 让额度写入失败：删掉 users 表，UPDATE 必然报错。
	require.NoError(t, DB.Migrator().DropTable(&User{}))

	creditInviteeQuota(invitee.Id, 42)

	var count int64
	require.NoError(t, LOG_DB.Model(&Log{}).Where("user_id = ? AND type = ?", invitee.Id, LogTypeSystem).Count(&count).Error)
	require.Zero(t, count, "a failed credit must not be logged as a successful gift")
}

func TestCreditInviteeQuotaCreditsAndLogsOnSuccess(t *testing.T) {
	db := openTestDB(t, &User{}, &Log{})
	previousDB := DB
	previousLogDB := LOG_DB
	DB = db
	LOG_DB = db
	previousQuotaForInvitee := common.QuotaForInvitee
	common.QuotaForInvitee = 100000
	t.Cleanup(func() {
		DB = previousDB
		LOG_DB = previousLogDB
		common.QuotaForInvitee = previousQuotaForInvitee
	})

	invitee := User{Username: "invitee-credited", Password: "Password123!", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: 0}
	require.NoError(t, DB.Create(&invitee).Error)

	creditInviteeQuota(invitee.Id, 42)

	var refreshed User
	require.NoError(t, DB.First(&refreshed, invitee.Id).Error)
	require.Equal(t, 100000, refreshed.Quota)

	var count int64
	require.NoError(t, LOG_DB.Model(&Log{}).Where("user_id = ? AND type = ?", invitee.Id, LogTypeSystem).Count(&count).Error)
	require.EqualValues(t, 1, count)
}
