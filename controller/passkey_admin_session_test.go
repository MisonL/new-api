package controller

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 管理员重置 Passkey 此前既不写审计日志，也不吊销会话：目标用户只剩
// Passkey 一种登录方式时，旧的会话 Cookie 仍然有效，「重置」没有实际效果。
func TestAdminResetPasskeyAuditsAndRevokesSessionsWhenLastCredentialRemoved(t *testing.T) {
	setupCustomOAuthJWTControllerTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.PasskeyCredential{}))

	// 只有 Passkey、没有密码与第三方绑定的用户。
	require.NoError(t, model.DB.Create(&model.User{
		Id:       21,
		Username: "passkey-only",
		Role:     common.RoleCommonUser,
		Status:   common.UserStatusEnabled,
	}).Error)
	require.NoError(t, model.DB.Create(&model.PasskeyCredential{
		UserID: 21, CredentialID: "cred-21", PublicKey: "pk",
	}).Error)

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodDelete, "/api/user/21/reset_passkey", nil)
	c.Params = gin.Params{{Key: "id", Value: "21"}}
	c.Set("id", 900)
	c.Set("role", common.RoleRootUser)
	c.Set("username", "root-admin")
	AdminResetPasskey(c)

	require.Equal(t, http.StatusOK, w.Code)

	var user model.User
	require.NoError(t, model.DB.First(&user, 21).Error)
	require.EqualValues(t, 1, user.SessionEpoch, "sessions of an account with no remaining login method must be revoked")

	var stored model.Log
	require.NoError(t, model.DB.Where("user_id = ? AND type = ?", 21, model.LogTypeManage).Last(&stored).Error)
	require.Contains(t, stored.Content, "Passkey")
	other, err := common.StrToMap(stored.Other)
	require.NoError(t, err)
	adminInfo := other["admin_info"].(map[string]interface{})
	require.EqualValues(t, 900, adminInfo["admin_id"])
}

// 有密码可登录的用户：重置 Passkey 不应把其他设备上正常的密码登录踢下线。
func TestAdminResetPasskeyKeepsSessionsWhenPasswordRemains(t *testing.T) {
	setupCustomOAuthJWTControllerTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.PasskeyCredential{}))

	require.NoError(t, model.DB.Create(&model.User{
		Id:       22,
		Username: "passkey-plus-password",
		Password: "hashed-password",
		Role:     common.RoleCommonUser,
		Status:   common.UserStatusEnabled,
	}).Error)
	require.NoError(t, model.DB.Create(&model.PasskeyCredential{
		UserID: 22, CredentialID: "cred-22", PublicKey: "pk",
	}).Error)

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodDelete, "/api/user/22/reset_passkey", nil)
	c.Params = gin.Params{{Key: "id", Value: strconv.Itoa(22)}}
	c.Set("id", 900)
	c.Set("role", common.RoleRootUser)
	AdminResetPasskey(c)

	require.Equal(t, http.StatusOK, w.Code)

	var user model.User
	require.NoError(t, model.DB.First(&user, 22).Error)
	require.EqualValues(t, 0, user.SessionEpoch)
}

// 只有自定义 OAuth 绑定、没有密码与内置第三方 ID 的用户：绑定记在
// user_oauth_bindings 表里，重置 Passkey 之后仍能通过该 OAuth 登录，
// 会话不应被吊销。
func TestAdminResetPasskeyKeepsSessionsWhenCustomOAuthRemains(t *testing.T) {
	setupCustomOAuthJWTControllerTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.PasskeyCredential{}, &model.UserOAuthBinding{}))

	require.NoError(t, model.DB.Create(&model.User{
		Id:       23,
		Username: "passkey-plus-custom-oauth",
		Role:     common.RoleCommonUser,
		Status:   common.UserStatusEnabled,
	}).Error)
	require.NoError(t, model.DB.Create(&model.UserOAuthBinding{
		UserId: 23, ProviderId: 1, ProviderUserId: "oauth-subject-23",
	}).Error)
	require.NoError(t, model.DB.Create(&model.PasskeyCredential{
		UserID: 23, CredentialID: "cred-23", PublicKey: "pk",
	}).Error)

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodDelete, "/api/user/23/reset_passkey", nil)
	c.Params = gin.Params{{Key: "id", Value: strconv.Itoa(23)}}
	c.Set("id", 900)
	c.Set("role", common.RoleRootUser)
	AdminResetPasskey(c)

	require.Equal(t, http.StatusOK, w.Code)

	var user model.User
	require.NoError(t, model.DB.First(&user, 23).Error)
	require.EqualValues(t, 0, user.SessionEpoch, "custom OAuth binding is still a login method; sessions must stay valid")
}
