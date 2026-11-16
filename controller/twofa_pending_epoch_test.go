package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
)

// 2FA 挑战 Cookie 默认活得比一次改密更久。攻击者知道旧密码时可以先拿到
// pending，等受害者改密后再用「后来取得的有效第二因素」完成登录：不绑定
// 挑战发出时的会话世代，旧密码就仍然能走通整条链路。
func newTwoFAPendingRouter() *gin.Engine {
	router := gin.New()
	router.Use(sessions.Sessions("session", cookie.NewStore([]byte("twofa-pending-test-secret"))))
	return router
}

// 直接构造挑战会话：pending 用户 + 发出挑战时的世代。
func newTwoFAPendingSession(t *testing.T, userID int, epoch int64) []*http.Cookie {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := newTwoFAPendingRouter()
	router.GET("/challenge", func(c *gin.Context) {
		session := sessions.Default(c)
		session.Set(sessionKeyPendingUsername, "pending-user")
		session.Set(sessionKeyPendingUserID, userID)
		session.Set(sessionKeyPendingSessionEpoch, epoch)
		if err := session.Save(); err != nil {
			t.Errorf("failed to save session: %v", err)
		}
		c.Status(http.StatusOK)
	})
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/challenge", nil))
	return recorder.Result().Cookies()
}

func TestTwoFAPendingSessionRejectsStaleEpochAfterPasswordChange(t *testing.T) {
	setupTwoFAGateTestDB(t)

	user := createUserForBindTest(t, "twofa-stale-pending-user")
	requireNoError := func(err error) {
		if err != nil {
			t.Fatalf("failed to bump session epoch: %v", err)
		}
	}

	// 攻击者在改密之前拿到 pending（记录的是当时的世代）。
	staleCookies := newTwoFAPendingSession(t, user.Id, user.SessionEpoch)

	// 受害者在 pending 生效期间改密：世代递增。
	requireNoError(model.DB.Model(&model.User{}).Where("id = ?", user.Id).
		Update("session_epoch", user.SessionEpoch+1).Error)

	router := newTwoFAPendingRouter()
	router.POST("/api/user/login/2fa", Verify2FALogin)

	req := httptest.NewRequest(http.MethodPost, "/api/user/login/2fa", strings.NewReader(`{"code":"000000"}`))
	req.Header.Set("Content-Type", "application/json")
	for _, ck := range staleCookies {
		req.AddCookie(ck)
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, req)

	var result struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	if err := common.UnmarshalJsonStr(recorder.Body.String(), &result); err != nil {
		t.Fatalf("unexpected response %q: %v", recorder.Body.String(), err)
	}
	if result.Success {
		t.Fatalf("a pending challenge issued before a password change must not complete login, got %s", recorder.Body.String())
	}
	if !strings.Contains(result.Message, "会话已过期") {
		t.Fatalf("expected the stale pending session to be rejected as expired, got %q", result.Message)
	}
}

// 反方向：挑战与当前世代一致时不能被误杀。这里只断言校验函数本身。
func TestTwoFAPendingSessionEpochAcceptsCurrentEpoch(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := newTwoFAPendingRouter()
	var got int64
	var ok bool
	router.GET("/check", func(c *gin.Context) {
		got, ok = twoFAPendingSessionEpoch(sessions.Default(c))
		c.Status(http.StatusOK)
	})
	router.GET("/seed", func(c *gin.Context) {
		session := sessions.Default(c)
		session.Set(sessionKeyPendingSessionEpoch, int64(5))
		if err := session.Save(); err != nil {
			t.Errorf("failed to save session: %v", err)
		}
		c.Status(http.StatusOK)
	})

	seed := httptest.NewRecorder()
	router.ServeHTTP(seed, httptest.NewRequest(http.MethodGet, "/seed", nil))
	check := httptest.NewRequest(http.MethodGet, "/check", nil)
	for _, ck := range seed.Result().Cookies() {
		check.AddCookie(ck)
	}
	router.ServeHTTP(httptest.NewRecorder(), check)
	if !ok || got != 5 {
		t.Fatalf("expected the recorded epoch 5, got ok=%v epoch=%d", ok, got)
	}
}
