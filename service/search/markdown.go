// GFM Markdown 转换内核：turndown + @joplin/turndown-plugin-gfm + dsh-union-search
// 覆盖层的 Go 移植。
//
// 移植来源与许可：
//   - turndown v7（MIT, Dom Christie）：collapse-whitespace（Luc Thevenard, MIT）、
//     escapeMarkdown、join、flanking whitespace 与全部内置规则；
//   - @joplin/turndown-plugin-gfm（MIT）：strikethrough、taskListItems 与表格
//     判定；表格单元格渲染取 dsh 覆盖层形态（padEnd(3)）；
//   - dsh-union-search v0.10.x（MIT, https://github.com/drscrewdriver/dsh-union-search）：
//     不可见内容剔除、伪协议链接、colspan 空格补齐、混合 th/td 首行分隔行、
//     postprocessMarkdown 全部行级后处理、normalizeHeadings、断链修复、链接
//     绝对化与跟踪参数剥离。
//
// 验收基准：service/search/testdata/fetch/{fixtures,golden}（dsh 52 个
// fixture+golden，字节级对照）。
package search

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
)

// ---------------------------------------------------------------------------
// DOM 助手
// ---------------------------------------------------------------------------

func mdNodeName(n *html.Node) string {
	if n == nil {
		return ""
	}
	if n.Type == html.ElementNode {
		return strings.ToLower(n.Data)
	}
	switch n.Type {
	case html.TextNode:
		return "#text"
	case html.CommentNode:
		return "#comment"
	case html.DocumentNode:
		return "#document"
	default:
		return strings.ToLower(n.Data)
	}
}

func mdAttr(n *html.Node, name string) (string, bool) {
	if n == nil {
		return "", false
	}
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, name) {
			return a.Val, true
		}
	}
	return "", false
}

func mdChildNodes(n *html.Node) []*html.Node {
	var out []*html.Node
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		out = append(out, c)
	}
	return out
}

func mdLastElementChild(n *html.Node) *html.Node {
	for c := n.LastChild; c != nil; c = c.PrevSibling {
		if c.Type == html.ElementNode {
			return c
		}
	}
	return nil
}

func mdElementChildren(n *html.Node) []*html.Node {
	var out []*html.Node
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode {
			out = append(out, c)
		}
	}
	return out
}

func mdTextContent(n *html.Node) string {
	var builder strings.Builder
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		if node.Type == html.TextNode {
			builder.WriteString(node.Data)
		}
		for c := node.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return builder.String()
}

var mdVoidElements = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "command": true,
	"embed": true, "hr": true, "img": true, "input": true, "keygen": true,
	"link": true, "meta": true, "param": true, "source": true, "track": true, "wbr": true,
}

var mdBlockElements = map[string]bool{
	"address": true, "article": true, "aside": true, "audio": true, "blockquote": true,
	"body": true, "canvas": true, "center": true, "dd": true, "dir": true, "div": true,
	"dl": true, "dt": true, "fieldset": true, "figcaption": true, "figure": true,
	"footer": true, "form": true, "frameset": true, "h1": true, "h2": true, "h3": true,
	"h4": true, "h5": true, "h6": true, "header": true, "hgroup": true, "hr": true,
	"html": true, "isindex": true, "li": true, "main": true, "menu": true, "nav": true,
	"noframes": true, "noscript": true, "ol": true, "output": true, "p": true, "pre": true,
	"section": true, "table": true, "tbody": true, "td": true, "tfoot": true, "th": true,
	"thead": true, "tr": true, "ul": true,
}

var mdMeaningfulWhenBlank = map[string]bool{
	"a": true, "table": true, "thead": true, "tbody": true, "tfoot": true,
	"th": true, "td": true, "iframe": true, "script": true, "audio": true, "video": true,
}

// ---------------------------------------------------------------------------
// collapse-whitespace（turndown 内置，Luc Thevenard, MIT）
// ---------------------------------------------------------------------------

// mdCollapseWhitespace 移除 DOM 多余空白。pre 区域与空元素跳过。
func mdCollapseWhitespace(element *html.Node, isPre func(*html.Node) bool) {
	if isPre == nil {
		isPre = func(n *html.Node) bool { return mdNodeName(n) == "pre" }
	}
	removeNode := func(node *html.Node) *html.Node {
		next := node.NextSibling
		if next == nil {
			next = node.Parent
		}
		if node.Parent != nil {
			node.Parent.RemoveChild(node)
		}
		return next
	}
	nextNode := func(prev, current *html.Node, isPreFn func(*html.Node) bool) *html.Node {
		if (prev != nil && prev.Parent == current) || isPreFn(current) {
			if current.NextSibling != nil {
				return current.NextSibling
			}
			return current.Parent
		}
		if current.FirstChild != nil {
			return current.FirstChild
		}
		if current.NextSibling != nil {
			return current.NextSibling
		}
		return current.Parent
	}

	if element.FirstChild == nil || isPre(element) {
		return
	}
	var prevText *html.Node
	keepLeadingWs := false
	var prev *html.Node
	node := nextNode(prev, element, isPre)
	for node != element && node != nil {
		switch node.Type {
		case html.TextNode:
			text := mdSpaceRe.ReplaceAllString(node.Data, " ")
			if (prevText == nil || strings.HasSuffix(prevText.Data, " ")) && !keepLeadingWs && strings.HasPrefix(text, " ") {
				text = strings.TrimPrefix(text, " ")
			}
			if text == "" {
				node = removeNode(node)
				continue
			}
			node.Data = text
			prevText = node
		case html.ElementNode:
			if mdBlockElements[mdNodeName(node)] || mdNodeName(node) == "br" {
				if prevText != nil {
					prevText.Data = strings.TrimSuffix(prevText.Data, " ")
				}
				prevText = nil
				keepLeadingWs = false
			} else if mdVoidElements[mdNodeName(node)] || isPre(node) {
				prevText = nil
				keepLeadingWs = true
			} else if prevText != nil {
				keepLeadingWs = false
			}
		default:
			node = removeNode(node)
			continue
		}
		nextNodeAfter := nextNode(prev, node, isPre)
		prev = node
		node = nextNodeAfter
	}
	if prevText != nil {
		prevText.Data = strings.TrimSuffix(prevText.Data, " ")
		if prevText.Data == "" && prevText.Parent != nil {
			prevText.Parent.RemoveChild(prevText)
		}
	}
}

