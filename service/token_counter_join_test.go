package service

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCountTokenInputStringSliceMatchesReference(t *testing.T) {
	slices := [][]string{
		nil,
		{},
		{""},
		{"a", "b", "c"},
		{"中文", "与 English", "混排 123"},
	}
	for _, parts := range slices {
		var want string
		for _, s := range parts {
			want += s
		}
		require.Equal(t, CountTextToken(want, "gpt-5"), CountTokenInput(parts, "gpt-5"))
	}
}

func BenchmarkCountTokenInputStringSlice(b *testing.B) {
	parts := make([]string, 2000)
	for i := range parts {
		parts[i] = strings.Repeat("这是一段用于拼接的中文内容。", 4)
	}
	b.ReportAllocs()
	b.SetBytes(int64(len(strings.Join(parts, ""))))
	for i := 0; i < b.N; i++ {
		_ = CountTokenInput(parts, "gpt-5")
	}
}
