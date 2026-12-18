package oaichat

import "strings"

// 本地补丁（LOCAL_PATCHES P-4.9 响应半边）：think 标签提取。宿主把
// SplitThinkTaggedContent 用于响应侧（流式经 ThinkTagStreamSplitter，非流式
// 经 ExtractThinkTagsFromTextResponse），但 relaykit 的响应转换器作为独立
// 库也必须能处理标签内嵌的推理——上游各响应输入方在宿主入口已经提取，转换器
// 内再提取一次时对无标签内容零改动。实现自宿主原样迁入（两种关闭标签变体：
// DeepSeek-R1 的 ASCII 形式与 DeepSeek-V3 的 ▁ 形式）。
const (
	// respThinkTagOpen opens the reasoning block DeepSeek-style upstreams emit.
	respThinkTagOpen = "\x3cthink\x3e"
	// respThinkTagClose is the DeepSeek-R1 form of the close marker.
	respThinkTagClose = "\x3c/think\x3e"
	// respThinkTagCloseFull is the DeepSeek-V3 form of the close marker.
	respThinkTagCloseFull = "\x3c｜▁end▁of▁thinking｜\x3e"
)

var (
	respThinkOpenTags  = []string{respThinkTagOpen}
	respThinkCloseTags = []string{respThinkTagCloseFull, respThinkTagClose}
)

// splitThinkTaggedContent splits a complete content string into the visible
// text and the reasoning wrapped in think tags. found reports whether at
// least one complete pair was consumed; otherwise the input is returned
// unchanged (an unterminated open tag keeps its raw text, because treating
// ordinary prose as a tag start would rewrite it). Visible text outside the
// pair is preserved byte for byte.
func splitThinkTaggedContent(content string) (visible string, reasoning string, found bool) {
	if !hasAnyTag(content, respThinkOpenTags) {
		return content, "", false
	}

	var visibleBuilder strings.Builder
	var reasoningBuilder strings.Builder
	cursor := 0
	for {
		openIdx, openLen := indexAnyTag(content, cursor, respThinkOpenTags)
		if openIdx < 0 {
			visibleBuilder.WriteString(content[cursor:])
			break
		}
		reasoningStart := openIdx + openLen
		closeIdx, closeLen := indexAnyTag(content, reasoningStart, respThinkCloseTags)
		if closeIdx < 0 {
			// Unterminated: not a complete pair. Keep the raw text.
			visibleBuilder.WriteString(content[cursor:])
			break
		}
		visibleBuilder.WriteString(content[cursor:openIdx])
		reasoningBuilder.WriteString(content[reasoningStart:closeIdx])
		cursor = closeIdx + closeLen
		found = true
	}

	if !found {
		return content, "", false
	}
	return visibleBuilder.String(), reasoningBuilder.String(), true
}

func hasAnyTag(s string, tags []string) bool {
	for _, tag := range tags {
		if strings.Contains(s, tag) {
			return true
		}
	}
	return false
}

// indexAnyTag returns the earliest match of any tag in s starting at offset.
func indexAnyTag(s string, offset int, tags []string) (index int, length int) {
	best := -1
	bestLen := 0
	for _, tag := range tags {
		rel := strings.Index(s[offset:], tag)
		if rel < 0 {
			continue
		}
		abs := offset + rel
		if best < 0 || abs < best || (abs == best && len(tag) > bestLen) {
			best = abs
			bestLen = len(tag)
		}
	}
	return best, bestLen
}