var mdSpaceRe = regexp.MustCompile(`[ \r\n\t]+`)

// ---------------------------------------------------------------------------
// escapeMarkdown（turndown markdownEscapes）
// ---------------------------------------------------------------------------

// escapeMarkdown 按 turndown markdownEscapes 转义文本：全文替换 \\ * _ ` [ ]，
// 行首锚定 - + = > ### ~~~ 与有序列表 ^\d+\. 只在文本节点行首（字符串开头或
// 换行后）生效。
func escapeMarkdown(text string) string {
	var builder strings.Builder
	builder.Grow(len(text) + 16)
	atLineStart := true
	i := 0
	for i < len(text) {
		c := text[i]
		switch c {
		case '\\':
			builder.WriteString(`\\`)
		case '*':
			builder.WriteString(`\*`)
		case '_':
			builder.WriteString(`\_`)
		case '`':
			builder.WriteString("\\`")
		case '[':
			builder.WriteString(`\[`)
		case ']':
			builder.WriteString(`\]`)
		case '-':
			if atLineStart {
				builder.WriteString(`\-`)
			} else {
				builder.WriteByte(c)
			}
		case '>':
			if atLineStart {
				builder.WriteString(`\>`)
			} else {
				builder.WriteByte(c)
			}
		case '=':
			if atLineStart {
				builder.WriteString(`\=`)
			} else {
				builder.WriteByte(c)
			}
		case '+':
			// /^\+ /：只在后跟空格时转义（turndown 转义串含尾随空格）
			if atLineStart && i+1 < len(text) && text[i+1] == ' ' {
				builder.WriteString(`\+ `)
				i += 2
				continue
			}
			builder.WriteByte(c)
		case '#':
			// /^#{1,6} /
			if atLineStart {
				j := i
				for j < len(text) && text[j] == '#' {
					j++
				}
				if j < len(text) && text[j] == ' ' && j-i <= 6 {
					builder.WriteString(`\#`)
					for k := i + 1; k < j; k++ {
						builder.WriteByte('#')
					}
					i = j
					continue
				}
				builder.WriteByte(c)
			} else {
				builder.WriteByte(c)
			}
		case '~':
			// /^~~~/
			if atLineStart && strings.HasPrefix(text[i:], "~~~") {
				builder.WriteString(`\~~~`)
				i += 3
				continue
			}
			builder.WriteByte(c)
		case '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
			// /^(\d+)\. /
			if atLineStart {
				j := i
				for j < len(text) && text[j] >= '0' && text[j] <= '9' {
					j++
				}
				if j+1 < len(text) && text[j] == '.' && text[j+1] == ' ' {
					builder.WriteString(text[i:j])
					builder.WriteString(`\. `)
					i = j + 2
					continue
				}
				builder.WriteByte(c)
			} else {
				builder.WriteByte(c)
			}
		default:
			builder.WriteByte(c)
		}
		atLineStart = c == '\n'
		i++
	}
	return builder.String()
}

// ---------------------------------------------------------------------------
// 核心遍历（turndown process/replacementForNode/join）
// ---------------------------------------------------------------------------

type mdNodeState struct {
	node     *html.Node
	isBlock  bool
	isCode   bool
	isBlank  bool
	leading  string
	trailing string
}

type turndownService struct {
	bulletListMarker string
	emDelimiter      string
	strongDelimiter  string
	hr               string
	br               string
}

func newTurndownService() *turndownService {
	return &turndownService{
		bulletListMarker: "-",
		emDelimiter:      "*",
		strongDelimiter:  "**",
		hr:               "* * *",
		br:               "  ",
	}
}

