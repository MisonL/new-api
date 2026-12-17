package openai

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
)

// thinking_to_content 的辅助帧（推理帧、think 闭合帧）由整帧 Copy 得到，
// 只清推理/终止词，不清工具调用：同一帧携带的工具调用会随辅助帧与主帧
// 各下发一次，客户端把参数增量拼接两次得到非法 JSON。
func TestThinkingToContentAuxiliaryFramesDoNotDuplicateToolCalls(t *testing.T) {
	cases := []struct {
		name   string
		frames []string
	}{
		{
			name: "close frame repeats tool calls from the closing delta",
			frames: []string{
				`{"id":"x","model":"m","choices":[{"index":0,"delta":{"reasoning_content":"R1"}}]}`,
				`{"id":"x","model":"m","choices":[{"index":0,"delta":{"content":"answer","tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"lookup","arguments":"{\"q\":1}"}}]}}]}`,
			},
		},
		{
			name: "think frame repeats tool calls from the same reasoning delta",
			frames: []string{
				`{"id":"x","model":"m","choices":[{"index":0,"delta":{"reasoning_content":"R1","content":"answer","tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"lookup","arguments":"{\"q\":1}"}}]}}]}`,
			},
		},
		{
			name: "reasoning-only frame with tool calls must still deliver them once",
			frames: []string{
				`{"id":"x","model":"m","choices":[{"index":0,"delta":{"reasoning_content":"R1","tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"lookup","arguments":"{\"q\":1}"}}]}}]}`,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, recorder := newStreamRecorder(t)
			info := newThinkingToContentInfo()
			for _, frame := range tc.frames {
				require.NoError(t, HandleStreamFormat(c, info, frame, false, true))
			}

			frames := openAiEmittedFrames(t, recorder.Body.String())
			idCount, argsCount := 0, 0
			for _, frame := range frames {
				for _, choice := range frame.Choices {
					for _, call := range choice.Delta.ToolCalls {
						if call.ID == "call_1" {
							idCount++
						}
						if strings.Contains(call.Function.Arguments, `"q":1`) {
							argsCount++
						}
					}
				}
			}
			require.Equal(t, 1, idCount, "工具调用身份只允许下发一次，frames=%v", frameDeltas(frames))
			require.Equal(t, 1, argsCount, "工具参数只允许下发一次，frames=%v", frameDeltas(frames))
		})
	}
}

func frameDeltas(frames []dto.ChatCompletionsStreamResponse) []string {
	out := make([]string, 0, len(frames))
	for _, frame := range frames {
		for _, choice := range frame.Choices {
			out = append(out, choice.Delta.GetContentString())
		}
	}
	return out
}
