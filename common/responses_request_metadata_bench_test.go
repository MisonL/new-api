package common

import (
	"bytes"
	"strings"
	"testing"
)

// benchmarkResponsesMetadataBody 构造 Codex turn 形状的请求体：instructions
// 长文本 + input 数组（大量 message/function_call_output 条目）+ tools 数组
// （含 parameters schema）。约 1.4MB，用于量化入口元数据扫描的成本。
func benchmarkResponsesMetadataBody() []byte {
	var sb strings.Builder
	sb.WriteString(`{"model":"gpt-5.6-sol","stream":true,"instructions":"`)
	sb.WriteString(strings.Repeat("你是运行在终端里的编码代理，按用户要求修改代码。", 4000))
	sb.WriteString(`","input":[`)
	for i := 0; i < 260; i++ {
		if i > 0 {
			sb.WriteByte(',')
		}
		if i%3 == 2 {
			sb.WriteString(`{"type":"function_call_output","call_id":"call_`)
			sb.WriteString(strings.Repeat("a", 8))
			sb.WriteString(`","output":"`)
			sb.WriteString(strings.Repeat("命令输出行\\n", 120))
			sb.WriteString(`"}`)
			continue
		}
		sb.WriteString(`{"type":"message","role":"user","content":[{"type":"input_text","text":"`)
		sb.WriteString(strings.Repeat("检查这个函数并给出修复建议，注意并发与错误处理。", 30))
		sb.WriteString(`"}]}`)
	}
	sb.WriteString(`],"tools":[`)
	for i := 0; i < 24; i++ {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString(`{"type":"function","name":"shell","description":"执行命令","parameters":{"type":"object","properties":{"command":{"type":"string"}},"required":["command"]}}`)
	}
	sb.WriteString(`]}`)
	return []byte(sb.String())
}

func BenchmarkScanResponsesRequestMetadata(b *testing.B) {
	body := benchmarkResponsesMetadataBody()
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		reader := bytes.NewReader(body)
		if _, err := ScanResponsesRequestMetadata(reader, int64(len(body))); err != nil {
			b.Fatal(err)
		}
	}
}
