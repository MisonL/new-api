package common

import "testing"

func TestParseRequestIntervalSeconds(t *testing.T) {
	// 空值表示未配置：保持历史行为，批量渠道操作不设间隔。
	if got := parseRequestIntervalSeconds(""); got != 0 {
		t.Fatalf("empty input: got %d, want 0", got)
	}
	if got := parseRequestIntervalSeconds("10"); got != 10 {
		t.Fatalf("valid input: got %d, want 10", got)
	}
	// 非数字与负数都不能变成正间隔，也不能 panic；返回 0 并留下日志。
	for _, raw := range []string{"abc", "10s", "1.5", "-3"} {
		if got := parseRequestIntervalSeconds(raw); got != 0 {
			t.Fatalf("invalid input %q: got %d, want 0", raw, got)
		}
	}
}
