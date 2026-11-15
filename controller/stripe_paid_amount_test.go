package controller

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// Stripe 回调的 amount_total 是最小货币单位。实收入账依赖这个换算，必须
// 拒绝非法值、只接受能给美元金额的币种。
func TestStripePaidAmountUSD(t *testing.T) {
	cases := []struct {
		name     string
		total    string
		currency string
		want     float64
		ok       bool
	}{
		{"full price", "1250", "usd", 12.5, true},
		{"discounted", "625", "USD", 6.25, true},
		{"zero", "0", "USD", 0, true},
		{"missing amount", "", "USD", 0, false},
		{"negative", "-100", "USD", 0, false},
		{"zero decimal currency", "1250", "JPY", 0, false},
		{"unknown currency", "1250", "EUR", 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := stripePaidAmountUSD(tc.total, tc.currency)
			require.Equal(t, tc.ok, ok)
			if tc.ok {
				require.InDelta(t, tc.want, got, 1e-9)
			}
		})
	}
}
