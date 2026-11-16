package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/model"

	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 用户解绑 Passkey，通常意味着他怀疑这个第二因素已经不安全。此前只删凭证、
// 不吊销会话：已窃取的会话 Cookie 仍能继续访问直到自然过期。解绑必须和改密
// 一样递增会话世代，让其他设备上的登录立即失效。
func TestPasskeyDeleteRevokesSessions(t *testing.T) {
	setupPasskeyRegistrationGateTest(t)

	const userID = 8201
	seedPasskeyGateUser(t, userID, false, true)

	var before model.User
	require.NoError(t, model.DB.First(&before, userID).Error)

	store := cookie.NewStore([]byte("passkey-delete-revoke-secret"))
	router := gin.New()
	router.Use(sessions.Sessions("session", store))
	router.GET("/prepare", func(c *gin.Context) {
		session := sessions.Default(c)
		session.Set("id", userID)
		// 删除 Passkey 要求先通过 passkey step-up。
		session.Set(SecureVerificationSessionKey, time.Now().Unix())
		session.Set(secureVerificationMethodSessionKey, secureVerificationMethodPasskey)
		require.NoError(t, session.Save())
		c.Status(http.StatusOK)
	})
	router.DELETE("/api/user/passkey", PasskeyDelete)

	prepareRecorder := httptest.NewRecorder()
	router.ServeHTTP(prepareRecorder, httptest.NewRequest(http.MethodGet, "/prepare", nil))
	cookies := prepareRecorder.Result().Cookies()
	require.NotEmpty(t, cookies)

	deleteReq := httptest.NewRequest(http.MethodDelete, "/api/user/passkey", nil)
	for _, ck := range cookies {
		deleteReq.AddCookie(ck)
	}
	deleteRecorder := httptest.NewRecorder()
	router.ServeHTTP(deleteRecorder, deleteReq)
	require.Contains(t, deleteRecorder.Body.String(), `"success":true`, "delete should succeed: %s", deleteRecorder.Body.String())

	var after model.User
	require.NoError(t, model.DB.First(&after, userID).Error)
	require.Greater(t, after.SessionEpoch, before.SessionEpoch,
		"deleting a passkey must revoke the user's other sessions")

	var count int64
	require.NoError(t, model.DB.Model(&model.PasskeyCredential{}).Where("user_id = ?", userID).Count(&count).Error)
	require.Zero(t, count, "the credential itself must be gone")
}
