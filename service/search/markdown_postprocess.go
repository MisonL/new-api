// Markdown 后处理与截断：dsh-union-search postprocessMarkdown 逐行移植。
//
// 输出清洗在宿主同款转换之上补门户页脏输出后处理，全部行级操作、代码围栏
// （```/~~~）内容原样不动：
//   - 嵌套表抢救（<br> 折行 + \| 转义还原）、collapse 垃圾裁除、全空管道行丢弃；
//   - 轮播页码式孤立数字行丢弃（≥4 token 严格逐项 -1）；
//   - 尖括号目标归一、伪协议链接只留文本、空文本链接转裸 URL、链接标内冗余
//     ** 剥除；
//   - 行尾空白剥离、零宽字符剔除、nbsp 归一；
//   - 协议相对 URL 补全 https:、相邻重复图片折叠、断链合并、标题归一。
//
// 来源：dsh-union-search v0.10.x, MIT, https://github.com/drscrewdriver/dsh-union-search
package search

import (
	"net/url"
	"regexp"
	"strings"
)

// postprocessMarkdown 是 dsh postprocessMarkdown 的移植。
func postprocessMarkdown(md string) string {
	inFence := false
	lastNonBlank := ""
	var lines []string
	for _, line := range strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n") {
		if mdFenceStartRe.MatchString(line) {
			inFence = !inFence
			lines = append(lines, line)
			continue
		}
		if inFence {
			lines = append(lines, line)
			continue
		}
		l := cleanMarkdownLine(line)
		l = strings.ReplaceAll(l, "](//", "](https://")
		trimmed := strings.TrimSpace(l)
		if trimmed != "" && strings.HasPrefix(trimmed, "![") && trimmed == lastNonBlank {
			continue
		}
		if trimmed != "" {
			lastNonBlank = trimmed
		}
		lines = append(lines, l)
	}
	joined := strings.Join(lines, "\n")
	joined = repairBrokenLinks(joined)
	joined = mdStrayOpenBracketRe.ReplaceAllString(joined, "")
	joined = mdEmptyPipeRowRe.ReplaceAllString(joined, "")
	joined = mdMultiNewlineRe.ReplaceAllString(joined, "\n\n")
	return strings.TrimSpace(normalizeHeadings(joined))
}

var (
	mdFenceStartRe       = regexp.MustCompile(`^\s*(?:` + "```" + `|~~~)`)
	mdStrayOpenBracketRe = regexp.MustCompile(`(?m)^\s*\[\s*$`)
	mdEmptyPipeRowRe     = regexp.MustCompile(`(?m)^\s*\|\s*(?:\|\s*)+\s*$`)
	mdMultiNewlineRe     = regexp.MustCompile(`\n{3,}`)
	mdTrailingSpaceRe    = regexp.MustCompile(`[ \t]+$`)
	mdPipeInLineRe       = regexp.MustCompile(`^\s*\|.*\|\s*$`)
	mdNestedTableHeader  = regexp.MustCompile(`^\|(?:\s*:?-{2,}:?\s*\|)+$`)
	mdBrTagInLineRe      = regexp.MustCompile(`<br\s*/?>`)
	mdAngleDestRe        = regexp.MustCompile(`\]\(<\s*([^\s>]*)\s*>\)`)
	mdPseudoLinkRe       = regexp.MustCompile(`\[([^\]]*)\]\((?:javascript|data|blob|vbscript):[^)]*(?:\)[^)]*)?\)`)
	mdAnglePseudoLinkRe  = regexp.MustCompile(`\[([^\]]*)\]\(<\s*(?:javascript|data|blob|vbscript):[^>]*>\)`)
	mdEmptyLabelLinkRe   = regexp.MustCompile(`\[\s*\]\(([^)\s]+)\)`)
	mdLinkWithLabelRe    = regexp.MustCompile(`\[([^\]]*)\]\(([^)]*)\)`)
	mdStrongInLinkPrefix = regexp.MustCompile(`\*\*\[`)
	mdZeroWidthRe        = regexp.MustCompile(`[\x{200b}-\x{200d}\x{feff}]`)
	mdCarouselRunRe      = regexp.MustCompile(`^\d{1,2}$`)
)

