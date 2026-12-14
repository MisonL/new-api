package controller

import (
	"testing"

	"github.com/QuantumNous/new-api/setting"
	"github.com/stretchr/testify/require"
)

// getWaffoPayMoney 只产出美元金额（Waffo 只接受 USD 计价）。订单币种如果跟随
// 配置变成别的币种，网关会按该币种理解这个美元数值，实收与入账就对不上。
func TestWaffoOrderCurrencyIsAlwaysUSD(t *testing.T) {
	previous := setting.WaffoCurrency
	t.Cleanup(func() { setting.WaffoCurrency = previous })

	for _, configured := range []string{"", "USD", "CNY", "JPY"} {
		setting.WaffoCurrency = configured
		require.Equal(t, "USD", getWaffoCurrency(),
			"configured %q must not change the order currency away from USD", configured)
	}
}

func TestFormatWaffoAmountForUSD(t *testing.T) {
	require.Equal(t, "12.50", formatWaffoAmount(12.5, "USD"))
}
