package common

import (
	"github.com/tidwall/gjson"
)

// scanDisabledFieldPresence 在单次顶层遍历里报告六个可删除字段是否存在。
//
// 原实现 gjson.GetManyBytes 对每个 path 各做一次完整顶层扫描（普通请求体
// 上 ~1.3-1.5ms/0.6MB）。gjson 的跳值是不做完整校验的轻量扫描，单次
// ForEach 在同形状上 ~0.35-0.5ms；jsontext.SkipValue 的完整校验版本实测
// 更慢，已否决。畸形输入的兜底由调用方承担（任何 sjson 删除失败即回退
// 原 body）：生产调用点的输入都是本服务 Marshal 出的合法 JSON，
// 用户可控的 pass-through body 根本不会进入该函数。
//
// 语义边界：
//   - 顶层重复键：任一出现即算存在（与 gjson Exists 语义一致）；
//   - stream_options.include_obfuscation 只在 stream_options 本身为对象时
//     才可能命中（与 gjson 路径一致）。
func scanDisabledFieldPresence(body []byte) (serviceTier, inferenceGeo, speed, store, safetyIdentifier, includeObfuscation bool) {
	root := gjson.ParseBytes(body)
	if !root.IsObject() {
		return
	}
	root.ForEach(func(key, value gjson.Result) bool {
		// 重复顶层键：任一出现即算存在（与 gjson GetManyBytes 的 Exists
		// 语义一致；后者取首个匹配，这里的 OR 收敛保证不会因后写覆盖）。
		switch key.String() {
		case "service_tier":
			serviceTier = serviceTier || value.Exists()
		case "inference_geo":
			inferenceGeo = inferenceGeo || value.Exists()
		case "speed":
			speed = speed || value.Exists()
		case "store":
			store = store || value.Exists()
		case "safety_identifier":
			safetyIdentifier = safetyIdentifier || value.Exists()
		case "stream_options":
			includeObfuscation = includeObfuscation || value.Get("include_obfuscation").Exists()
		}
		return true
	})
	return
}