// convertHTML 是 turndown(input) 的入口等价物：解析、collapse、process、
// postProcess。以 body 为根（与 dsh 0.10.7 的文档模式解析一致）。解析失败
// 返回 error 由调用方回退纯文本。
func convertHTML(input string) (string, error) {
	doc, err := html.Parse(strings.NewReader(input))
	if err != nil {
		return "", err
	}
	// turndown 把输入包在 <x-turndown> 元素里再以该元素为根：head 内除 title
	// 外的内容被解析器丢弃，title 文本作为根的子内容参与转换（guard-spa-shell
	// golden 依赖 "App" 来自 <title>）。html.Parse 把 title 放进 head，因此取
	// 整个文档（而非 body）为根后显式移除 head/head 内的 meta 等。
	stripHead(doc)
	root := doc
	root = cloneNode(root)
	service := newTurndownService()
	mdCollapseWhitespace(root, nil)
	output := processNodes(service, root)
	return postProcess(service, output), nil
}

// stripHead 移除 head 元素本身与 html 层的注释/doctype 之外的空白文本，
// 保留 title 的文本（turndown 的 x-turndown 包装语义）。script/style 由
// isInvisibleNode 兜底剔除。
func stripHead(doc *html.Node) {
	var head *html.Node
	var find func(*html.Node)
	find = func(n *html.Node) {
		if head != nil {
			return
		}
		if n.Type == html.ElementNode && strings.EqualFold(n.Data, "head") {
			head = n
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			find(c)
		}
	}
	find(doc)
	if head == nil {
		return
	}
	// 把 head 的子节点上提到文档根之前先移除非 title 子树。
	var keep []*html.Node
	for c := head.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && strings.EqualFold(c.Data, "title") {
			keep = append(keep, c)
		}
	}
	for _, c := range mdChildNodes(head) {
		head.RemoveChild(c)
	}
	for _, k := range keep {
		head.AppendChild(k)
	}
}

// cloneNode 深拷贝节点树。
func cloneNode(n *html.Node) *html.Node {
	copied := &html.Node{
		Type: n.Type, Data: n.Data, DataAtom: n.DataAtom,
	}
	for _, a := range n.Attr {
		copied.Attr = append(copied.Attr, a)
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		child := cloneNode(c)
		copied.AppendChild(child)
	}
	return copied
}

func processNodes(service *turndownService, parentNode *html.Node) string {
	var output []string
	for _, child := range mdChildNodes(parentNode) {
		var replacement string
		switch child.Type {
		case html.TextNode:
			state := wrapNode(service, child)
			if state.isCode {
				replacement = child.Data
			} else {
				replacement = escapeMarkdown(child.Data)
			}
		case html.ElementNode:
			state := wrapNode(service, child)
			replacement = replacementForNode(service, state)
		}
		output = joinStrings(output, replacement)
	}
	return strings.Join(output, "")
}

// wrapNode 计算 turndown Node 包装信息。
func wrapNode(service *turndownService, node *html.Node) mdNodeState {
	state := mdNodeState{node: node}
	state.isBlock = mdBlockElements[mdNodeName(node)]
	state.isCode = mdNodeName(node) == "code" || (node.Parent != nil && node.Parent.Data == "code")
	if node.Parent != nil && node.Parent.Type == html.ElementNode && strings.EqualFold(node.Parent.Data, "code") {
		state.isCode = true
	}
	state.isBlank = computeIsBlank(node)
	state.leading, state.trailing = flankingWhitespace(node)
	return state
}

func computeIsBlank(node *html.Node) bool {
	if mdVoidElements[mdNodeName(node)] {
		return false
	}
	if mdMeaningfulWhenBlank[mdNodeName(node)] {
		return false
	}
	if !mdBlankRe.MatchString(mdTextContent(node)) {
		return false
	}
	// hasVoid / hasMeaningfulWhenBlank
	var has func(*html.Node, map[string]bool) bool
	has = func(n *html.Node, tags map[string]bool) bool {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.ElementNode && tags[strings.ToLower(c.Data)] {
				return true
			}
			if has(c, tags) {
				return true
			}
		}
		return false
	}
	return !has(node, mdVoidElements) && !has(node, mdMeaningfulWhenBlank)
}

var mdBlankRe = regexp.MustCompile(`^\s*$`)

