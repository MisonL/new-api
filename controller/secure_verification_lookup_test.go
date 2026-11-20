package controller

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// UniversalVerify 此前用 `twoFA, _ := model.GetTwoFAByUserId` 并把 passkey 的
// 任何错误都当成「未绑定」。两个 getter 都把「未绑定」归一化为
// (nil, nil)/ErrPasskeyNotFound；真实 DB 错误不能再把验证门显示成「用户未
// 启用 2FA 或 Passkey」而放行后续安装/切换流程。
func TestUniversalVerifyReportsVerificationLookupErrors(t *testing.T) {
	gin.SetMode(gin.TestMode)

	for index, table := range []string{"two_fas", "passkey_credentials"} {
		t.Run(table, func(t *testing.T) {
			db := setupChannelControllerTestDB(t)
			require.NoError(t, db.AutoMigrate(&model.TwoFA{}, &model.PasskeyCredential{}))

			userId := 4700 + index
			require.NoError(t, db.Create(&model.User{
				Id:       userId,
				Username: "verify-lookup-user",
				Password: "test-password",
				Quota:    0,
				Group:    "default",
				Status:   common.UserStatusEnabled,
			}).Error)

			callbackName := "test:fail_verify_lookup"
			require.NoError(t, db.Callback().Query().Before("gorm:query").Register(callbackName, func(tx *gorm.DB) {
				// FillUserById 先读 users（不能在这里失败），验证方式查询读
				// two_fas/passkey_credentials 时注入故障。
				if tx.Statement != nil && tx.Statement.Table == table {
					tx.AddError(errors.New("injected verification lookup failure"))
				}
			}))
			t.Cleanup(func() { _ = db.Callback().Query().Remove(callbackName) })

			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Request = httptest.NewRequest(http.MethodPost, "/api/verify",
				strings.NewReader(`{"method":"2fa","code":"123456"}`))
			ctx.Request.Header.Set("Content-Type", "application/json")
			ctx.Set("id", userId)

			UniversalVerify(ctx)

			var response struct {
				Success bool   `json:"success"`
				Message string `json:"message"`
			}
			require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
			require.False(t, response.Success)
			require.NotContains(t, response.Message, "未启用2FA或Passkey",
				"DB 查询失败不能被伪装成未绑定")
		})
	}
}
