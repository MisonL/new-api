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

// 注册路径此前用 `inviterId, _ := model.GetUserIdByAffCode` 吞掉邀请码查询
// 错误：数据库抖动时注册静默完成但不绑定邀请人，双方奖励全部丢失且没有
// 补发路径。空码与无效码仍按「不带邀请人注册」处理，只有真实查询故障
// 必须让注册失败。
func TestRegisterAbortsWhenAffiliateLookupFails(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := setupChannelControllerTestDB(t)

	previousRegister, previousPassword := common.RegisterEnabled, common.PasswordRegisterEnabled
	previousEmailVerification := common.EmailVerificationEnabled
	common.RegisterEnabled = true
	common.PasswordRegisterEnabled = true
	common.EmailVerificationEnabled = false
	t.Cleanup(func() {
		common.RegisterEnabled, common.PasswordRegisterEnabled = previousRegister, previousPassword
		common.EmailVerificationEnabled = previousEmailVerification
	})

	const failingAffCode = "AFFDBFAIL"
	const callbackName = "test:fail_affiliate_lookup"
	require.NoError(t, db.Callback().Query().After("gorm:query").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement == nil || tx.Statement.Table != "users" {
			return
		}
		// GORM 在 query 回调之后才填充 Statement.Vars。只让邀请码解析这一步
		// 失败：按 aff_code 参数值精确匹配，占用检查用用户名/邮箱，不受影响。
		for _, arg := range tx.Statement.Vars {
			if value, ok := arg.(string); ok && value == failingAffCode {
				tx.AddError(errors.New("injected affiliate lookup failure"))
				return
			}
		}
	}))
	t.Cleanup(func() { _ = db.Callback().Query().Remove(callbackName) })

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/user/register", strings.NewReader(
		`{"username":"aff-fail-user","password":"Password123!","aff_code":"`+failingAffCode+`"}`))
	ctx.Request.Header.Set("Content-Type", "application/json")

	Register(ctx)

	var response struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
	require.False(t, response.Success, "邀请码查询失败必须让注册明确失败")
	require.NotEmpty(t, response.Message)

	var created int64
	require.NoError(t, db.Callback().Query().Remove(callbackName))
	require.NoError(t, db.Model(&model.User{}).Where("username = ?", "aff-fail-user").Count(&created).Error)
	require.Zero(t, created, "查询失败时不得留下未绑定邀请人的账号")
}