// edgeWhitespace 与 turndown edgeWhitespace 等价（原实现为带 lookahead 的
// JS 正则 /^(([ \t\r\n]*)(\s*))(?:(?=\S)[\s\S]*\S)?((\s*?)([ \t\r\n]*))$/，
// RE2 不支持 lookahead，按"ASCII 空白段 vs 其余空白段"的切分语义手写）。
// leading 是行首整段空白，leadingAscii 是其纯 ASCII 前缀；trailing 是行尾
// 整段空白，trailingAscii 是其纯 ASCII 后缀。
func edgeWhitespace(text string) (leading, trailing, leadingAscii, leadingNonAscii, trailingNonAscii, trailingAscii string) {
	isAsciiSpace := func(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\n' }
	i := 0
	for i < len(text) {
		r, size := utf8.DecodeRuneInString(text[i:])
		if !unicode.IsSpace(r) {
			break
		}
		i += size
	}
	leading = text[:i]
	asciiEnd := 0
	for asciiEnd < len(leading) && isAsciiSpace(leading[asciiEnd]) {
		asciiEnd++
	}
	leadingAscii = leading[:asciiEnd]
	leadingNonAscii = leading[asciiEnd:]

	k := len(text)
	for k > 0 {
		r, size := utf8.DecodeLastRuneInString(text[:k])
		if !unicode.IsSpace(r) {
			break
		}
		k -= size
	}
	trailing = text[k:]
	asciiStart := len(trailing)
	for asciiStart > 0 && isAsciiSpace(trailing[asciiStart-1]) {
		asciiStart--
	}
	trailingNonAscii = trailing[:asciiStart]
	trailingAscii = trailing[asciiStart:]
	return leading, trailing, leadingAscii, leadingNonAscii, trailingNonAscii, trailingAscii
}

func flankingWhitespace(node *html.Node) (leading, trailing string) {
	if mdBlockElements[mdNodeName(node)] {
		return "", ""
	}
	t := mdTextContent(node)
	l, tr, leadingAscii, leadingNonAscii, trailingNonAscii, trailingAscii := edgeWhitespace(t)
	if leadingAscii != "" && isFlankedByWhitespace("left", node) {
		leading = leadingNonAscii
	} else {
		leading = l
	}
	if trailingAscii != "" && isFlankedByWhitespace("right", node) {
		trailing = trailingNonAscii
	} else {
		trailing = tr
	}
	return leading, trailing
}

func isFlankedByWhitespace(side string, node *html.Node) bool {
	var sibling *html.Node
	var pattern *regexp.Regexp
	if side == "left" {
		sibling = node.PrevSibling
		pattern = mdEndSpaceRe
	} else {
		sibling = node.NextSibling
		pattern = mdStartSpaceRe
	}
	if sibling == nil {
		return false
	}
	if sibling.Type == html.TextNode {
		return pattern.MatchString(sibling.Data)
	}
	if sibling.Type == html.ElementNode && !mdBlockElements[strings.ToLower(sibling.Data)] {
		return pattern.MatchString(mdTextContent(sibling))
	}
	return false
}

var (
	mdEndSpaceRe   = regexp.MustCompile(` $`)
	mdStartSpaceRe = regexp.MustCompile(`^ `)
)

func replacementForNode(service *turndownService, state mdNodeState) string {
	content := processNodes(service, state.node)
	whitespace := state
	if whitespace.leading != "" || whitespace.trailing != "" {
		content = strings.TrimSpace(content)
	}
	return whitespace.leading + ruleFor(service, state, content) + whitespace.trailing
}

// joinStrings 与 turndown join 一致：合并相邻输出并以恰好 nls 个换行分隔。
func joinStrings(output []string, replacement string) []string {
	tail := ""
	if len(output) > 0 {
		tail = output[len(output)-1]
		output = output[:len(output)-1]
	}
	s1 := trimTrailingNewlines(tail)
	s2 := trimLeadingNewlines(replacement)
	nls := len(tail) - len(s1)
	if r := len(replacement) - len(s2); r > nls {
		nls = r
	}
	separator := strings.Repeat("\n", nls)
	if nls > 2 {
		separator = "\n\n"
	}
	if s1 != "" {
		output = append(output, s1)
	}
	if separator != "" {
		output = append(output, separator)
	}
	if s2 != "" {
		output = append(output, s2)
	}
	return output
}

func trimTrailingNewlines(s string) string {
	for len(s) > 0 && (s[len(s)-1] == '\n' || s[len(s)-1] == '\r' || s[len(s)-1] == '\t') {
		s = s[:len(s)-1]
	}
	return s
}

func trimLeadingNewlines(s string) string {
	for len(s) > 0 && (s[0] == '\n' || s[0] == '\r' || s[0] == '\t') {
		s = s[1:]
	}
	return s
}

func postProcess(service *turndownService, output string) string {
	trimmed := strings.TrimLeft(output, "\t\r\n")
	trimmed = strings.TrimRight(trimmed, "\t\r\n ")
	return trimmed
}

// ---------------------------------------------------------------------------
// 规则（turndown rules + gfm + dsh 覆盖）
// ---------------------------------------------------------------------------

// ruleFor 按 turndown forNode 顺序分发：findRule(array) → blank → default。
// array 顺序：后注册的规则先匹配（add 是 unshift），即自定义覆盖优先于内置。
func ruleFor(service *turndownService, state mdNodeState, content string) string {
	node := state.node
	name := mdNodeName(node)

	if state.isBlank {
		return blankReplacement(state, content)
	}

	// ---- 自定义覆盖（dsh addRule，unshift 到最前）----
	// removeNonVisibleContent 是 dsh 最后 addRule 的规则，匹配序最前：
	// display:none 的伪协议链接也必须先被剔除，不能落到 dropPseudo 分支。
	if isInvisibleNode(node) {
		return ""
	}
	switch name {
	case "a":
		// dropPseudoProtocolLinks：伪协议链接只留文本
		if href, ok := mdAttr(node, "href"); ok && pseudoProtocolRe.MatchString(href) {
			return content
		}
	case "th", "td":
		return dshTableCell(service, state, content)
	case "tr":
		return dshTableRow(service, state, content)
	}
	if name == "input" {
		// removeNonVisibleContent：input[type=hidden]
		if typ, ok := mdAttr(node, "type"); ok && strings.EqualFold(typ, "hidden") {
			return ""
		}
		// taskListItems：li 内 checkbox
		if isTaskCheckbox(node) {
			checked := false
			if _, ok := mdAttr(node, "checked"); ok {
				checked = true
			} else if v, ok := mdAttr(node, "aria-checked"); ok && v == "true" {
				checked = true
			}
			if checked {
				return "[x] "
			}
			return "[ ] "
		}
	}

	// ---- turndown 内置规则 ----
	switch name {
	case "p":
		return "\n\n" + content + "\n\n"
	case "br":
		return service.br + "\n"
	case "h1", "h2", "h3", "h4", "h5", "h6":
		level, _ := headingLevel(name)
		return "\n\n" + strings.Repeat("#", level) + " " + content + "\n\n"
	case "blockquote":
		c := trimNewlinesMd(content)
		c = blockquoteRe.ReplaceAllString(c, "> ")
		return "\n\n" + c + "\n\n"
	case "hr":
		return "\n\n" + service.hr + "\n\n"
	case "ul", "ol":
		parent := node.Parent
		if parent != nil && strings.EqualFold(parent.Data, "li") && mdLastElementChild(parent) == node {
			return "\n" + content
		}
		return "\n\n" + content + "\n\n"
	case "li":
		return listItemReplacement(service, state, content)
	case "pre":
		return preReplacement(service, node, content)
	case "img":
		return imgReplacement(service, node)
	case "a":
		if href, ok := mdAttr(node, "href"); ok && href != "" {
			return inlineLinkReplacement(content, href, node)
		}
		// 无 href：turndown defaultReplacement（inline 则透传内容）
		return content
	case "em", "i":
		if strings.TrimSpace(content) == "" {
			return ""
		}
		return service.emDelimiter + content + service.emDelimiter
	case "strong", "b":
		if strings.TrimSpace(content) == "" {
			return ""
		}
		return service.strongDelimiter + content + service.strongDelimiter
	case "del", "s", "strike":
		// gfm strikethrough
		return "~~" + content + "~~"
	case "code":
		return inlineCodeReplacement(content)
	case "table":
		return dshTableReplacement(service, state, content)
	case "thead", "tbody", "tfoot":
		return content
	case "caption", "colgroup", "col":
		return ""
	case "dt":
		return content + "\n"
	case "dd":
		return "    " + content + "\n"
	case "#comment":
		return ""
	}
	// defaultReplacement：block 前后各两换行，inline 透传
	if state.isBlock {
		return "\n\n" + content + "\n\n"
	}
	return content
}

var blockquoteRe = regexp.MustCompile(`(?m)^`)

func blankReplacement(state mdNodeState, content string) string {
	if state.isBlock {
		return "\n\n"
	}
	return ""
}

var pseudoProtocolRe = regexp.MustCompile(`(?i)^\s*(?:javascript|data|blob|vbscript):`)

// isInvisibleNode 是 dsh removeNonVisibleContent 的 Go 复刻：script/style/
// noscript/template/iframe/object/embed、hidden/aria-hidden、无障碍隐藏类、
// display:none/visibility:hidden|collapse。script/style 等由调用方预处理移除，
// 这里兜底。
func isInvisibleNode(node *html.Node) bool {
	switch mdNodeName(node) {
	case "script", "style", "noscript", "template", "iframe", "object", "embed":
		return true
	}
	if _, ok := mdAttr(node, "hidden"); ok {
		return true
	}
	if v, ok := mdAttr(node, "aria-hidden"); ok && strings.EqualFold(v, "true") {
		return true
	}
	class, _ := mdAttr(node, "class")
	for _, c := range strings.Fields(class) {
		switch c {
		case "sr-only", "visually-hidden", "screen-reader-only", "d-none":
			return true
		}
	}
	style, _ := mdAttr(node, "style")
	for _, decl := range strings.Split(style, ";") {
		sep := strings.Index(decl, ":")
		if sep < 0 {
			continue
		}
		prop := strings.ToLower(strings.TrimSpace(decl[:sep]))
		value := strings.ToLower(strings.TrimSpace(decl[sep+1:]))
		value = strings.TrimSuffix(value, "!important")
		value = strings.TrimSpace(value)
		if prop == "display" && value == "none" {
			return true
		}
		if prop == "visibility" && (value == "hidden" || value == "collapse") {
			return true
		}
	}
	return false
}

func isTaskCheckbox(node *html.Node) bool {
	if mdNodeName(node) != "input" {
		return false
	}
	parent := node.Parent
	if parent == nil {
		return false
	}
	grandparent := parent.Parent
	gpIsLi := grandparent != nil && strings.EqualFold(grandparent.Data, "li")
	typ, _ := mdAttr(node, "type")
	role, hasRole := mdAttr(node, "role")
	isCheckbox := strings.EqualFold(typ, "checkbox") || (hasRole && role == "checkbox")
	if !isCheckbox {
		return false
	}
	if strings.EqualFold(parent.Data, "li") {
		return true
	}
	if strings.EqualFold(parent.Data, "label") && gpIsLi {
		return true
	}
	if strings.EqualFold(parent.Data, "span") && gpIsLi {
		return true
	}
	return false
}

func listItemReplacement(service *turndownService, state mdNodeState, content string) string {
	node := state.node
	prefix := service.bulletListMarker + "   "
	parent := node.Parent
	if parent != nil && strings.EqualFold(parent.Data, "ol") {
		start := 1
		if v, ok := mdAttr(parent, "start"); ok {
			start = atoiOr(v, 1)
		}
		index := 0
		for i, c := range mdElementChildren(parent) {
			if c == node {
				index = i
				break
			}
		}
		prefix = itoaMd(start+index) + ".  "
	}
	isParagraph := strings.HasSuffix(content, "\n")
	c := trimNewlinesMd(content)
	if isParagraph {
		c += "\n"
	}
	indent := strings.Repeat(" ", len(prefix))
	c = listItemIndentRe.ReplaceAllString(c, "\n"+indent)
	out := prefix + c
	if node.NextSibling != nil {
		out += "\n"
	}
	return out
}

var listItemIndentRe = regexp.MustCompile(`\n`)

func preReplacement(service *turndownService, node *html.Node, content string) string {
	// fencedCodeBlock：pre > code
	first := node.FirstChild
	if first != nil && first.Type == html.ElementNode && strings.EqualFold(first.Data, "code") {
		className, _ := mdAttr(first, "class")
		language := ""
		if m := languageClassRe.FindStringSubmatch(className); m != nil {
			language = m[1]
		}
		code := mdTextContent(first)
		fenceChar := "`"
		fenceSize := 3
		for _, m := range fenceInCodeRe.FindAllString(code, -1) {
			if len(m) >= fenceSize {
				fenceSize = len(m) + 1
			}
		}
		fence := strings.Repeat(fenceChar, fenceSize)
		code = strings.TrimSuffix(code, "\n")
		return "\n\n" + fence + language + "\n" + code + "\n" + fence + "\n\n"
	}
	// 非 pre>code：turndown defaultReplacement（pre 是 block）
	return "\n\n" + content + "\n\n"
}

var languageClassRe = regexp.MustCompile(`language-(\S+)`)
var fenceInCodeRe = regexp.MustCompile("(?m)^`{3,}")

func imgReplacement(service *turndownService, node *html.Node) string {
	alt, _ := mdAttr(node, "alt")
	src, _ := mdAttr(node, "src")
	title, _ := mdAttr(node, "title")
	alt = escapeMarkdown(cleanAttribute(alt))
	src = escapeLinkDestination(src)
	titlePart := ""
	if cleanAttribute(title) != "" {
		titlePart = ` "` + escapeLinkTitle(cleanAttribute(title)) + `"`
	}
	if src == "" {
		return ""
	}
	return "![" + alt + "](" + src + titlePart + ")"
}

func inlineLinkReplacement(content, href string, node *html.Node) string {
	href = escapeLinkDestination(href)
	title, _ := mdAttr(node, "title")
	titlePart := ""
	if cleanAttribute(title) != "" {
		titlePart = ` "` + escapeLinkTitle(cleanAttribute(title)) + `"`
	}
	return "[" + content + "](" + href + titlePart + ")"
}

func inlineCodeReplacement(content string) string {
	if content == "" {
		return ""
	}
	content = mdNewlineAnyRe.ReplaceAllString(content, " ")
	extraSpace := ""
	if mdCodeExtraSpaceRe.MatchString(content) {
		extraSpace = " "
	}
	delimiter := "`"
	for strings.Contains(content, delimiter) {
		delimiter += "`"
	}
	// turndown: matches = content.match(/`+/gm); while(matches.indexOf(delimiter)!==-1)
	// 等价于 delimiter 含于某个 run 时增长。
	for {
		grow := false
		for _, m := range mdBacktickRunRe.FindAllString(content, -1) {
			if m == delimiter {
				grow = true
				break
			}
		}
		if !grow {
			break
		}
		delimiter += "`"
	}
	return delimiter + extraSpace + content + extraSpace + delimiter
}

var (
	mdNewlineAnyRe     = regexp.MustCompile(`\r?\n|\r`)
	mdCodeExtraSpaceRe = regexp.MustCompile("^`|^ .*?[^ ].* $|`$")
	mdBacktickRunRe    = regexp.MustCompile("`+")
)

func cleanAttribute(attribute string) string {
	if attribute == "" {
		return ""
	}
	return mdAttrNewlinesRe.ReplaceAllString(attribute, "\n")
}

var mdAttrNewlinesRe = regexp.MustCompile(`(\n+\s*)+`)

func escapeLinkDestination(destination string) string {
	escaped := mdLinkDestEscapeRe.ReplaceAllString(destination, `\$1`)
	if strings.Contains(escaped, " ") {
		return "<" + escaped + ">"
	}
	return escaped
}

var mdLinkDestEscapeRe = regexp.MustCompile(`([<>()])`)

func escapeLinkTitle(title string) string {
	return strings.ReplaceAll(title, `"`, `\"`)
}

func trimNewlinesMd(s string) string {
	s = strings.Trim(s, "\n")
	return s
}

func atoiOr(s string, fallback int) int {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return fallback
		}
		n = n*10 + int(r-'0')
		if n > 1<<30 {
			return fallback
		}
	}
	if s == "" {
		return fallback
	}
	return n
}

