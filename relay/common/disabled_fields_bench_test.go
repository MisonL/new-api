package common

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/dto"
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
