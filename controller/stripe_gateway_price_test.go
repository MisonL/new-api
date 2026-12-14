package controller

import (
	"testing"

	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/require"
)

// genStripeLink 只按 StripePriceId × 数量收费，不读取后台配置的 AmountDiscount；
// 订单金额若把该折扣算进去，用户按原价付款却只按折后价入账。
func TestStripeGatewayPriceIgnoresConfiguredAmountDiscount(t *testing.T) {
	previousUnitPrice := setting.StripeUnitPrice
	setting.StripeUnitPrice = 8
	t.Cleanup(func() { setting.StripeUnitPrice = previousUnitPrice })

	previous := operation_setting.GetPaymentSetting().AmountDiscount
	operation_setting.GetPaymentSetting().AmountDiscount = map[int]float64{50: 0.5}
	t.Cleanup(func() { operation_setting.GetPaymentSetting().AmountDiscount = previous })

	require.InDelta(t, 50*8.0, getStripeGatewayPrice(50, "default"), 1e-9,
		"the amount Stripe charges must not include a discount Stripe never applies")

	require.InDelta(t, 50*8.0*0.5, getStripePayMoney(50, "default"), 1e-9,
		"the display price keeps showing the configured discount")
}
