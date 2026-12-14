package vertex

import "github.com/QuantumNous/new-api/common"

func GetModelRegion(other string, localModelName string) string {
	// if other is json string
	if common.IsJsonObject(other) {
		m, err := common.StrToMap(other)
		if err != nil {
			return other // return original if parsing fails
		}
		//渠道配置只校验 default非空，值类型没有约束。直接做 .(string)
		//会被 {"default":123}这类可以通过校验的配置打成 panic，让整条
		//渠道的请求失败；非字符串值跳过，回退到 default / global。
		if v, ok := m[localModelName].(string); ok {
			return v
		}
		if v, ok := m["default"].(string); ok {
			return v
		}
		return "global"
	}
	return other
}
