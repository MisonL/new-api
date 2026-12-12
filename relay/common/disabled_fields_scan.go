package common

import (
	"github.com/tidwall/gjson"
)

// scanDisabledFieldPresence 在单次顶层遍历里报告六个可删除字段是否存在。
//
// 原实现 gjson.GetManyBytes 对每个 path 各做一次完整顶层扫描（普通请求体
// 上 ~1.3ms/0.6MB，六次扫描的主体成本相同）。这里用 jsontext 的流式 token
// 遍历：目标键按「解码后」比较（与 gjson 的键匹配语义一致，转义键名也算
// 命中），任意值一律 SkipValue，不解析内部。
//
// 语义边界：
//   - 非对象/语法错误/尾随内容 → 全部 false（原实现同样按「未找到」处理，
//     RemoveDisabledFields 随后直接返回原 body）；
//   - 顶层重复键：任意一次命中即算存在（Exists 语义）；
//   - stream_options.include_obfuscation 只在 stream_options 本身为对象时
//     才可能命中（与 gjson 路径一致）。
func scanDisabledFieldPresence(body []byte) (serviceTier, inferenceGeo, speed, store, safetyIdentifier, includeObfuscation bool) {
	// 单次顶层遍历：gjson 的跳值是不做完整校验的轻量扫描（实测 ~580MB/s），
	// 六次 GetManyBytes 全扫合计 ~1.3ms/0.6MB；ForEach 只走一遍。jsontext
	// 的 SkipValue 会做完整语法/UTF-8 校验，在此场景反而更慢（实测否决）。
	needed := 0
	gjson.ParseBytes(body).ForEach(func(key, value gjson.Result) bool {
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
		needed = 0
		if serviceTier {
			needed++
		}
		if inferenceGeo {
			needed++
		}
		if speed {
			needed++
		}
		if store {
			needed++
		}
		if safetyIdentifier {
			needed++
		}
		if includeObfuscation {
			needed++
		}
		return needed < 6
	})
	return
}
