// smartTruncate：dsh-union-search 的行边界截断移植。
//
// limit 内优先切在最后一个换行，次选空格（均需在 limit 80% 之后），代理对
// 不拆（Go 按 rune 切片天然保证），窗口内 ```/~~~ 行数为奇时切点回退到最后
// 一个围栏行之前（未闭合围栏会让下游把后续一切当代码），末尾加 "\n…"。
//
// 来源：dsh-union-search v0.10.x, MIT, https://github.com/drscrewdriver/dsh-union-search
package search

import (
	"regexp"
	"strings"
)

const (
	// DefaultMaxFetchChars 与 operation_setting.DefaultMaxFetchChars 一致；
	// 常量复制而非引用，保持 search 包不依赖 setting 包（依赖方向约束）。
	DefaultMaxFetchChars     = 20000
	HardMaxFetchChars        = 60000
	challengeBodyRuneLimit   = 1500
	jsShellByteThreshold     = 5000
	jsShellTextRuneThreshold = 200
	fieldValueLimit          = 500
)

var mdTruncateFenceRe = regexp.MustCompile(`^[ \t]*(?:` + "```" + `|~~~)`)

// SmartTruncate 按行/空格边界安全截断。limit 是 rune 数。
func SmartTruncate(text string, limit int) string {
	if limit <= 0 {
		return ""
	}
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	cut := limit
	threshold := int(float64(limit) * 0.8)
	nlIdx, spIdx := -1, -1
	for i := limit - 1; i >= 0 && i > threshold; i-- {
		if nlIdx == -1 && runes[i] == '\n' {
			nlIdx = i
		}
		if spIdx == -1 && runes[i] == ' ' {
			spIdx = i
		}
		if nlIdx != -1 && spIdx != -1 {
			break
		}
	}
	switch {
	case nlIdx > threshold:
		cut = nlIdx
	case spIdx > threshold:
		cut = spIdx
	}

	// 围栏安全：逐行扫描窗口，奇数个围栏行时回退到最后一个围栏行起点之前。
	fenceCount := 0
	lastFenceLineStart := -1
	lineStart := 0
	for i := 0; i <= cut; i++ {
		if i == cut || runes[i] == '\n' {
			line := string(runes[lineStart:i])
			if mdTruncateFenceRe.MatchString(line) {
				fenceCount++
				lastFenceLineStart = lineStart
			}
			lineStart = i + 1
		}
	}
	if fenceCount%2 == 1 && lastFenceLineStart >= 0 && lastFenceLineStart < cut {
		cut = lastFenceLineStart
	}
	return strings.TrimRight(string(runes[:cut]), " \t\r\n") + "\n…"
}