func itoaMd(n int) string {
	if n == 0 {
		return "0"
	}
	negative := n < 0
	if negative {
		n = -n
	}
	var buf [20]byte
	pos := len(buf)
	for n > 0 {
		pos--
		buf[pos] = byte('0' + n%10)
		n /= 10
	}
	if negative {
		pos--
		buf[pos] = '-'
	}
	return string(buf[pos:])
}

func headingLevel(name string) (int, bool) {
	if len(name) != 2 || name[0] != 'h' || name[1] < '1' || name[1] > '6' {
		return 0, false
	}
	return int(name[1] - '0'), true
}

// ---------------------------------------------------------------------------
// dsh 表格规则（padEnd(3)、colspan 空格补齐、混合 th/td 首行）
// ---------------------------------------------------------------------------

func dshTableCell(service *turndownService, state mdNodeState, content string) string {
	node := state.node
	row := node.Parent
	index := 0
	for i, c := range mdChildNodes(row) {
		if c == node {
			index = i
			break
		}
	}
	out := renderMdTableCell(content, index)
	// colspan 空单元格补齐（上限 20）
	span := atoiOr(func() string { v, _ := mdAttr(node, "colspan"); return v }(), 1)
	if span < 1 {
		span = 1
	}
	if span > 20 {
		span = 20
	}
	for i := 1; i < span; i++ {
		out += renderMdTableCell("", index+i)
	}
	return out
}

