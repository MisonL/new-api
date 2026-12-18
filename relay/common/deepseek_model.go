package common

import "strings"

// IsDeepSeekModelName reports whether a model name identifies a DeepSeek
// model, including provider-prefixed aliases such as
// deepseek-ai/DeepSeek-R1 and provider/deepseek-v4-flash.
//
// Model names are opaque strings at the routing boundary, so only provider- or
// path-like segments are inspected. This covers slash- and dot-qualified
// aliases emitted by gateways and model registries without treating embedded
// substrings such as "notdeepseek-model" as DeepSeek models.
//
// 本函数是宿主侧单一实现：service.IsDeepSeekModelName 仅为一行转发，转换设置
// 快照（ConvOptions）的 IsDeepSeekModel 钩子也指向这里。
func IsDeepSeekModelName(model string) bool {
	normalized := strings.TrimSpace(strings.ToLower(model))
	if normalized == "" {
		return false
	}
	for _, segment := range strings.FieldsFunc(normalized, func(r rune) bool {
		switch r {
		case '/', ':', '@', '|', '.':
			return true
		default:
			return false
		}
	}) {
		segment = strings.TrimSpace(segment)
		if segment == "deepseek" || strings.HasPrefix(segment, "deepseek-") || strings.HasPrefix(segment, "deepseek_") {
			return true
		}
	}
	return false
}

// HasDeepSeekModelName checks the requested, origin, and resolved upstream
// model names. Routing may rewrite the public model name, so all available
// names must participate in the capability decision.
func HasDeepSeekModelName(model string, info *RelayInfo) bool {
	models := []string{model}
	if info != nil {
		models = append(models, info.OriginModelName)
		// UpstreamModelName is only meaningful after channel metadata is attached.
		if info.ChannelMeta != nil {
			models = append(models, info.UpstreamModelName)
		}
	}
	for _, name := range models {
		if IsDeepSeekModelName(name) {
			return true
		}
	}
	return false
}
