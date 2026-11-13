package controller

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"github.com/stripe/stripe-go/v81"
	"github.com/stripe/stripe-go/v81/webhook"
	"gorm.io/gorm"
)

func openTopUpAckTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.TopUp{}, &model.User{}))
	return db
}

// 入账失败必须报告未完成：无条件 200 会让 Stripe 认为事件已处理，事务回滚后
// 这笔支付再没有重试入口。
func TestFulfillOrderReportsUnfulfilledWhenCreditFails(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousDB := model.DB
	previousLogDB := model.LOG_DB
	model.DB = openTopUpAckTestDB(t)
	model.LOG_DB = model.DB
	t.Cleanup(func() {
		sqlDB, err := model.DB.DB()
		if err == nil {
			_ = sqlDB.Close()
		}
		model.DB = previousDB
		model.LOG_DB = previousLogDB
	})

	// 非 pending 订单：Recharge 事务必然拒绝入账。
	require.NoError(t, model.DB.Create(&model.TopUp{
		TradeNo:         "probe-fulfill-fail",
		UserId:          1,
		Amount:          1,
		Money:           1,
		Status:          common.TopUpStatusFailed,
		PaymentProvider: model.PaymentProviderStripe,
	}).Error)

	event := stripe.Event{
		Type: stripe.EventTypeCheckoutSessionCompleted,
		Data: &stripe.EventData{Object: map[string]interface{}{"amount_total": "100"}},
	}
	fulfilled, err := fulfillOrder(context.Background(), event, "probe-fulfill-fail", "cus_probe", "127.0.0.1")
	require.False(t, fulfilled, "入账失败时 fulfillOrder 必须报告未完成")
	require.Error(t, err)
}

// 端到端钉住 handler 的响应码：验签通过的 checkout.session.completed 因本地
// 无订单而无法入账时必须回 5xx，让 Stripe 重试。若 handler 无条件 200，这条会失败。
func TestStripeWebhookReturnsServerErrorWhenFulfillmentFails(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousDB := model.DB
	previousSecret := setting.StripeWebhookSecret
	previousAPISecret := setting.StripeApiSecret
	previousPriceID := setting.StripePriceId
	model.DB = openTopUpAckTestDB(t)
	setting.StripeWebhookSecret = "whsec_topup_ack_probe"
	setting.StripeApiSecret = "sk_test_probe"
	setting.StripePriceId = "price_probe"
	t.Cleanup(func() {
		sqlDB, err := model.DB.DB()
		if err == nil {
			_ = sqlDB.Close()
		}
		model.DB = previousDB
		setting.StripeWebhookSecret = previousSecret
		setting.StripeApiSecret = previousAPISecret
		setting.StripePriceId = previousPriceID
	})

	body := `{"id":"evt_probe","type":"checkout.session.completed","data":{"object":{` +
		`"status":"complete","payment_status":"paid","client_reference_id":"missing-order",` +
		`"amount_total":"100","currency":"usd"}}}`
	payload := webhook.GenerateTestSignedPayload(&webhook.UnsignedPayload{
		Payload: []byte(body),
		Secret:  setting.StripeWebhookSecret,
	})
	// 必须经路由器请求：gin 的 c.Status 只登记在 context 上，由路由层写出。
	router := gin.New()
	router.POST("/api/user/pay/stripe/webhook", StripeWebhook)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/user/pay/stripe/webhook", strings.NewReader(string(payload.Payload)))
	request.Header.Set("Stripe-Signature", payload.Header)
	request.RemoteAddr = "127.0.0.1:12345"

	router.ServeHTTP(recorder, request)

	require.Equal(t, http.StatusInternalServerError, recorder.Code,
		"入账失败必须回 5xx 让 Stripe 重试，不能确认成功")
}