func renderMdTableCell(content string, index int) string {
	prefix := " "
	if index == 0 {
		prefix = "| "
	}
	escaped := strings.TrimSpace(content)
	escaped = strings.ReplaceAll(escaped, "\n\r", "<br>")
	escaped = strings.ReplaceAll(escaped, "\n", "<br>")
	escaped = mdPipeRe.ReplaceAllString(escaped, `\|`)
	for utf8.RuneCountInString(escaped) < 3 {
		escaped += " "
	}
	return prefix + escaped + " |"
}

var mdPipeRe = regexp.MustCompile(`\|+`)

func dshTableRow(service *turndownService, state mdNodeState, content string) string {
	node := state.node
	border := ""
	if isMdHeadingRow(node) {
		var borderCells strings.Builder
		cells := mdChildNodes(node)
		for i, cellNode := range cells {
			if cellNode == nil || (cellNode.Type != html.ElementNode) {
				continue
			}
			borderCells.WriteString(renderMdTableCell(tableBorder(cellNode), i))
		}
		border = borderCells.String()
	}
	out := "\n" + content
	if border != "" {
		out += "\n" + border
	}
	return out
}

// isMdHeadingRow：joplin gfm 语义 + dsh 混合表头放宽——parent 是 thead，或是
// table/首个非空 tbody 的首行；dsh 放宽为"至少一个 th"（维基 infobox 的
// label-value 形态也出分隔行）。turndown 的 table.rows[0] 对应 DOM 首个 tr。
func isMdHeadingRow(row *html.Node) bool {
	section := row.Parent
	if section == nil {
		return false
	}
	table := section.Parent
	inHeading := mdNodeName(section) == "thead"
	if !inHeading && table != nil {
		// parentNode.firstChild === tr && (parent is TABLE or isFirstTbody)
		name := mdNodeName(section)
		if (name == "table" || isFirstTbody(section)) && firstElementChildOf(section) == row {
			inHeading = true
		}
	}
	if !inHeading {
		return false
	}
	cells := mdElementChildren(row)
	if len(cells) == 0 {
		return false
	}
	for _, c := range cells {
		if strings.EqualFold(c.Data, "th") {
			return true
		}
	}
	return false
}

