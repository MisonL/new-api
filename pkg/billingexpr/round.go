package billingexpr

import "math"

// QuotaRound converts a float64 quota value to int using half-away-from-zero
// rounding. Every tiered billing path (pre-consume, settlement, breakdown
// validation, log fields) MUST use this function to avoid +-1 discrepancies.
//
// 越界必须饱和而不是直接转 int：Go 规范把越界 float→int 定为实现相关，
// amd64/arm64 上得到 MinInt64，结算会把负额度当成退款，一个异常大的倍率
// 就变成"向用户加钱"。NaN 视为 0。
func QuotaRound(f float64) int {
	if math.IsNaN(f) {
		return 0
	}
	if f >= float64(math.MaxInt64) {
		return math.MaxInt64
	}
	if f <= float64(math.MinInt64) {
		return math.MinInt64
	}
	return int(math.Round(f))
}