// cleanMarkdownLine 是 dsh cleanLine 的移植。
func cleanMarkdownLine(line string) string {
	l := line
	if mdPipeInLineRe.MatchString(l) {
		// 嵌套表抢救
		if mdBrTagInLineRe.MatchString(l) && strings.Contains(l, `\|`) {
			inner := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(l), "|"), "|"))
			inner = strings.TrimSpace(inner)
			candidate := mdBrTagInLineRe.ReplaceAllString(inner, "\n")
			candidate = strings.ReplaceAll(candidate, `\|`, "|")
			var rows []string
			for _, s := range strings.Split(candidate, "\n") {
				if t := strings.TrimSpace(s); t != "" {
					rows = append(rows, t)
				}
			}
			if len(rows) >= 2 && allStartWithPipe(rows) && anyMatches(rows, mdNestedTableHeader) {
				return strings.Join(rows, "\n")
			}
		}
		l = mdBrTagInLineRe.ReplaceAllString(l, " / ")
		if strings.Contains(l, `\|`) {
			escIdx := strings.Index(l, `\|`)
			tail := l[escIdx:]
			escCount := strings.Count(tail, `\|`)
			if escCount >= 3 || mdEscapedDividerRe.MatchString(tail) {
				head := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(l[:escIdx]), "|"))
				l = head
			} else {
				cells := splitUnescapedPipe(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(l), "|"), "|"))
				var kept []string
				for _, c := range cells {
					t := strings.TrimSpace(c)
					if t != "" && !isJunkCell(t) {
						kept = append(kept, t)
					}
				}
				if len(kept) == 0 {
					return ""
				}
				if len(kept) == 1 {
					l = kept[0]
				} else {
					l = "| " + strings.Join(kept, " | ") + " |"
				}
			}
		}
		allCells := splitUnescapedPipe(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(l), "|"), "|"))
		allEmpty := true
		for _, c := range allCells {
			t := strings.TrimSpace(c)
			if t != "" && !mdOnlyBackslashPipeRe.MatchString(t) {
				allEmpty = false
				break
			}
		}
		if allEmpty {
			return ""
		}
	}
	// 轮播页码丢弃
	tokens := strings.Fields(strings.TrimSpace(l))
	if len(tokens) >= 4 && allCarouselTokens(tokens) {
		return ""
	}
	l = mdAngleDestRe.ReplaceAllString(l, "]($1)")
	l = mdPseudoLinkRe.ReplaceAllString(l, "$1")
	l = mdAnglePseudoLinkRe.ReplaceAllString(l, "$1")
	l = mdEmptyLabelLinkReplace(l)
	l = mdLinkWithLabelRe.ReplaceAllStringFunc(l, func(m string) string {
		sub := mdLinkWithLabelRe.FindStringSubmatch(m)
		if strings.Contains(sub[1], "**") {
			return "[" + strings.ReplaceAll(sub[1], "**", "") + "](" + sub[2] + ")"
		}
		return m
	})
	if strings.Count(l, "**")%2 == 1 {
		l = mdStrongInLinkPrefix.ReplaceAllStringFunc(l, func(string) string { return "[" })
		// ReplaceAll 替换全部；turndown 语义只去首个前缀，用 Replace 一次。
	}
	l = mdTrailingSpaceRe.ReplaceAllString(l, "")
	return mdZeroWidthRe.ReplaceAllString(strings.ReplaceAll(l, " ", " "), "")
}

var (
	mdEscapedDividerRe    = regexp.MustCompile(`\\\|\s*-{3,}`)
	mdOnlyBackslashPipeRe = regexp.MustCompile(`^\\\|?$`)
)

