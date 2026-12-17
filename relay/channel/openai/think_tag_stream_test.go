package openai

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// The markers are spelled with Go escapes so this source carries no literal
// angle brackets; relay/common/think_tag.go documents the convention.
const (
	testThinkOpen  = "\x3cthink\x3e"
	testThinkClose = "\x3c/think\x3e"
)

func claudeThinkTagInfo() *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		RelayFormat: types.RelayFormatClaude,
		// SendResponseCount 1 makes the converter emit message_start first.
		SendResponseCount: 1,
		ClaudeConvertInfo: &relaycommon.ClaudeConvertInfo{
			LastMessagesType: relaycommon.LastMessageTypeNone,
		},
	}
}

// sseDataPayloads returns the JSON payload of every "data: " line in an SSE
// body, so assertions can look at the decoded fields instead of the serialised
// bytes.
func sseDataPayloads(t *testing.T, body string) []string {
	t.Helper()
	payloads := make([]string, 0)
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "data: ") {
			payloads = append(payloads, strings.TrimPrefix(line, "data: "))
		}
	}
	return payloads
}

// TestHandleStreamFormatExtractsThinkTagsForClaudeClient is the wiring under
// test: HandleStreamFormat must move think tags out of the content string
// before the frame is converted, otherwise the Claude client receives the raw
// markers as answer text. The model name carries no reasoning marker, so the
// only thing that can open the thinking block is the extraction itself.
func TestHandleStreamFormatExtractsThinkTagsForClaudeClient(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)

	info := claudeThinkTagInfo()
	frame := dto.ChatCompletionsStreamResponse{
		Id:    "chatcmpl-thinktag",
		Model: "some-upstream-model",
		Choices: []dto.ChatCompletionsStreamResponseChoice{{
			Delta: dto.ChatCompletionsStreamResponseChoiceDelta{
				Content: common.GetPointer("here is the answer" + testThinkOpen + "\ninternal reasoning\n" + testThinkClose),
			},
		}},
	}
	raw, err := common.Marshal(frame)
	require.NoError(t, err)

	require.NoError(t, HandleStreamFormat(c, info, string(raw), false, false))

	var reasoning strings.Builder
	var text strings.Builder
	sawThinkingBlock := false
	for _, payload := range sseDataPayloads(t, recorder.Body.String()) {
		var event dto.ClaudeResponse
		if err := common.UnmarshalJsonStr(payload, &event); err != nil {
			continue
		}
		if event.Type == "content_block_start" && event.ContentBlock != nil && event.ContentBlock.Type == "thinking" {
			sawThinkingBlock = true
		}
		if event.Delta == nil {
			continue
		}
		switch event.Delta.Type {
		case "thinking_delta":
			reasoning.WriteString(*event.Delta.Thinking)
		case "text_delta":
			text.WriteString(*event.Delta.Text)
		}
	}

	require.True(t, sawThinkingBlock, "the extracted reasoning must open a thinking block")
	require.Equal(t, "\ninternal reasoning\n", reasoning.String())
	require.Equal(t, "here is the answer", text.String())
	require.NotContains(t, text.String(), testThinkOpen)
	require.NotContains(t, text.String(), testThinkClose)
	require.True(t, relaycommon.ThinkTagsExtracted(info))
}

// TestHandleStreamFormatLeavesThinkTagsForThinkingToContentChannel pins the
// opt-out: a channel configured for thinking_to_content wants the reasoning in
// content as tags, so extraction must not undo the operator's choice.
func TestHandleStreamFormatLeavesThinkTagsForThinkingToContentChannel(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)

	info := claudeThinkTagInfo()
	info.RelayFormat = types.RelayFormatOpenAI
	frame := dto.ChatCompletionsStreamResponse{
		Id:    "chatcmpl-thinktag",
		Model: "some-upstream-model",
		Choices: []dto.ChatCompletionsStreamResponseChoice{{
			Delta: dto.ChatCompletionsStreamResponseChoiceDelta{
				Content: common.GetPointer("answer" + testThinkOpen + "reasoning" + testThinkClose),
			},
		}},
	}
	raw, err := common.Marshal(frame)
	require.NoError(t, err)

	require.NoError(t, HandleStreamFormat(c, info, string(raw), false, true))

	require.Nil(t, info.ThinkTagSplitter, "thinking_to_content must not allocate splitter state")

	payloads := sseDataPayloads(t, recorder.Body.String())
	require.Len(t, payloads, 1)
	var chunk dto.ChatCompletionsStreamResponse
	require.NoError(t, common.UnmarshalJsonStr(payloads[0], &chunk))
	require.Equal(t, "answer"+testThinkOpen+"reasoning"+testThinkClose, chunk.Choices[0].Delta.GetContentString())
}