// isFirstTbody 与 joplin 一致：tbody 且无前兄弟，或前兄弟是内容为空的 thead。
func isFirstTbody(element *html.Node) bool {
	if mdNodeName(element) != "tbody" {
		return false
	}
	prev := element.PrevSibling
	if prev == nil {
		return true
	}
	return mdNodeName(prev) == "thead" && strings.TrimSpace(mdTextContent(prev)) == ""
}

func firstElementChildOf(n *html.Node) *html.Node {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode {
			return c
		}
	}
	return nil
}

func tableBorder(cellNode *html.Node) string {
	align, _ := mdAttr(cellNode, "align")
	if align == "" {
		if style, ok := mdAttr(cellNode, "style"); ok {
			// 解析 text-align
			for _, decl := range strings.Split(style, ";") {
				sep := strings.Index(decl, ":")
				if sep < 0 {
					continue
				}
				prop := strings.ToLower(strings.TrimSpace(decl[:sep]))
				value := strings.ToLower(strings.TrimSpace(decl[sep+1:]))
				if prop == "text-align" {
					align = value
					break
				}
			}
		}
	}
	switch strings.ToLower(align) {
	case "left":
		return ":---"
	case "right":
		return "---:"
	case "center":
		return ":---:"
	}
	return "---"
}

