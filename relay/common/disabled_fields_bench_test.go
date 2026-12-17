package common

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
)

// 典型 /v1/chat/completions 请求体：大 messages 数组 + 少量顶层设置字段。
// 预筛在这个形状上决定每请求是否需要整包反序列化/重编码。
func benchmarkDisabledFieldsBody(withDisabled bool) []byte {
	var sb strings.Builder
	sb.WriteString(`{"model":"deepseek-v4.1-flash","messages":[`)
	for i := 0; i < 2000; i++ {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString(`{"role":"user","content":[{"type":"text","text":"`)
		sb.WriteString(strings.Repeat("中", 30))
		sb.WriteString(`"}]}`)
	}
	sb.WriteString(`],"stream":true`)
	if withDisabled {
		sb.WriteString(`,"service_tier":"flex"`)
	}
	sb.WriteString(`}`)
	return []byte(sb.String())
}

func BenchmarkHasRemovableDisabledFieldPlain(b *testing.B) {
	body := benchmarkDisabledFieldsBody(false)
	settings := dto.ChannelOtherSettings{}
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if hasRemovableDisabledField(body, settings) {
			b.Fatal("unexpected disabled field")
		}
	}
}

func BenchmarkHasRemovableDisabledFieldPresent(b *testing.B) {
	body := benchmarkDisabledFieldsBody(true)
	settings := dto.ChannelOtherSettings{}
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if !hasRemovableDisabledField(body, settings) {
			b.Fatal("expected service_tier")
		}
	}
}

// legacyRemoveDisabledFieldsForBench 是 sjson 改写前的整包 Unmarshal→Marshal
// 实现（原样复制，仅作基准参照）。
func legacyRemoveDisabledFieldsForBench(jsonData []byte, settings dto.ChannelOtherSettings) []byte {
	var data map[string]common.RawMessage
	if err := common.Unmarshal(jsonData, &data); err != nil {
		return jsonData
	}
	removeIf := func(name string, allowed bool) {
		if !allowed {
			delete(data, name)
		}
	}
	removeIf("service_tier", settings.AllowServiceTier)
	removeIf("inference_geo", settings.AllowInferenceGeo)
	removeIf("speed", settings.AllowSpeed)
	removeIf("safety_identifier", settings.AllowSafetyIdentifier)
	if settings.DisableStore {
		delete(data, "store")
	}
	if !settings.AllowIncludeObfuscation {
		if raw, exists := data["stream_options"]; exists {
			var streamOptions map[string]common.RawMessage
			if err := common.Unmarshal(raw, &streamOptions); err == nil {
				delete(streamOptions, "include_obfuscation")
				if len(streamOptions) == 0 {
					delete(data, "stream_options")
				} else {
					encoded, _ := common.Marshal(streamOptions)
					data["stream_options"] = encoded
				}
			}
		}
	}
	out, err := common.Marshal(data)
	if err != nil {
		return jsonData
	}
	return out
}

func BenchmarkRemoveDisabledFieldsPresentLegacy(b *testing.B) {
	body := benchmarkDisabledFieldsBody(true)
	settings := dto.ChannelOtherSettings{}
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		out := legacyRemoveDisabledFieldsForBench(body, settings)
		if strings.Contains(string(out), "service_tier") {
			b.Fatal("service_tier not removed")
		}
	}
}

func BenchmarkRemoveDisabledFieldsPresentSjson(b *testing.B) {
	body := benchmarkDisabledFieldsBody(true)
	settings := dto.ChannelOtherSettings{}
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		out, err := RemoveDisabledFields(body, settings, false)
		if err != nil {
			b.Fatal(err)
		}
		if strings.Contains(string(out), "service_tier") {
			b.Fatal("service_tier not removed")
		}
	}
}