// TestHandleStreamFormatFlushesSplitterOnTerminalFrame is the flush wiring
// regression: a stream truncated inside an open think block must still deliver
// the buffered reasoning instead of dropping it, and the trailing bytes held by
// the splitter must reach the client. Before the fix FinishThinkTagStream had
// no production caller, so any withheld bytes were silently lost.
func TestHandleStreamFormatFlushesSplitterOnTerminalFrame(t *testing.T) {
	gin.SetMode(gin.TestMode)

	run := func(t *testing.T, relayFormat types.RelayFormat) {
		t.Helper()
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)

		info := claudeThinkTagInfo()
		info.RelayFormat = relayFormat

		first := dto.ChatCompletionsStreamResponse{
			Id:    "chatcmpl-truncated",
			Model: "some-upstream-model",
			Choices: []dto.ChatCompletionsStreamResponseChoice{{
				Delta: dto.ChatCompletionsStreamResponseChoiceDelta{
					Content: common.GetPointer("answer " + testThinkOpen + "\ntruncated reasoning"),
				},
			}},
		}
		raw, err := common.Marshal(first)
		require.NoError(t, err)
		require.NoError(t, HandleStreamFormat(c, info, string(raw), false, false))

		// 终端帧：delta 为空，只有 finish_reason。
		fr := "length"
		terminal := dto.ChatCompletionsStreamResponse{
			Id:    "chatcmpl-truncated",
			Model: "some-upstream-model",
			Choices: []dto.ChatCompletionsStreamResponseChoice{{
				Delta:        dto.ChatCompletionsStreamResponseChoiceDelta{},
				FinishReason: &fr,
			}},
		}
		raw, err = common.Marshal(terminal)
		require.NoError(t, err)
		require.NoError(t, HandleStreamFormat(c, info, string(raw), false, false))
		// flush 接线在 HandleFinalResponseWithError：流结束时一次性释放。
		require.NoError(t, HandleFinalResponseWithError(c, info, string(raw),
			"chatcmpl-truncated", 0, "some-upstream-model", "", &dto.Usage{}, false))

		var recovered string
		for _, payload := range sseDataPayloads(t, recorder.Body.String()) {
			if relayFormat == types.RelayFormatGemini {
				var gemini dto.GeminiChatResponse
				if err := common.UnmarshalJsonStr(payload, &gemini); err == nil {
					for _, candidate := range gemini.Candidates {
						for _, part := range candidate.Content.Parts {
							recovered += part.Text
						}
					}
				}
				continue
			}
			var event dto.ClaudeResponse
			if err := common.UnmarshalJsonStr(payload, &event); err != nil {
				continue
			}
			if event.Delta != nil && event.Delta.Thinking != nil {
				recovered += *event.Delta.Thinking
			}
			if event.Delta != nil && event.Delta.Text != nil {
				recovered += *event.Delta.Text
			}
		}
		// Flush 把未闭合标记按"不是标签"规则以原始字节归还（与
		// SplitThinkTaggedContent 的语义一致）。关键是内容不能丢：推理或
		// 原始字节二者必有一处承载被缓冲的文本。
		require.Contains(t, recovered, "\ntruncated reasoning",
			"bytes buffered by the splitter must reach the client, not be dropped")

		// 仅断言 Contains 会让"内容排到终止帧之后"和"内容重复下发"两类回归
		// 漏过：严格客户端丢弃终态之后的事件，重复下发则会让同一段推理
		// 出现两次。这里按帧序断言：承载 flush 字节的帧恰好一个，且它在
		// 终止帧之前。
		if relayFormat == types.RelayFormatGemini {
			frames := geminiFrameTexts(t, recorder.Body.String())
			require.Equal(t, 1, countFramesContaining(frames, "\ntruncated reasoning"),
				"the flushed bytes must be emitted exactly once: %v", frames)
			flushIndex, terminalIndex := -1, -1
			for i, frame := range frames {
				if strings.Contains(frame.text, "\ntruncated reasoning") {
					flushIndex = i
				}
				if frame.finishReason != "" {
					terminalIndex = i
				}
			}
			require.NotEqual(t, -1, terminalIndex, "the stream must carry a finishReason")
			require.Less(t, flushIndex, terminalIndex,
				"flushed bytes must precede the terminal frame: %v", frames)
			return
		}

		events := sseEventTypes(t, recorder.Body.String())
		require.Equal(t, 1, countEventType(events, "message_stop"),
			"the stream must terminate exactly once: %v", events)
		require.Equal(t, 1, countEventType(events, "message_delta"),
			"message_delta must appear exactly once: %v", events)
		require.NotEmpty(t, events, "the stream must emit events")
		require.Equal(t, "message_stop", events[len(events)-1],
			"message_stop is the terminal event; nothing may follow it: %v", events)
	}

	t.Run("claude", func(t *testing.T) { run(t, types.RelayFormatClaude) })
	t.Run("gemini", func(t *testing.T) { run(t, types.RelayFormatGemini) })
}

