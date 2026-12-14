package controller

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func setupUnbindOAuthTest(t *testing.T) *gin.Engine {
	t.Helper()
	setupHeaderPolicyControllerTestDB(t, &model.User{}, &model.TwoFA{}, &model.PasskeyCredential{}, &model.UserOAuthBinding{})

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(sessions.Sessions("session", cookie.NewStore([]byte("unbind-oauth-test-secret"))))
	router.GET("/login/:id", func(c *gin.Context) {
		session := sessions.Default(c)
		id, err := strconv.Atoi(c.Param("id"))
		require.NoError(t, err)
		session.Set("id", id)
		_ = session.Save()
		c.Status(http.StatusOK)
	})
	router.GET("/verify", func(c *gin.Context) {
		session := sessions.Default(c)
		session.Set(SecureVerificationSessionKey, time.Now().Unix())
		session.Set(secureVerificationMethodSessionKey, secureVerificationMethod2FA)
		_ = session.Save()
		c.Status(http.StatusOK)
	})
	// 生产由 UserAuth 从会话读出 id 写进上下文，夹具复现同一接线。
	authed := router.Group("/api/user")
	authed.Use(func(c *gin.Context) {
		if id, ok := sessions.Default(c).Get("id").(int); ok {
			c.Set("id", id)
		}
	})
	authed.DELETE("/oauth/bindings/:provider_id", UnbindCustomOAuth)
	return router
}

type unbindResult struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
}

func doUnbind(t *testing.T, router *gin.Engine, userID int, verify bool) (*httptest.ResponseRecorder, unbindResult) {
	t.Helper()
	loginRecorder := httptest.NewRecorder()
	router.ServeHTTP(loginRecorder, httptest.NewRequest(http.MethodGet, "/login/"+itoaTest(userID), nil))
	cookies := loginRecorder.Result().Cookies()
	if verify {
		verifyRecorder := httptest.NewRecorder()
		verifyReq := httptest.NewRequest(http.MethodGet, "/verify", nil)
		for _, ck := range cookies {
			verifyReq.AddCookie(ck)
		}
		router.ServeHTTP(verifyRecorder, verifyReq)
		cookies = verifyRecorder.Result().Cookies()
	}

	req := httptest.NewRequest(http.MethodDelete, "/api/user/oauth/bindings/9001", nil)
	for _, ck := range cookies {
		req.AddCookie(ck)
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, req)
	var result unbindResult
	require.NoError(t, common.UnmarshalJsonStr(recorder.Body.String(), &result))
	return recorder, result
}

func itoaTest(value int) string {
	return strconv.Itoa(value)
}

func seedUnbindUser(t *testing.T, userID int, with2FA bool) {
	t.Helper()
	require.NoError(t, model.DB.Create(&model.User{
		Id:       userID,
		Username: "unbind-" + itoaTest(userID),
		Status:   common.UserStatusEnabled,
		Quota:    100,
	}).Error)
	if with2FA {
		require.NoError(t, model.DB.Create(&model.TwoFA{
			UserId:    userID,
			Secret:    "JBSWY3DPEHPK3PXP",
			IsEnabled: true,
		}).Error)
	}
	require.NoError(t, model.DB.Create(&model.UserOAuthBinding{
		UserId:         userID,
		ProviderId:     9001,
		ProviderUserId: "external-" + itoaTest(userID),
	}).Error)
}

// 解绑登录身份属于登录凭据变更：启用了第二因素的账户只凭会话 Cookie 不能
// 完成，否则一次会话劫持就能切断受害者的第三方登录入口。
func TestUnbindCustomOAuthRequiresStepUpWhenSecondFactorEnabled(t *testing.T) {
	router := setupUnbindOAuthTest(t)
	seedUnbindUser(t, 7201, true)

	_, result := doUnbind(t, router, 7201, false)
	require.False(t, result.Success, "未通过安全验证的解绑必须被拒绝: %s", result.Message)

	var count int64
	require.NoError(t, model.DB.Model(&model.UserOAuthBinding{}).Where("user_id = ?", 7201).Count(&count).Error)
	require.Equal(t, int64(1), count, "被拒绝的请求不得删除绑定")
}

// 对照：验证窗口内的解绑必须成功，这个门禁不能把功能整个关掉。
func TestUnbindCustomOAuthSucceedsWithinVerificationWindow(t *testing.T) {
	router := setupUnbindOAuthTest(t)
	seedUnbindUser(t, 7202, true)

	_, result := doUnbind(t, router, 7202, true)
	require.True(t, result.Success, "验证窗口内的解绑必须成功: %s", result.Message)

	var count int64
	require.NoError(t, model.DB.Model(&model.UserOAuthBinding{}).Where("user_id = ?", 7202).Count(&count).Error)
	require.Zero(t, count)
}

// 没有任何第二因素的账户维持原行为：没有可验证对象时强制验证会让用户永远
// 无法解绑。
func TestUnbindCustomOAuthAllowsAccountsWithoutSecondFactor(t *testing.T) {
	router := setupUnbindOAuthTest(t)
	seedUnbindUser(t, 7203, false)

	_, result := doUnbind(t, router, 7203, false)
	require.True(t, result.Success, "无第二因素账户的解绑必须保持可用: %s", result.Message)
}
