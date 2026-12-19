package search

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// snippet 清洗（移植 dsh cleanSnippet，§3.9.6）：
//   - 去除噪音短语（注册/登录/订阅/会员墙等）；
//   - 剥行首 markdown 标记（# 标题、[x] 任务、> 引用）；
//   - 折叠空白；
//   - 截断到上限（默认 300 字，doubao 为 2000 字）。
//
// 只在回退链出口与引擎测试统一应用一次，适配器内部不得再清洗。

const (
	defaultSnippetLimit = 300
	doubaoSnipetLimit   = 2000
)

// snippetNoiseRe 逐项对应 dsh SNIPPET_NOISE 的噪音短语。前后允许空白/标点，
// 不区分大小写；只删短语本身与紧邻分隔符，不吞掉正常句子。
var snippetNoiseRe = regexp.MustCompile(`(?i)\b(?:sign\s+up|sign\s+in|log\s+in|subscribe|member[-\s]?only|read\s+more|continue\s+reading|story\s+continues|get\s+started|install\s+app|view\s+on|medium\s+membership|unlock\s+this|become\s+a\s+patron)\b`)

// leadingMarkdownRe 剥行首 markdown 标记：标题 #、任务列表 [x]/[ ] 与 - [x]、引用 >。
var leadingMarkdownRe = regexp.MustCompile(`^\s*(?:#{1,6}\s+|(?:[-*]\s+)?\[[ xX]\]\s+|>\s*)`)

// cleanSnippet 清洗单条摘要。provider 决定长度上限（doubao 2000，其余 300）。
func cleanSnippet(provider string, snippet string) string {
	if snippet == "" {
		return ""
	}
	// BOM 会让首词匹配失败，先去掉。Go 源码里用字节转义，避免文件本身带 BOM。
	cleaned := strings.ReplaceAll(snippet, "\xef\xbb\xbf", "")
	cleaned = snippetNoiseRe.ReplaceAllString(cleaned, " ")

	lines := strings.Split(cleaned, "\n")
	for i, line := range lines {
		lines[i] = leadingMarkdownRe.ReplaceAllString(line, "")
	}
	cleaned = strings.Join(lines, " ")
	cleaned = strings.Join(strings.Fields(cleaned), " ")

	limit := defaultSnippetLimit
	if normalizeProviderID(provider) == "doubao" {
		limit = doubaoSnipetLimit
	}
	if utf8.RuneCountInString(cleaned) > limit {
		runes := []rune(cleaned)
		cleaned = string(runes[:limit])
	}
	return cleaned
}

// cleanResponseSnippets 在链出口清洗全部结果的摘要。
func cleanResponseSnippets(provider string, results []Result) {
	for i := range results {
		results[i].Snippet = cleanSnippet(provider, results[i].Snippet)
	}
}