// TestHandleStreamFormatKeepsPerFrameExtractionAcrossFrames is the regression
// for the 06a063ef0 follow-up: an earlier attempt called FinishThinkTagStream
// on every frame, which re-fed each frame's already-extracted bytes into the
// splitter, leaked the raw open marker as content and broke extraction for the
// rest of the stream. Per-frame handling must only extract; the flush is
// terminal-only (HandleFinalResponseWithError).
func TestHandleStreamFormatKeepsPerFrameExtractionAcrossFrames(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)

	info := claudeThinkTagInfo()

	// 帧尾停留在 open 块内部：内容必须被 withheld，原始标记不得外泄。
	first := dto.ChatCompletionsStreamResponse{
		Id:    "chatcmpl-multiframe",
		Model: "some-upstream-model",
		Choices: []dto.ChatCompletionsStreamResponseChoice{{
			Delta: dto.ChatCompletionsStreamResponseChoiceDelta{
				Content: common.GetPointer("a" + testThinkOpen + "held1"),
			},
		}},
	}
	raw, err := common.Marshal(first)
	require.NoError(t, err)
	require.NoError(t, HandleStreamFormat(c, info, string(raw), false, false))

	second := dto.ChatCompletionsStreamResponse{
		Id:    "chatcmpl-multiframe",
		Model: "some-upstream-model",
		Choices: []dto.ChatCompletionsStreamResponseChoice{{
			Delta: dto.ChatCompletionsStreamResponseChoiceDelta{
				Content: common.GetPointer("held2" + testThinkClose + "b"),
			},
		}},
	}
	raw, err = common.Marshal(second)
	require.NoError(t, err)
	require.NoError(t, HandleStreamFormat(c, info, string(raw), false, false))

	var thinking string
	var text string
	for _, payload := range sseDataPayloads(t, recorder.Body.String()) {
		var event dto.ClaudeResponse
		if err := common.UnmarshalJsonStr(payload, &event); err != nil {
			continue
		}
		if event.Delta != nil && event.Delta.Thinking != nil {
			thinking += *event.Delta.Thinking
		}
		if event.Delta != nil && event.Delta.Text != nil {
			text += *event.Delta.Text
		}
	}
	require.Equal(t, "ab", text, "bytes before the open marker and after the close marker are visible")
	require.Equal(t, "held1held2", thinking, "reasoning reassembles across frames")
	require.NotContains(t, text, testThinkOpen, "the raw marker must not leak as content")
	require.NotContains(t, text, "held1", "withheld in-tag bytes must not leak as content")
}

