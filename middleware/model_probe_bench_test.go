package middleware

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
)

// buildLargeClaudeBody 构造接近生产形态的 Claude Messages 请求体（约 1.4MB）：
// model 在前，messages 为主线内容，模拟 20 万+ tokens 长上下文。
func buildLargeClaudeBody(messages int) []byte {
	text := strings.Repeat("这是一段用来填充请求体的中文内容，代表对话历史中的一部分。", 40)
	q, err := common.Marshal(text)
	if err != nil {
		panic(err)
	}
	var sb strings.Builder
	sb.WriteString(`{"model":"deepseek-v4.1-flash","max_tokens":8192,"stream":true,`)
	sb.WriteString(`"system":[{"type":"text","text":"You are a helpful assistant with a long system prompt."}],`)
	sb.WriteString(`"messages":[`)
	for i := 0; i < messages; i++ {
		if i > 0 {
			sb.WriteString(",")
		}
		sb.WriteString(`{"role":"user","content":[{"type":"text","text":`)
		sb.Write(q)
		sb.WriteString(`}]}`)
	}
	sb.WriteString(`]}`)
	return []byte(sb.String())
}

// BenchmarkProbeDecodeModelRequestFields 度量 distributor 选渠时提取 model/group
// 的流式探测成本（每次请求都会走一次）。
func BenchmarkProbeDecodeModelRequestFields(b *testing.B) {
	body := buildLargeClaudeBody(400)
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := decodeModelRequestFields(bytes.NewReader(body)); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkFullUnmarshalV2 度量 controller 全量解析（common.Unmarshal，encoding/json/v2）。
func BenchmarkFullUnmarshalV2(b *testing.B) {
	body := buildLargeClaudeBody(400)
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var req dto.ClaudeRequest
		if err := common.Unmarshal(body, &req); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkFullUnmarshalV1 作为对照，度量标准库 v1 的解析成本。
func BenchmarkFullUnmarshalV1(b *testing.B) {
	body := buildLargeClaudeBody(400)
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var req dto.ClaudeRequest
		if err := json.Unmarshal(body, &req); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkMarshalV1 度量 common.Marshal（当前实现为 encoding/json v1）。
func BenchmarkMarshalV1(b *testing.B) {
	body := buildLargeClaudeBody(400)
	var req dto.ClaudeRequest
	if err := common.Unmarshal(body, &req); err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := common.Marshal(&req); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkLocateTopLevelJSONString 度量 common 现有字节级顶层定位器在同一请求体上的成本。
func BenchmarkLocateTopLevelJSONString(b *testing.B) {
	body := buildLargeClaudeBody(400)
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := common.LocateTopLevelJSONString(bytes.NewReader(body), "model"); err != nil {
			b.Fatal(err)
		}
	}
}
