package common_test

import (
	jsonv1 "encoding/json"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
)

// 既有 json_bench_test.go 的语料全部是 ASCII。生产入口（Codex/Claude 客户端 +
// 中文会话）的请求体以三字节 CJK 为主，v2 的字符串消费路径会对每个 rune 做
// UTF-8 校验，形状差异会翻转引擎排名。这组基准固定该形状，防止后续再按
// ASCII 口径做解码引擎决策。

func benchNonASCIIBody(unit string, units int) []byte {
	var sb strings.Builder
	sb.WriteString(`{"model":"deepseek-v4-pro","system":"` + strings.Repeat(unit, 20) + `","messages":[`)
	for i := 0; i < units; i++ {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString(`{"role":"user","content":[{"type":"text","text":"`)
		sb.WriteString(strings.Repeat(unit, 20))
		sb.WriteString(`"}]}`)
	}
	sb.WriteString(`],"max_tokens":1024,"stream":true,"temperature":0.7}`)
	return []byte(sb.String())
}

var (
	benchClaudeZhBody    = benchNonASCIIBody("这是一段用于测量解码性能的中文语料，包含标点与数字123。", 500)
	benchClaudeAsciiBody = benchNonASCIIBody("This is an English corpus sentence with digits 123. ", 500)
)

func benchUnmarshalBody(b *testing.B, body []byte, unmarshal func([]byte, any) error) {
	b.ReportAllocs()
	b.SetBytes(int64(len(body)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var req dto.ClaudeRequest
		if err := unmarshal(body, &req); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkUnmarshalClaudeRequestZhV1(b *testing.B) {
	benchUnmarshalBody(b, benchClaudeZhBody, jsonv1.Unmarshal)
}

func BenchmarkUnmarshalClaudeRequestZhV2(b *testing.B) {
	benchUnmarshalBody(b, benchClaudeZhBody, common.Unmarshal)
}

func BenchmarkUnmarshalClaudeRequestAsciiV1(b *testing.B) {
	benchUnmarshalBody(b, benchClaudeAsciiBody, jsonv1.Unmarshal)
}

func BenchmarkUnmarshalClaudeRequestAsciiV2(b *testing.B) {
	benchUnmarshalBody(b, benchClaudeAsciiBody, common.Unmarshal)
}
