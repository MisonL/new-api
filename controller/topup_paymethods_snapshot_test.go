package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 充值页在全局支付方式快照上追加 Stripe/Waffo 等开关项。快照的底层数组归
// 全局所有，容量有余时 append 会直接写进去，污染其它请求读到的列表；并且
// 与保存设置的并发替换构成数据竞争。回归点：payMethods 曾直接取自全局
// 切片并在其上 append。
func TestGetTopUpInfoDoesNotMutatePayMethodsSnapshot(t *testing.T) {
	gin.SetMode(gin.TestMode)

	originalPayMethods := operation_setting.PayMethods2JsonString()
	previousStripeSecret, previousStripeWebhook, previousStripePriceID := setting.StripeApiSecret, setting.StripeWebhookSecret, setting.StripePriceId
	t.Cleanup(func() {
		require.NoError(t, operation_setting.UpdatePayMethodsByJsonString(originalPayMethods))
		setting.StripeApiSecret = previousStripeSecret
		setting.StripeWebhookSecret = previousStripeWebhook
		setting.StripePriceId = previousStripePriceID
	})

	// 三条目列表在 append 增长下容量为 4，旧实现的 append 会原地写入共享
	// 数组的 len 之外位置：len 不变，JSON 输出看不出，但底层数组已被污染，
	// 并发请求各自的追加会互相覆盖。比较「整个容量范围」才能观察到。
	require.NoError(t, operation_setting.UpdatePayMethodsByJsonString(
		`[{"type":"alipay"},{"type":"wxpay"},{"type":"custom1"}]`))
	before := operation_setting.PayMethods2JsonString()
	snapshot := operation_setting.PayMethodsSnapshot()
	require.Greater(t, cap(snapshot), len(snapshot), "本用例依赖富余容量暴露原地写入")
	fullBefore := append([]map[string]string(nil), snapshot[:cap(snapshot)]...)

	setting.StripeApiSecret = "sk-test"
	setting.StripeWebhookSecret = "whsec-test"
	setting.StripePriceId = "price-test"

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/topup/info", nil)

	GetTopUpInfo(ctx)

	require.Equal(t, http.StatusOK, recorder.Code)
	require.Contains(t, recorder.Body.String(), "stripe", "响应里应包含动态追加的 Stripe 支付方式")
	require.Equal(t, before, operation_setting.PayMethods2JsonString(),
		"页面拼装不得修改全局支付方式快照")
	require.False(t, operation_setting.ContainsPayMethod("stripe"),
		"全局列表中不得出现仅在响应里追加的支付方式")
	after := operation_setting.PayMethodsSnapshot()
	require.Equal(t, len(snapshot), len(after))
	fullAfter := append([]map[string]string(nil), after[:cap(after)]...)
	require.Equal(t, fullBefore, fullAfter, "共享底层数组不得被原地写入")
}
