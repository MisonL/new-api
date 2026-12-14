package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 密码登录只过了第一因素时，服务端只写 pending 标记、不签发正式会话。
// 如果这个中间态还能调用 Passkey 验证，攻击者只需要密码 + 一张已绑定的
// Passkey 就能完成 step-up，真正的第二因素 TOTP 从未被验证。挑战阶段必须
// 只允许通过 Verify2FALogin 提交验证码。
func TestSessionUserRejectsTwoFAPendingSession(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setupCustomOAuthJWTControllerTestDB(t)

	user := &model.User{
		Username: "twofa-pending-passkey",
		Password: "12345678",
		Role:     common.RoleCommonUser,
		Status:   common.UserStatusEnabled,
		Group:    "default",
	}
	require.NoError(t, user.Insert(0))

	router := gin.New()
	router.Use(sessions.Sessions("session", cookie.NewStore([]byte("twofa-pending-secret"))))
	router.GET("/test/login", func(c *gin.Context) {
		var dbUser model.User
		require.NoError(t, model.DB.First(&dbUser, user.Id).Error)
		session := sessions.Default(c)
		session.Set("id", dbUser.Id)
		session.Set("username", dbUser.Username)
		session.Set("role", dbUser.Role)
		session.Set("status", dbUser.Status)
		session.Set("group", dbUser.Group)
		session.Set(constant.SessionKeyIDEpoch, dbUser.SessionEpoch)
		require.NoError(t, session.Save())
		c.JSON(http.StatusOK, gin.H{"success": true})
	})
	// 模拟密码校验通过、账号启用 2FA 时的挑战中间态：只写 pending，不签发会话。
	router.GET("/test/challenge", func(c *gin.Context) {
		session := sessions.Default(c)
		session.Set(sessionKeyPendingUserID, user.Id)
		session.Set(sessionKeyPendingSessionEpoch, user.SessionEpoch)
		require.NoError(t, session.Save())
		c.JSON(http.StatusOK, gin.H{"success": true})
	})
	router.GET("/test/session-user", func(c *gin.Context) {
		current, err := getSessionUser(c)
		c.JSON(http.StatusOK, gin.H{"ok": err == nil, "id": boundId(current)})
	})

	fetch := func(path string, cookies []*http.Cookie) string {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		for _, sessionCookie := range cookies {
			req.AddCookie(sessionCookie)
		}
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, req)
		return recorder.Body.String()
	}

	login := httptest.NewRecorder()
	router.ServeHTTP(login, httptest.NewRequest(http.MethodGet, "/test/login", nil))
	cookies := login.Result().Cookies()
	require.NotEmpty(t, cookies)
	require.Contains(t, fetch("/test/session-user", cookies), `"ok":true`)

	challenge := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/test/challenge", nil)
	for _, sessionCookie := range cookies {
		req.AddCookie(sessionCookie)
	}
	router.ServeHTTP(challenge, req)
	cookies = challenge.Result().Cookies()
	require.NotEmpty(t, cookies)

	require.Contains(t, fetch("/test/session-user", cookies), `"ok":false`,
		"停留在 2FA 挑战阶段的会话不能调用 Passkey 等第二因素接口")
}
