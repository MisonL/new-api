package passkey

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// cookie store 的会话由客户端持有：PopSessionData 只是在下发的 Cookie 里删掉
// 挑战，截获的旧 Cookie 仍带着完整挑战。平台认证器签名计数常为 0（双零不触发
// 克隆警告），同一份 assertion 可以被旧 Cookie 反复重放。完成成功后写入的
// 已消费标记必须只出现在新 Cookie 里：旧 Cookie 重放拿不到标记。
func TestMarkSessionChallengeConsumedIsInvisibleToReplayedCookie(t *testing.T) {
	gin.SetMode(gin.TestMode)
	store := cookie.NewStore([]byte("passkey-session-test-secret"))

	router := gin.New()
	router.Use(sessions.Sessions("session", store))
	router.GET("/begin", func(c *gin.Context) {
		session := sessions.Default(c)
		session.Set(LoginSessionKey, `{"challenge":"challenge-abc"}`)
		require.NoError(t, session.Save())
		c.Status(http.StatusOK)
	})
	router.GET("/finish", func(c *gin.Context) {
		require.NoError(t, MarkSessionChallengeConsumed(c, "challenge-abc"))
		c.Status(http.StatusOK)
	})
	router.GET("/check", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"consumed": SessionChallengeConsumed(c, "challenge-abc")})
	})

	beginRecorder := httptest.NewRecorder()
	router.ServeHTTP(beginRecorder, httptest.NewRequest(http.MethodGet, "/begin", nil))
	originalCookies := beginRecorder.Result().Cookies()
	require.NotEmpty(t, originalCookies, "begin must issue a session cookie")

	finishReq := httptest.NewRequest(http.MethodGet, "/finish", nil)
	for _, ck := range originalCookies {
		finishReq.AddCookie(ck)
	}
	finishRecorder := httptest.NewRecorder()
	router.ServeHTTP(finishRecorder, finishReq)
	updatedCookies := finishRecorder.Result().Cookies()
	require.NotEmpty(t, updatedCookies, "finish must re-sign the session cookie")

	check := func(cookies []*http.Cookie) bool {
		req := httptest.NewRequest(http.MethodGet, "/check", nil)
		for _, ck := range cookies {
			req.AddCookie(ck)
		}
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, req)
		require.Equal(t, http.StatusOK, recorder.Code)
		return recorder.Body.String() == `{"consumed":true}`
	}

	require.True(t, check(updatedCookies), "the re-signed cookie must carry the consumed marker")
	require.False(t, check(originalCookies),
		"a replayed pre-completion cookie must not see the consumed marker")
}
