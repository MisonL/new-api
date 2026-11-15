package controller

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting"
	"github.com/stretchr/testify/require"
)

// 订单金额必须与网关实际收费口径一致：Stripe 按 StripePriceId 乘数量收费，
// 订单里的 Money 只乘分组倍率时会漏掉 StripeUnitPrice 与折扣。webhook 按
// 订单金额封顶入账，两者不一致会让多收的钱不生效或被当成超额入账。
func TestStripeOrderMoneyMatchesChargedPrice(t *testing.T) {
	previousUnitPrice := setting.StripeUnitPrice
	setting.StripeUnitPrice = 8
	t.Cleanup(func() { setting.StripeUnitPrice = previousUnitPrice })

	for _, amount := range []int64{10, 50} {
		got := getStripePayMoney(float64(amount), "default")
		require.InDelta(t, float64(amount)*setting.StripeUnitPrice*common.GetTopupGroupRatio("default"), got, 1e-9)
	}
}