func mdEmptyLabelLinkReplace(l string) string {
	return replaceAllFuncWithLookbehind(l, mdEmptyLabelLinkRe, '!')
}

// replaceAllFuncWithLookbehind 替代 JS 的 (?<!x) 前视：匹配前任一字符不是 x 时替换。
func replaceAllFuncWithLookbehind(s string, pattern *regexp.Regexp, notAfter byte) string {
	var builder strings.Builder
	last := 0
	for _, loc := range pattern.FindAllStringSubmatchIndex(s, -1) {
		start, end := loc[0], loc[1]
		if start > 0 && s[start-1] == notAfter {
			continue
		}
		builder.WriteString(s[last:start])
		builder.WriteString(s[loc[2]:loc[3]])
		last = end
	}
	builder.WriteString(s[last:])
	return builder.String()
}

func allStartWithPipe(rows []string) bool {
	for _, r := range rows {
		if !strings.HasPrefix(r, "|") {
			return false
		}
	}
	return true
}

func anyMatches(rows []string, re *regexp.Regexp) bool {
	for _, r := range rows {
		if re.MatchString(r) {
			return true
		}
	}
	return false
}

func isJunkCell(cell string) bool {
	flat := strings.ReplaceAll(cell, `\|`, "|")
	for _, p := range strings.Split(flat, "|") {
		t := strings.TrimSpace(p)
		if t != "" && t != "/" && !mdDividerCellRe.MatchString(t) {
			return false
		}
	}
	return true
}

var mdDividerCellRe = regexp.MustCompile(`^:?-{2,}:?$`)

// splitUnescapedPipe 等价 JS split(/(?<!\\)\|/)。
func splitUnescapedPipe(s string) []string {
	var out []string
	var builder strings.Builder
	escaped := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if escaped {
			builder.WriteByte(c)
			escaped = false
			continue
		}
		if c == '\\' {
			builder.WriteByte(c)
			escaped = true
			continue
		}
		if c == '|' {
			out = append(out, builder.String())
			builder.Reset()
			continue
		}
		builder.WriteByte(c)
	}
	out = append(out, builder.String())
	return out
}

func allCarouselTokens(tokens []string) bool {
	for _, t := range tokens {
		if !mdCarouselRunRe.MatchString(t) {
			return false
		}
	}
	for i := 1; i < len(tokens); i++ {
		if atoiOr(tokens[i], -1000) != atoiOr(tokens[i-1], -2000)-1 {
			return false
		}
	}
	return true
}