// TestHandleFinalResponseFlushesOnUsageOnlyTerminalFrame covers the terminal
// shape include_usage produces: the last upstream frame carries an empty
// choices array. The flush bytes must be emitted through their own terminal
// frame (the old attach-to-last-chunk approach fabricated a choice with no
// finish_reason there, which the converter neither consumed nor closed — the
// client stream hung without message_stop).
func TestHandleFinalResponseFlushesOnUsageOnlyTerminalFrame(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)

	info := claudeThinkTagInfo()

	first := dto.ChatCompletionsStreamResponse{
		Id:    "chatcmpl-usage-terminal",
		Model: "some-upstream-model",
		Choices: []dto.ChatCompletionsStreamResponseChoice{{
			Delta: dto.ChatCompletionsStreamResponseChoiceDelta{
				Content: common.GetPointer("a" + testThinkOpen + "\ntruncated reasoning"),
			},
		}},
	}
	raw, err := common.Marshal(first)
	require.NoError(t, err)
	require.NoError(t, HandleStreamFormat(c, info, string(raw), false, false))

	// usage-only 终帧：choices 为空。
	usageFrame := `{"id":"chatcmpl-usage-terminal","model":"some-upstream-model","choices":[],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`
	require.NoError(t, HandleFinalResponseWithError(c, info, usageFrame,
		"chatcmpl-usage-terminal", 0, "some-upstream-model", "", &dto.Usage{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2}, true))

	var recovered string
	for _, payload := range sseDataPayloads(t, recorder.Body.String()) {
		var event dto.ClaudeResponse
		if err := common.UnmarshalJsonStr(payload, &event); err != nil {
			continue
		}
		if event.Delta != nil && event.Delta.Thinking != nil {
			recovered += *event.Delta.Thinking
		}
		if event.Delta != nil && event.Delta.Text != nil {
			recovered += *event.Delta.Text
		}
	}
	// 未闭合标签按"不是标签"规则以原始字节归还（SplitThinkTaggedContent 同
	// 语义），所以这里断言字节不丢而不是断言进 thinking 块。
	require.Contains(t, recovered, "\ntruncated reasoning",
		"the buffered bytes must reach the client")

	// 只断言"出现过 message_stop"会漏掉两类回归：终止事件重复（flush 伪帧
	// 与终端帧各闭合一次），以及字节被排在 message_stop 之后（严格客户端
	// 会丢弃终态之后的所有事件）。这里按事件序断言恰好一组终止、且终态在
	// 最后。
	events := sseEventTypes(t, recorder.Body.String())
	// 本用例的终端帧 choices 为空（usage-only），不经过 HandleStreamFormat，
	// SendResponseCount 停在普通帧序列的终值上；usage-only 终止分支在
	// SRC>1 时不会补发 message_start，所以这里只断言"恰好终止一次且终态在最后"，
	// 不断言 message_start 次数。首帧即 usage-only 且必须补 message_start 的场景由
	// TestUsageOnlyFirstFrameTerminates 覆盖。
	require.Equal(t, 1, countEventType(events, "message_delta"),
		"message_delta must appear exactly once: %v", events)
	require.Equal(t, 1, countEventType(events, "message_stop"),
		"the stream must terminate exactly once: %v", events)
	require.NotEmpty(t, events, "the stream must emit events")
	require.Equal(t, "message_stop", events[len(events)-1],
		"message_stop is the terminal event; nothing may follow it: %v", events)
}

// TestHandleFinalResponseFlushesAfterConverterClosedLifecycle covers the case
// where the upstream's last content frame carries both usage and finish_reason:
// the converter closes the message lifecycle (Done=true) on that frame, which
// used to swallow the flush frame and drop the buffered bytes.
func TestHandleFinalResponseFlushesAfterConverterClosedLifecycle(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)

	info := claudeThinkTagInfo()

	contentFrame := `{"id":"chatcmpl-closed","model":"some-upstream-model","choices":[{"index":0,"delta":{"content":"` + testThinkOpen + `held"},"finish_reason":"length"}],"usage":{"prompt_tokens":1,"completion_tokens":2,"total_tokens":3}}`
	require.NoError(t, HandleStreamFormat(c, info, contentFrame, false, false))
	require.True(t, info.ClaudeConvertInfo.Done, "precondition: the content frame closed the converter lifecycle")

	err := HandleFinalResponseWithError(c, info, `{"id":"chatcmpl-closed","model":"some-upstream-model","choices":[]}`,
		"chatcmpl-closed", 0, "some-upstream-model", "", &dto.Usage{}, true)
	require.NoError(t, err)

	body := recorder.Body.String()
	require.Contains(t, body, "held", "the buffered bytes must reach the client even after the lifecycle closed")

	// 事件序断言：字节必须落在 message_stop 之前（message_stop 是 Anthropic
	// SSE 的终态，之后的事件会被严格客户端丢弃），且终止事件只出现一次——
	// 带缓冲的 flush 曾在 message_stop 之后重放内容并追加第二组
	// message_delta/message_stop（768e1692d 回归）。
	events := sseEventTypes(t, body)
	stopCount := 0
	stopIndex := -1
	for i, eventType := range events {
		if eventType == "message_stop" {
			stopCount++
			if stopIndex == -1 {
				stopIndex = i
			}
		}
	}
	require.Equal(t, 1, stopCount, "the stream must terminate exactly once: %v", events)
	require.NotEqual(t, -1, stopIndex, "the stream must terminate with message_stop")
	for i, eventType := range events {
		if i > stopIndex {
			require.NotContains(t, eventType, "content_block",
				"no content event may follow message_stop: %v", events)
		}
	}
	require.Contains(t, claudeThinkingText(t, body)+claudeTextText(t, body), "held",
		"the held bytes must reach the client (thinking for closed tags, raw text for unterminated ones)")
}

