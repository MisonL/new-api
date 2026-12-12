package service

import (
	"strings"
	"testing"
)

func estimateBenchInputs() map[string]string {
	zh := strings.Repeat("这是一段用于填充请求体的中文内容，代表对话历史中的一部分。", 8000)
	en := strings.Repeat("The quick brown fox jumps over the lazy dog, then runs again. ", 8000)
	code := strings.Repeat("func main() { fmt.Println(\"hello\", x+1); return nil } // ∑∫√ 中文注记，含标点。\n", 3000)
	return map[string]string{"zh": zh, "en": en, "code": code}
}

func BenchmarkEstimateToken(b *testing.B) {
	for name, text := range estimateBenchInputs() {
		b.Run(name, func(b *testing.B) {
			b.SetBytes(int64(len(text)))
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				_ = EstimateToken(OpenAI, text)
			}
		})
	}
}

// 同进程 A/B：estimateTokenReference 是快路径改造前的逐 rune 实现。
func BenchmarkEstimateTokenReference(b *testing.B) {
	for name, text := range estimateBenchInputs() {
		b.Run(name, func(b *testing.B) {
			b.SetBytes(int64(len(text)))
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				_ = estimateTokenReference(OpenAI, text)
			}
		})
	}
}