// normalizeHeadings 是 dsh normalizeHeadings 的移植（围栏感知）：第 2+ 个 h1
// 降为 h2；相对前一标题跳级 >1 拉平到 prev+1；首个标题不做跳级处理。
func normalizeHeadings(md string) string {
	inFence := false
	prevLevel := 0
	seenH1 := false
	var out []string
	for _, line := range strings.Split(md, "\n") {
		if mdFenceStartRe.MatchString(line) {
			inFence = !inFence
			out = append(out, line)
			continue
		}
		if !inFence {
			if m := mdHeadingLineRe.FindStringSubmatch(line); m != nil {
				level := len(m[1])
				if level == 1 && seenH1 {
					level = 2
				} else if level == 1 {
					seenH1 = true
				}
				if prevLevel > 0 && level > prevLevel+1 {
					level = prevLevel + 1
				}
				out = append(out, strings.Repeat("#", level)+line[len(m[1]):])
				prevLevel = level
				continue
			}
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

var mdHeadingLineRe = regexp.MustCompile(`^(#{1,6})(\s|$)`)

// repairBrokenLinks 是 dsh repairBrokenLinks 的移植：turndown 对「图+标题块
// 混排链接」把 [ 与 ](url) 吐成孤立行的断链，合并回单行（图片行前置独立）。
func repairBrokenLinks(md string) string {
	lines := strings.Split(md, "\n")
	var out []string
	for i := 0; i < len(lines); i++ {
		t := strings.TrimSpace(lines[i])
		if t == "[" {
			closeIdx := -1
			limit := i + 48
			if limit > len(lines) {
				limit = len(lines)
			}
			for k := i + 1; k < limit; k++ {
				s := strings.TrimSpace(lines[k])
				if mdFenceStartRe.MatchString(s) {
					break
				}
				if mdCloseDestRe.MatchString(s) {
					closeIdx = k
					break
				}
			}
			if closeIdx > 0 {
				var body []string
				for _, s := range lines[i+1 : closeIdx] {
					if b := strings.TrimSpace(s); b != "" {
						body = append(body, b)
					}
				}
				dest := strings.TrimSpace(lines[closeIdx])[1:] // "(url)"
				var images, rest []string
				for _, b := range body {
					if strings.HasPrefix(b, "![") {
						images = append(images, b)
						continue
					}
					cleaned := mdHeadingPrefixStripRe.ReplaceAllString(b, "")
					cleaned = mdListPrefixStripRe.ReplaceAllString(cleaned, "")
					rest = append(rest, cleaned)
				}
				label := strings.Join(rest, " ")
				label = mdSpaceCollapseRe.ReplaceAllString(label, " ")
				label = strings.TrimSpace(label)
				if label == "" {
					label = "链接"
				}
				if len(label) <= 600 {
					out = append(out, images...)
					out = append(out, "["+label+"]"+dest)
					i = closeIdx
					continue
				}
			}
		}
		out = append(out, lines[i])
	}
	result := strings.Join(out, "\n")
	return mdOrphanCloseDestRe.ReplaceAllString(result, "$1")
}

var (
	mdCloseDestRe          = regexp.MustCompile(`^\]\(\S+\)$`)
	mdHeadingPrefixStripRe = regexp.MustCompile(`^#{1,6}\s+`)
	mdListPrefixStripRe    = regexp.MustCompile(`^[-*+]\s+`)
	mdSpaceCollapseRe      = regexp.MustCompile(`\s+`)
	mdOrphanCloseDestRe    = regexp.MustCompile(`(?m)^\s*\]\((\S+)\)\s*$`)
)

// absolutizeRelativeLinks 是 dsh absolutizeRelativeLinks 的移植：相对链接按
// finalURL 绝对化（裸相对名纳入），同遍剥离 utm_*/gclid/fbclid/mc_eid/igshid；
// 锚点与非分层 scheme（mailto: 等）保留。
func absolutizeRelativeLinks(md, baseURL string) string {
	base, err := url.Parse(baseURL)
	if err != nil {
		return md
	}
	return mdLinkAbsRe.ReplaceAllStringFunc(md, func(m string) string {
		sub := mdLinkAbsRe.FindStringSubmatch(m)
		dest, title := sub[1], sub[2]
		if strings.HasPrefix(dest, "#") {
			return m
		}
		isAbsolute := mdAbsoluteSchemeRe.MatchString(dest)
		abs := dest
		if !isAbsolute {
			ref, rerr := url.Parse(dest)
			if rerr != nil {
				return m
			}
			abs = base.ResolveReference(ref).String()
		}
		if u, perr := url.Parse(abs); perr == nil && u != nil {
			dropped := false
			keys := u.Query()
			for k := range keys {
				if mdTrackingParamRe.MatchString(k) {
					keys.Del(k)
					dropped = true
				}
			}
			if dropped {
				u.RawQuery = keys.Encode()
				abs = u.String()
			}
		}
		return "](" + abs + title + ")"
	})
}

var (
	mdLinkAbsRe        = regexp.MustCompile(`\]\(([^)\s]+)(\s+"[^"]*")?\)`)
	mdAbsoluteSchemeRe = regexp.MustCompile(`(?i)^[a-z][a-z0-9+.-]*:`)
	mdTrackingParamRe  = regexp.MustCompile(`(?i)^(?:utm_[\w-]*|gclid|fbclid|mc_eid|igshid)$`)
)