// dshTableReplacement 对应 joplin rules.table（dsh 未覆盖该规则）：
//   - tableShouldBeHtml（含 code/列表/标题/引用/嵌套表）→ 原样保留 HTML；
//   - tableShouldBeSkipped（单格表/含嵌套表）→ 内容直出；
//   - 否则合并行并补空表头（无分隔行时），caption 前置。
func dshTableReplacement(service *turndownService, state mdNodeState, content string) string {
	node := state.node
	if mdTableShouldBeHTML(node) {
		// joplin 用 div.joplin-table-wrapper 包裹以保留原样 HTML（长表格可横向
		// 滚动）；已有该 wrapper 父节点时不重复包裹。
		if parent := node.Parent; parent != nil && mdNodeName(parent) == "div" {
			if class, _ := mdAttr(parent, "class"); strings.Contains(class, "joplin-table-wrapper") {
				return mdRenderNode(node)
			}
		}
		return "\n\n<div class=\"joplin-table-wrapper\">" + mdRenderNode(node) + "</div>\n\n"
	}
	if mdTableShouldBeSkipped(node) {
		return content
	}
	content = mdMultiNewlineLineRe.ReplaceAllString(content, "\n")
	lines := strings.Split(strings.TrimSpace(content), "\n")
	secondLineIsDivider := false
	if len(lines) >= 2 {
		secondLineIsDivider = mdDividerRe.MatchString(lines[1])
	}
	colCount := mdTableColCount(node)
	emptyHeader := ""
	if colCount > 0 && !secondLineIsDivider {
		emptyHeader = "|" + strings.Repeat("     |", colCount) + "\n|"
		for i := 0; i < colCount; i++ {
			emptyHeader += " --- |"
		}
	}
	caption := ""
	if c := mdFirstNodeByName(node, "caption"); c != nil {
		if text := strings.TrimSpace(mdTextContent(c)); text != "" {
			caption = text + "\n\n"
		}
	}
	tableContent := strings.TrimLeft(strings.ReplaceAll(emptyHeader+content, "\n\n", "\n"), "\n")
	tableContent = strings.TrimSpace(emptyHeader + content)
	return "\n\n" + caption + tableContent + "\n\n"
}

var mdMultiNewlineLineRe = regexp.MustCompile(`\n+`)

// mdTableShouldBeSkipped 与 joplin tableShouldBeSkipped 一致。
func mdTableShouldBeSkipped(table *html.Node) bool {
	if table == nil || mdNodeName(table) != "table" {
		return true
	}
	rows := mdTableRows(table)
	if len(rows) == 0 {
		return true
	}
	if len(rows) == 1 && len(mdChildNodes(rows[0])) <= 1 {
		return true
	}
	return mdNodeContainsTable(table)
}

// mdNodeContainsTable 报告节点内是否含嵌套 table。
func mdNodeContainsTable(node *html.Node) bool {
	for c := node.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode {
			if strings.EqualFold(c.Data, "table") {
				return true
			}
			if mdNodeContainsTable(c) {
				return true
			}
		}
	}
	return false
}

// mdTableShouldBeHTML 与 joplin tableShouldBeHtml 一致（preserveNestedTables
// 关闭）：含 PRE>CODE、UL/OL/H1-6/HR/BLOCKQUOTE 的表保留 HTML；嵌套表本身由
// mdTableShouldBeSkipped 处理、不进 html 保留分支。
func mdTableShouldBeHTML(table *html.Node) bool {
	return mdNodeContainsBlockMarkup(table)
}

func mdNodeContainsBlockMarkup(node *html.Node) bool {
	for c := node.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != html.ElementNode {
			continue
		}
		name := strings.ToLower(c.Data)
		switch name {
		case "pre":
			return mdIsCodeBlock(c)
		case "ul", "ol", "hr", "blockquote", "h1", "h2", "h3", "h4", "h5", "h6":
			return true
		}
		if mdNodeContainsBlockMarkup(c) {
			return true
		}
	}
	return false
}

func mdIsCodeBlock(node *html.Node) bool {
	if mdNodeName(node) != "pre" {
		return false
	}
	first := node.FirstChild
	return first != nil && first.Type == html.ElementNode && strings.EqualFold(first.Data, "code")
}

// mdTableRows 返回表内全部 tr（DOM 顺序，跨 thead/tbody/tfoot）。
func mdTableRows(table *html.Node) []*html.Node {
	var rows []*html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type != html.ElementNode {
				continue
			}
			if strings.EqualFold(c.Data, "tr") {
				rows = append(rows, c)
				continue
			}
			walk(c)
		}
	}
	walk(table)
	return rows
}

func mdTableColCount(table *html.Node) int {
	max := 0
	for _, row := range mdTableRows(table) {
		if n := len(mdChildNodes(row)); n > max {
			max = n
		}
	}
	return max
}

func mdFirstNodeByName(node *html.Node, name string) *html.Node {
	for c := node.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode {
			if strings.EqualFold(c.Data, name) {
				return c
			}
			if found := mdFirstNodeByName(c, name); found != nil {
				return found
			}
		}
	}
	return nil
}

// mdRenderNode 序列化节点为 HTML（joplin 的 node.outerHTML 等价物）。
func mdRenderNode(node *html.Node) string {
	var builder strings.Builder
	_ = html.Render(&builder, node)
	return builder.String()
}

var mdDividerRe = regexp.MustCompile(`\| :?---`)
