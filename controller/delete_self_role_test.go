package controller

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// DeleteSelf 用 root 角色做删除保护，但此前用 `user, _ := model.GetUserById`
// 吞掉读取错误：GetUserById 出错时返回零值用户（Role 为空），root 被当成
// 普通用户，直接走删除。删除不可逆，读不到角色必须中止。
func TestDeleteSelfAbortsWhenRoleReadFails(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := setupChannelControllerTestDB(t)

	const rootId = 4601
	require.NoError(t, db.Create(&model.User{
		Id:       rootId,
		Username: "delete-self-root",
		Password: "test-password",
		Quota:    0,
		Group:    "default",
		Role:     common.RoleRootUser,
		Status:   common.UserStatusEnabled,
	}).Error)

	const callbackName = "test:fail_user_role_read"
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "users" {
			tx.AddError(errors.New("injected user read failure"))
		}
	}))
	t.Cleanup(func() { _ = db.Callback().Query().Remove(callbackName) })

	// 先证明注入生效，避免断言因注入未命中而空过。
	require.Error(t, db.Where("id = ?", rootId).First(&model.User{}).Error, "读取注入未生效")

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodDelete, "/api/user/self", nil)
	ctx.Set("id", rootId)

	DeleteSelf(ctx)

	var response struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
	require.False(t, response.Success, "角色读取失败必须中止删除")

	require.NoError(t, db.Callback().Query().Remove(callbackName))
	var stillThere int64
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", rootId).Count(&stillThere).Error)
	require.EqualValues(t, 1, stillThere, "读取失败时不得删除账号")
}
