package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 会话 cookie 是客户端签名凭证：登出只清浏览器副本时，被窃取的 cookie 在
// 有效期内仍可鉴权。回归点：Logout 曾只做 session.Clear()，服务端不吊销。
// 修复后登出递增会话世代，该用户已签发的全部会话立即失效。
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
	router.POST("/logout", func(c *gin.Context) {
		c.Set("id", 4501)
		Logout(c)
	})

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/logout", nil))
	require.Equal(t, http.StatusOK, recorder.Code)

	var epoch int64
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", 4501).
		Select("session_epoch").Scan(&epoch).Error)
	require.EqualValues(t, 1, epoch, "登出必须递增会话世代，吊销被窃取的会话")
}
