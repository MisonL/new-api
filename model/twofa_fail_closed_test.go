package model

import (
	"errors"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/pquerna/otp/totp"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// 二次验证成功但「已用步进取回写数据库」失败时，旧实现直接返回 (true, nil)：
// 调用方据此放行登录，而重放保护并没有落库。数据库写故障下，截获的验证码
// 在有效期内可被反复使用，且没有任何错误信号，属于静默容错。
// 这里注入一次更新失败，断言两条校验路径都 fail-closed。

func failNextTwoFAUpdate(t *testing.T) {
	t.Helper()
	callbackName := "test:fail_two_fa_update"
	require.NoError(t, DB.Callback().Update().Before("gorm:update").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "two_fas" {
			tx.AddError(errors.New("injected two_fas update failure"))
		}
	}))
	t.Cleanup(func() { _ = DB.Callback().Update().Remove(callbackName) })
}

func TestValidateTOTPAndUpdateUsageFailsClosedWhenStepPersistFails(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&TwoFA{}))
	t.Cleanup(func() {
		DB.Exec("DELETE FROM two_fas")
	})

	key, err := common.GenerateTOTPSecret("fail-closed-totp-user")
	require.NoError(t, err)
	twoFA := &TwoFA{UserId: 601, Secret: key.Secret(), IsEnabled: true}
	require.NoError(t, DB.Create(twoFA).Error)

	code, err := totp.GenerateCode(key.Secret(), time.Now().UTC())
	require.NoError(t, err)

	failNextTwoFAUpdate(t)

	ok, err := twoFA.ValidateTOTPAndUpdateUsage(code)
	require.Error(t, err, "步进写库失败必须向调用方报错，不能伪造验证成功")
	require.False(t, ok, "步进未落库时不能放行，否则重放保护失效")
}

func TestValidateBackupCodeAndUpdateUsageFailsClosedWhenUsagePersistFails(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&TwoFA{}, &TwoFABackupCode{}))
	t.Cleanup(func() {
		DB.Exec("DELETE FROM two_fas")
		DB.Exec("DELETE FROM two_fa_backup_codes")
	})

	key, err := common.GenerateTOTPSecret("fail-closed-backup-user")
	require.NoError(t, err)
	twoFA := &TwoFA{UserId: 602, Secret: key.Secret(), IsEnabled: true}
	require.NoError(t, DB.Create(twoFA).Error)

	codes, err := common.GenerateBackupCodes()
	require.NoError(t, err)
	require.NoError(t, CreateBackupCodes(602, codes))
	require.NotEmpty(t, codes)

	failNextTwoFAUpdate(t)

	// 备用码是 8 位字母数字，ValidateBackupCode 自行查库校验。
	ok, err := twoFA.ValidateBackupCodeAndUpdateUsage(codes[0])
	require.Error(t, err, "使用记录写库失败必须向调用方报错")
	require.False(t, ok)
}