// claudeTextText concatenates every text delta in an SSE body.
func claudeTextText(t *testing.T, body string) string {
	t.Helper()
	var text string
	for _, payload := range sseDataPayloads(t, body) {
		var event dto.ClaudeResponse
		if err := common.UnmarshalJsonStr(payload, &event); err != nil {
			continue
		}
		if event.Delta != nil && event.Delta.Text != nil {
			text += *event.Delta.Text
		}
	}
	return text
}

// sseEventTypes returns the event type of every data payload in an SSE body,
// in order, so tests can assert on protocol ordering.
func sseEventTypes(t *testing.T, body string) []string {
	t.Helper()
	var types []string
	for _, payload := range sseDataPayloads(t, body) {
		var event dto.ClaudeResponse
		if err := common.UnmarshalJsonStr(payload, &event); err != nil {
			continue
		}
		types = append(types, event.Type)
	}
	return types
}

// countEventType returns how many events in the ordered list carry the given
// Anthropic SSE event type.
func countEventType(events []string, want string) int {
	count := 0
	for _, eventType := range events {
		if eventType == want {
			count++
		}
	}
	return count
}

// geminiFrame is one Gemini SSE data frame reduced to the fields these tests
// assert on: the concatenated text of every part, and the candidate's
// finishReason.
type geminiFrame struct {
	text         string
	finishReason string
}

// geminiFrameTexts parses a Gemini SSE body into ordered frames so tests can
// assert on frame ordering (Gemini has no message_stop terminator; the frame
// carrying finishReason is the terminal one).
func geminiFrameTexts(t *testing.T, body string) []geminiFrame {
	t.Helper()
	var frames []geminiFrame
	for _, payload := range sseDataPayloads(t, body) {
		var gemini dto.GeminiChatResponse
		if err := common.UnmarshalJsonStr(payload, &gemini); err != nil {
			continue
		}
		frame := geminiFrame{}
		for _, candidate := range gemini.Candidates {
			if candidate.FinishReason != nil && *candidate.FinishReason != "" {
				frame.finishReason = *candidate.FinishReason
			}
			for _, part := range candidate.Content.Parts {
				frame.text += part.Text
			}
		}
		frames = append(frames, frame)
	}
	return frames
}

// countFramesContaining returns how many Gemini frames carry the given text.
func countFramesContaining(frames []geminiFrame, want string) int {
	count := 0
	for _, frame := range frames {
		if strings.Contains(frame.text, want) {
			count++
		}
	}
	return count
}

// claudeThinkingText concatenates every thinking delta in an SSE body.
func claudeThinkingText(t *testing.T, body string) string {
	t.Helper()
	var text string
	for _, payload := range sseDataPayloads(t, body) {
		var event dto.ClaudeResponse
		if err := common.UnmarshalJsonStr(payload, &event); err != nil {
			continue
		}
		if event.Delta != nil && event.Delta.Thinking != nil {
			text += *event.Delta.Thinking
		}
	}
	return text
}

