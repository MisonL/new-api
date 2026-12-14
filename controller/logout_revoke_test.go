package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 会话 cookie 是客户端签名凭证：登出只清浏览器副本时，被窃取的 cookie 在
// 有效期内仍可鉴权。回归点：Logout 读 c.GetInt("id")，而 /logout 路由上没有
// 任何写该键的鉴权中间件（登出要对未登录访客幂等返回 200，不能挂 UserAuth），
// 所以吊销分支恒不执行；旧测试用 c.Set("id", …) 手工注入，把这段死代码伪装
// 成已生效。
//
// 因此这里的请求必须只靠一条真实的已验签会话 cookie 触发吊销，与
// router/api-router.go 的注册方式（GET + DisableCache）保持一致。
func TestLogoutRevokesServerSideSessionEpoch(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := setupChannelControllerTestDB(t)

	require.NoError(t, db.Create(&model.User{
		Id:       4501,
		Username: "logout-revoke-user",
		Password: "test-password",
		Group:    "default",
		Status:   common.UserStatusEnabled,
	}).Error)

	store := cookie.NewStore([]byte("logout-test-secret-key-0123456"))
	router := gin.New()
	router.Use(sessions.Sessions("session", store))
	// 签发会话与 setupLogin 同构：只写会话，绝不碰 gin context。
	router.POST("/issue", func(c *gin.Context) {
		session := sessions.Default(c)
		session.Set("id", 4501)
		session.Set("username", "logout-revoke-user")
		if err := session.Save(); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"success": false})
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": true})
	})
	userRoute := router.Group("/api/user")
	userRoute.GET("/logout", middleware.DisableCache(), Logout)

	issue := httptest.NewRecorder()
	router.ServeHTTP(issue, httptest.NewRequest(http.MethodPost, "/issue", nil))
	require.Equal(t, http.StatusOK, issue.Code)

	logoutReq := httptest.NewRequest(http.MethodGet, "/api/user/logout", nil)
	for _, ck := range issue.Result().Cookies() {
		logoutReq.AddCookie(ck)
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, logoutReq)
	require.Equal(t, http.StatusOK, recorder.Code)
	// 登出响应会下发清空的会话 cookie，可缓存即可能被重放。
	require.Contains(t, recorder.Header().Get("Cache-Control"), "no-store")

	var epoch int64
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", 4501).
		Select("session_epoch").Scan(&epoch).Error)
	require.EqualValues(t, 1, epoch, "登出必须递增会话世代，吊销被窃取的会话")
}

// 未登录与伪造 cookie 都必须保持幂等：登出仍返回 200，但不能凭一个没有
// 验签通过的身份去改任何用户的会话世代。
func TestLogoutWithoutValidSessionDoesNotRevoke(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := setupChannelControllerTestDB(t)

	require.NoError(t, db.Create(&model.User{
		Id:       4502,
		Username: "logout-anon-user",
		Password: "test-password",
		Group:    "default",
		Status:   common.UserStatusEnabled,
	}).Error)

	store := cookie.NewStore([]byte("logout-test-secret-key-0123456"))
	router := gin.New()
	router.Use(sessions.Sessions("session", store))
	userRoute := router.Group("/api/user")
	userRoute.GET("/logout", middleware.DisableCache(), Logout)

	for name, req := range map[string]*http.Request{
		"无会话":             httptest.NewRequest(http.MethodGet, "/api/user/logout", nil),
		"未通过验签的伪造 cookie": httptest.NewRequest(http.MethodGet, "/api/user/logout", nil),
	} {
		if name != "无会话" {
			req.AddCookie(&http.Cookie{Name: "session", Value: "forged-session-value"})
		}
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, req)
		require.Equal(t, http.StatusOK, recorder.Code, name)

		var epoch int64
		require.NoError(t, db.Model(&model.User{}).Where("id = ?", 4502).
			Select("session_epoch").Scan(&epoch).Error, name)
		require.EqualValues(t, 0, epoch, "%s：没有可信身份时不得吊销任何用户", name)
	}
}
