package openaicompat

import (
	"regexp"
	"sync"
)

var compiledRegexCache sync.Map // map[string]*regexp.Regexp

// matchAnyRegex 是协议转换规则的模型匹配谓词（设计稿 12.8 语义，迁移后保留
// 本地实现）：patterns 为空表示匹配全部非空模型名——上游 matchAnyModelPattern
// 对空 patterns 返回 false，跟进上游时不得替换为本语义；s 为空恒不匹配；
// 非法正则条目跳过、不中断其他条目的匹配。
func matchAnyRegex(patterns []string, s string) bool {
	if s == "" {
		return false
	}
	if len(patterns) == 0 {
		return true
	}
	for _, pattern := range patterns {
		if pattern == "" {
			continue
		}
		re, ok := compiledRegexCache.Load(pattern)
		if !ok {
			compiled, err := regexp.Compile(pattern)
			if err != nil {
				// Treat invalid patterns as non-matching to avoid breaking runtime traffic.
				continue
			}
			re = compiled
			compiledRegexCache.Store(pattern, re)
		}
		if re.(*regexp.Regexp).MatchString(s) {
			return true
		}
	}
	return false
}
