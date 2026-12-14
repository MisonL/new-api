package controller

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// RequestPay 此前用 `user, _ := model.GetUserById` 吞掉用户读取错误，
// 出错时拿零值用户生成订单引用并继续调用支付接口。读取失败必须早退，
// 不能带着空用户资料发起支付。
func TestCreemRequestPayAbortsWhenUserReadFails(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := setupChannelControllerTestDB(t)

	previousProducts, previousSecret := setting.CreemProducts, setting.CreemWebhookSecret
	setting.CreemProducts = `[{"productId":"prod-test","name":"test","price":1,"currency":"usd","quota":100}]`
	setting.CreemWebhookSecret = "webhook-secret"
	t.Cleanup(func() {
		setting.CreemProducts, setting.CreemWebhookSecret = previousProducts, previousSecret
	})

	const userId = 4801
	require.NoError(t, db.Create(&model.User{
		Id:       userId,
		Username: "creem-user",
		Password: "test-password",
		Quota:    0,
		Group:    "default",
		Status:   common.UserStatusEnabled,
	}).Error)

	const callbackName = "test:fail_creem_user_read"
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "users" {
			tx.AddError(errors.New("injected user read failure"))
		}
	}))
	t.Cleanup(func() { _ = db.Callback().Query().Remove(callbackName) })

	require.Error(t, db.Where("id = ?", userId).First(&model.User{}).Error, "读取注入未生效")

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/topup/creem", strings.NewReader(
		`{"product_id":"prod-test","payment_method":"creem"}`))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set("id", userId)

	creemAdaptor.RequestPay(ctx, &CreemPayRequest{ProductId: "prod-test", PaymentMethod: model.PaymentMethodCreem})

	var response struct {
		Message string `json:"message"`
		Data    string `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
	require.Equal(t, "error", response.Message)
	require.Contains(t, response.Data, "获取用户信息失败")
}
