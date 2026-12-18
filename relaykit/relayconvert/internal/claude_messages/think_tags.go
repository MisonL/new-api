package claudemessages

import (
	"fmt"
	"strings"
	"unicode"
)

// Claude 的历史消息里可能带 <think>…</think> 标签（DeepSeek 的 Anthropic 兼容
// 端点会把推理内容以标签形式塞进正文）。跨协议转换时这些标签必须拆出来落到
// 目标协议的 reasoning 字段，否则推理内容会作为普通文本发给上游。
//
// 下面的纯函数从宿主原样迁入：只依赖 strings，不接触宿主包，因此可以在 relaykit
// 内直接使用（relayconvert 的边界门禁禁止 relaykit import 宿主 module）。
// 「哪些模型需要拆」的判断由宿主通过 convmeta.Options.IsDeepSeekModel 注入。

const (
	thinkStartTag = "<think>"
	thinkEndTag   = "</think>"
)

// splitThinkTaggedText 把文本里的 <think>…</think> 段落拆出来。
// 返回可见文本、推理文本列表，以及是否确实拆出了推理内容。
// 没有完整配对的标签时按原文返回（不吞内容）。
func splitThinkTaggedText(text string) (string, []string, bool) {
	var visibleBuilder strings.Builder
	var reasoningTexts []string
	cursor := 0
	for {
		startRel := indexASCIIFold(text[cursor:], thinkStartTag)
		if startRel < 0 {
			appendVisibleThinkText(&visibleBuilder, text[cursor:])
			break
		}

		start := cursor + startRel
		reasoningStart := start + len(thinkStartTag)
		endRel := indexASCIIFold(text[reasoningStart:], thinkEndTag)
		if endRel < 0 {
			appendVisibleThinkText(&visibleBuilder, text[cursor:])
			break
		}

		end := reasoningStart + endRel
		appendVisibleThinkText(&visibleBuilder, text[cursor:start])
		reasoningTexts = append(reasoningTexts, text[reasoningStart:end])
		cursor = end + len(thinkEndTag)
	}

	if len(reasoningTexts) == 0 {
		return text, nil, false
	}
	visibleText := strings.TrimSpace(visibleBuilder.String())
	for _, reasoningText := range reasoningTexts {
		if strings.TrimSpace(reasoningText) != "" {
			return visibleText, reasoningTexts, true
		}
	}
	if visibleText == "" {
		return text, nil, false
	}
	return visibleText, reasoningTexts, true
}

func indexASCIIFold(text string, pattern string) int {
	if pattern == "" {
		return 0
	}
	patternLen := len(pattern)
	for index := 0; index+patternLen <= len(text); index++ {
		if equalASCIIFold(text[index:index+patternLen], pattern) {
			return index
		}
	}
	return -1
}

func equalASCIIFold(text string, pattern string) bool {
	if len(text) != len(pattern) {
		return false
	}
	for index := range pattern {
		if toLowerASCII(text[index]) != toLowerASCII(pattern[index]) {
			return false
		}
	}
	return true
}

func toLowerASCII(value byte) byte {
	if value >= 'A' && value <= 'Z' {
		return value + ('a' - 'A')
	}
	return value
}

func appendVisibleThinkText(builder *strings.Builder, text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	if builder.Len() > 0 {
		builder.WriteString(" ")
	}
	builder.WriteString(text)
}

// appendReasoningText 把一段推理文本追加到累加器里，多段之间用换行分隔。
func appendReasoningText(builder *strings.Builder, text string) {
	if text == "" {
		return
	}
	if builder.Len() > 0 {
		builder.WriteString("\n")
	}
	builder.WriteString(text)
}

// appendTrimmedReasoningText 追加去掉首尾空白后的推理文本。
func appendTrimmedReasoningText(builder *strings.Builder, text string) {
	appendReasoningText(builder, strings.TrimSpace(text))
}

// needsVisibleTextBoundarySpace 判断相邻两段可见文本之间是否需要补一个空格。
// think 标签块整段剥离后，前后两块文本的边界空白也被吞掉，需要在保留可见
// 文本时补回；行首/行尾已有空白、或落在标点处（前段以开括号收尾、后段以
// 标点开头）时不补。宿主原实现逐字迁入。
func needsVisibleTextBoundarySpace(previous string, current string) bool {
	if previous == "" || current == "" {
		return false
	}
	if isTrailingWhitespace(previous) || isLeadingWhitespace(current) {
		return false
	}
	previousRune, previousOK := lastRune(previous)
	currentRune, currentOK := firstRune(current)
	if !previousOK || !currentOK {
		return false
	}
	return !isOpeningPunctuation(previousRune) && !isLeadingPunctuation(currentRune)
}

func isTrailingWhitespace(text string) bool {
	last, ok := lastRune(text)
	return ok && unicode.IsSpace(last)
}

func isLeadingWhitespace(text string) bool {
	first, ok := firstRune(text)
	return ok && unicode.IsSpace(first)
}

func firstRune(text string) (rune, bool) {
	for _, r := range text {
		return r, true
	}
	return 0, false
}

func lastRune(text string) (rune, bool) {
	var last rune
	ok := false
	for _, r := range text {
		last = r
		ok = true
	}
	return last, ok
}

func isOpeningPunctuation(r rune) bool {
	return strings.ContainsRune("([{", r)
}

func isLeadingPunctuation(r rune) bool {
	return unicode.IsPunct(r) || unicode.IsSymbol(r)
}

// opaqueThinkingConversionError 描述「只有签名没有文本」的 thinking 块无法安全
// 表示的失败原因。宿主原实现逐字迁入。
func opaqueThinkingConversionError(messageIndex int, contentIndex int, blockType string) error {
	return fmt.Errorf(
		"cannot convert Claude %s block at messages[%d].content[%d] to OpenAI-compatible reasoning_content: the block contains opaque thinking state that cannot be represented safely; route this request to a native Anthropic-compatible channel or request thinking display=\"summarized\"",
		blockType,
		messageIndex,
		contentIndex,
	)
}
