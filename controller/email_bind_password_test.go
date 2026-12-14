package controller

import (
	"bytes"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 绑定/更换恢复邮箱属于登录凭据变更。只凭会话 Cookie就能改写邮箱，随后用
// 密码重置接口拿到新密码即可接管账户，改密也收不回来。账户已有密码时必须
// 再次验证当前密码。
func newEmailBindPasswordTestRouter(t *testing.T, userId int) (*httptest.Server, *http.Client) {
	t.Helper()
	router := gin.New()
	store := cookie.NewStore([]byte("email-bind-password-test-secret"))
	router.Use(sessions.Sessions("session", store))
	router.POST("/test/login", func(c *gin.Context) {
		session := sessions.Default(c)
		session.Set("id", userId)
		if err := session.Save(); err != nil {
			c.Status(http.StatusInternalServerError)
			return
		}
		c.Status(http.StatusNoContent)
	})
	router.POST("/api/oauth/email/bind", EmailBind)

	server := httptest.NewServer(router)
	t.Cleanup(server.Close)
	jar, err := cookiejar.New(nil)
	require.NoError(t, err)
	client := &http.Client{Jar: jar}

	response, err := client.Post(server.URL+"/test/login", "application/json", nil)
	require.NoError(t, err)
	require.NoError(t, response.Body.Close())
	require.Equal(t, http.StatusNoContent, response.StatusCode)
	return server, client
}

func postEmailBind(t *testing.T, client *http.Client, serverURL string, payload map[string]any) oauthJWTAPIResponse {
	t.Helper()
	body, err := common.Marshal(payload)
	require.NoError(t, err)
	response, err := client.Post(serverURL+"/api/oauth/email/bind", "application/json", bytes.NewReader(body))
	require.NoError(t, err)
	defer response.Body.Close()
	var result oauthJWTAPIResponse
	require.NoError(t, common.DecodeJson(response.Body, &result))
	return result
}

func TestEmailBindRequiresCurrentPasswordForPasswordAccounts(t *testing.T) {
	setupCustomOAuthJWTControllerTestDB(t)
	const userId = 6201
	hash, err := common.Password2Hash("current-password-1")
	require.NoError(t, err)
	require.NoError(t, model.DB.Create(&model.User{
		Id: userId, Username: "email-bind-password", Password: hash,
		Status: common.UserStatusEnabled, Role: 1,
	}).Error)

	server, client := newEmailBindPasswordTestRouter(t, userId)
	email := "bind-password@example.com"
	code := "246810"
	common.RegisterVerificationCodeWithKey(email, code, common.EmailVerificationPurpose)
	t.Cleanup(func() { common.DeleteKey(email, common.EmailVerificationPurpose) })

	missing := postEmailBind(t, client, server.URL, map[string]any{"email": email, "code": code})
	require.False(t, missing.Success, "密码账户缺少当前密码时不得绑定邮箱")

	wrong := postEmailBind(t, client, server.URL, map[string]any{"email": email, "code": code, "password": "wrong-password"})
	require.False(t, wrong.Success, "当前密码错误时不得绑定邮箱")

	var stored model.User
	require.NoError(t, model.DB.First(&stored, userId).Error)
	require.Empty(t, stored.Email, "校验失败不得改写邮箱")

	ok := postEmailBind(t, client, server.URL, map[string]any{"email": email, "code": code, "password": "current-password-1"})
	require.True(t, ok.Success, "当前密码正确时应允许绑定")

	require.NoError(t, model.DB.First(&stored, userId).Error)
	require.Equal(t, email, stored.Email)
}

// OAuth账户没有密码可验证，绑定邮箱仍按会话放行（路由已挂 UserAuth，
// 请求必须同时带当前用户的 New-Api-User）。
func TestEmailBindAllowsOAuthAccountsWithoutPassword(t *testing.T) {
	setupCustomOAuthJWTControllerTestDB(t)
	const userId = 6202
	require.NoError(t, model.DB.Create(&model.User{
		Id: userId, Username: "email-bind-oauth", Password: "",
		Status: common.UserStatusEnabled, Role: 1,
	}).Error)

	server, client := newEmailBindPasswordTestRouter(t, userId)
	email := "bind-oauth@example.com"
	code := "135790"
	common.RegisterVerificationCodeWithKey(email, code, common.EmailVerificationPurpose)
	t.Cleanup(func() { common.DeleteKey(email, common.EmailVerificationPurpose) })

	result := postEmailBind(t, client, server.URL, map[string]any{"email": email, "code": code})
	require.True(t, result.Success)

	var stored model.User
	require.NoError(t, model.DB.First(&stored, userId).Error)
	require.Equal(t, email, stored.Email)
}