// claudeThinkTagInfoFresh mimics a real request: SendResponseCount starts at 0
// and the first HandleStreamFormat call advances it to 1, matching the main
// loop (relay-openai.go), unlike claudeThinkTagInfo which pre-sets 1.
func claudeThinkTagInfoFresh() *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		RelayFormat: types.RelayFormatClaude,
		ClaudeConvertInfo: &relaycommon.ClaudeConvertInfo{
			LastMessagesType: relaycommon.LastMessageTypeNone,
		},
	}
}

func sseEventMaps(t *testing.T, body string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, payload := range sseDataPayloads(t, body) {
		var m map[string]any
		if err := common.UnmarshalJsonStr(payload, &m); err != nil {
			continue
		}
		out = append(out, m)
	}
	return out
}

// A mid-stream empty-choices frame (no usage) is not a terminal frame — the
// converter ignores it (convert.go only closes the lifecycle for a usage-only
// frame). Flushing the splitter on it would return an unclosed <think> block's
// bytes as visible text and reset the splitter, leaking the raw tag.
func TestMidStreamEmptyChoicesFrameDoesNotFlushSplitter(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	info := claudeThinkTagInfoFresh()

	require.NoError(t, HandleStreamFormat(c, info, `{"id":"m","model":"m","choices":[{"index":0,"delta":{"content":"answer `+testThinkOpen+`reasoning part1"}}]}`, false, false))
	require.NoError(t, HandleStreamFormat(c, info, `{"id":"m","model":"m","choices":[]}`, false, false))
	require.NoError(t, HandleStreamFormat(c, info, `{"id":"m","model":"m","choices":[{"index":0,"delta":{"content":" part2</think>tail"}}]}`, false, false))
	require.NoError(t, HandleFinalResponseWithError(c, info, `{"id":"m","model":"m","choices":[]}`,
		"m", 0, "m", "", &dto.Usage{}, true))

	var thinking, text string
	for _, ev := range sseEventMaps(t, recorder.Body.String()) {
		delta, _ := ev["delta"].(map[string]any)
		if v, ok := delta["thinking"].(string); ok {
			thinking += v
		}
		if v, ok := delta["text"].(string); ok {
			text += v
		}
	}
	require.Equal(t, "reasoning part1 part2", thinking,
		"reasoning must reassemble across the mid-stream empty frame")
	require.Equal(t, "answer tail", text, "visible text must not contain raw tags")
	require.NotContains(t, text, testThinkOpen, "the raw marker must not leak as content")
}

// The pre-flush before a finish_reason frame must not emit a second
// message_start: at SendResponseCount==1 an independent flush frame triggers
// the converter's message_start branch, and the terminal frame triggers it
// again. Merging the flush bytes into the terminal frame keeps it to one.
func TestPreFlushDoesNotDuplicateMessageStart(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	info := claudeThinkTagInfoFresh()

	require.NoError(t, HandleStreamFormat(c, info, `{"id":"d","model":"m","choices":[{"index":0,"delta":{"content":"`+testThinkOpen+`held"},"finish_reason":"length"}],"usage":{"prompt_tokens":1,"completion_tokens":2,"total_tokens":3}}`, false, false))
	require.NoError(t, HandleFinalResponseWithError(c, info, `{"id":"d","model":"m","choices":[]}`,
		"d", 0, "m", "", &dto.Usage{}, true))

	starts := 0
	var eventTypes []string
	for _, ev := range sseEventMaps(t, recorder.Body.String()) {
		typ, _ := ev["type"].(string)
		eventTypes = append(eventTypes, typ)
		if typ == "message_start" {
			starts++
		}
	}
	require.Equal(t, 1, starts, "message_start must appear exactly once: %v", eventTypes)
}

