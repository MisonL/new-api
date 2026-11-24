package controller

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 发送验证码的接口对任意邮箱回「已被占用」，等于把「该邮箱是否注册过」开成
// 匿名查询接口。攻击者可以先用它筛出有效账号，再对这些账号做定向撞库。
// 邮箱是否占用只能由本人通过「收到验证码」得知，接口本身必须对占用与否给出
// 同一响应。
func TestSendEmailVerificationDoesNotDiscloseEmailOccupancy(t *testing.T) {
	setupHeaderPolicyControllerTestDB(t, &model.User{})

	require.NoError(t, model.DB.Create(&model.User{
		Id:       7301,
		Username: "taken-email",
		Email:    "taken@example.com",
		Password: "hashed",
		Status:   common.UserStatusEnabled,
	}).Error)

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/api/verification", SendEmailVerification)

	send := func(email string) (*httptest.ResponseRecorder, map[string]any) {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/verification?email="+url.QueryEscape(email), nil))
		var body map[string]any
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &body))
		return recorder, body
	}

	// 邮服未配置时两条路径都会走到发送失败；关掉邮件功能再测响应形状。
	previousEmailEnabled := common.EmailVerificationEnabled
	t.Cleanup(func() { common.EmailVerificationEnabled = previousEmailEnabled })
	common.EmailVerificationEnabled = true

	_, takenBody := send("taken@example.com")
	_, freeBody := send("free@example.com")

	takenMessage, _ := takenBody["message"].(string)
	freeMessage, _ := freeBody["message"].(string)
	require.NotContains(t, takenMessage, "占用",
		"接口不得回显邮箱已被占用: %v", takenBody)
	require.Equal(t, freeMessage == "", takenMessage == "",
		"占用邮箱与未占用邮箱的成功/失败形状必须一致: taken=%v free=%v", takenBody, freeBody)
}