// A stream whose only content frame is followed by a usage-only terminal must
// still terminate: the terminal never passes through HandleStreamFormat, so its
// SendResponseCount must be advanced past the first-response gate, otherwise
// the usage-only branch is shadowed (no message_stop) and the flush frame
// re-emits message_start.
func TestUsageOnlyTerminalAfterSingleContentFrameTerminates(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	info := claudeThinkTagInfoFresh()

	require.NoError(t, HandleStreamFormat(c, info, `{"id":"p5","model":"m","choices":[{"index":0,"delta":{"content":"a`+testThinkOpen+`held"}}]}`, false, false))
	require.NoError(t, HandleFinalResponseWithError(c, info, `{"id":"p5","model":"m","choices":[],"usage":{"prompt_tokens":1,"completion_tokens":2,"total_tokens":3}}`,
		"p5", 0, "m", "", &dto.Usage{PromptTokens: 1, CompletionTokens: 2}, true))

	starts, stops := 0, 0
	for _, ev := range sseEventMaps(t, recorder.Body.String()) {
		switch ev["type"] {
		case "message_start":
			starts++
		case "message_stop":
			stops++
		}
	}
	require.Equal(t, 1, starts, "message_start must appear exactly once")
	require.Equal(t, 1, stops, "the stream must terminate with a single message_stop")
}

// An upstream that ends cleanly with EOF but never sends finish_reason
// (truncated stream: last frame has content, no usage, no finish_reason)
// must still receive a full termination — the client would otherwise report
// an incomplete stream.
func TestTruncatedStreamStillTerminates(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	info := claudeThinkTagInfoFresh()

	require.NoError(t, HandleStreamFormat(c, info, `{"id":"t","model":"m","choices":[{"index":0,"delta":{"content":"hello "}}]}`, false, false))
	require.NoError(t, HandleFinalResponseWithError(c, info, `{"id":"t","model":"m","choices":[{"index":0,"delta":{"content":"world"}}]}`,
		"t", 0, "m", "", &dto.Usage{PromptTokens: 1}, false))

	stops, deltas := 0, 0
	for _, ev := range sseEventMaps(t, recorder.Body.String()) {
		switch ev["type"] {
		case "message_stop":
			stops++
		case "message_delta":
			deltas++
		}
	}
	require.Equal(t, 1, stops, "truncated stream must terminate with exactly one message_stop")
	require.Equal(t, 1, deltas, "exactly one message_delta expected")
}

// 首帧即 usage-only（choices 为空）时，转换器必须仍然闭合消息生命周期。
// 曾经 SRC==1 分支在发出 message_start 后直接返回，empty-choices 的终止
// 分支被遮蔽：客户端收到 message_start 后再无事件，按 incomplete stream
// 报错或一直挂起。
func TestUsageOnlyFirstFrameTerminates(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	info := claudeThinkTagInfoFresh()

	require.NoError(t, HandleFinalResponseWithError(c, info,
		`{"id":"u","model":"m","choices":[],"usage":{"prompt_tokens":10,"completion_tokens":0,"total_tokens":10}}`,
		"u", 0, "m", "", &dto.Usage{PromptTokens: 10, TotalTokens: 10}, true))

	require.Equal(t,
		[]string{"message_start", "message_delta", "message_stop"},
		sseEventTypes(t, recorder.Body.String()),
		"a usage-only first frame must still terminate the message")
}

// 上游把 finish_reason 放在内容帧、usage 放在随后的 usage-only 帧（OpenAI
// include_usage 的常见形态）时，首帧不能立即闭合生命周期，否则 usage 永远
// 到不了客户端。终止事件必须恰好一组，且 usage 必须随 message_delta 下发。
func TestFirstFinishFrameDefersUsageToTerminalFrame(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	info := claudeThinkTagInfoFresh()

	require.NoError(t, HandleStreamFormat(c, info,
		`{"id":"d","model":"m","choices":[{"index":0,"delta":{"content":"hello"},"finish_reason":"stop"}]}`,
		false, false))
	require.NoError(t, HandleFinalResponseWithError(c, info,
		`{"id":"d","model":"m","choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`,
		"d", 0, "m", "", &dto.Usage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15}, true))

	body := recorder.Body.String()
	require.Equal(t,
		[]string{"message_start", "content_block_start", "content_block_delta", "content_block_stop", "message_delta", "message_stop"},
		sseEventTypes(t, body),
		"exactly one termination group, emitted after the content block")

	sawUsage := false
	for _, payload := range sseDataPayloads(t, body) {
		var event dto.ClaudeResponse
		require.NoError(t, common.UnmarshalJsonStr(payload, &event))
		if event.Type == "message_delta" && event.Usage != nil && event.Usage.OutputTokens == 5 {
			sawUsage = true
		}
	}
	require.True(t, sawUsage, "the terminal usage must reach the client")
}
