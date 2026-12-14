package openai

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// 一帧同时携带「choice0 的推理」与「choice1 的正文」是合法的多候选流
// （客户端用 n>1 时上游会这样发）。推理辅助帧由整帧复制而来，旧实现只清掉
// 无推理 choice 的推理字段，不清正文，于是 choice1 的内容既随推理帧又随
// 主帧下发，客户端渲染出两份正文。
func TestThinkingToContentAuxiliaryFramesDoNotDuplicateOtherChoicesContent(t *testing.T) {
	c, recorder := newStreamRecorder(t)
	info := newThinkingToContentInfo()

	require.NoError(t, HandleStreamFormat(c, info,
		`{"id":"x","model":"m","choices":[{"index":0,"delta":{"reasoning_content":"R1"}},{"index":1,"delta":{"content":"VISIBLE1"}}]}`, false, true))

	frames := openAiEmittedFrames(t, recorder.Body.String())
	count := 0
	for _, frame := range frames {
		for _, choice := range frame.Choices {
			if choice.Delta.GetContentString() == "VISIBLE1" {
				count++
			}
		}
	}
	require.Equal(t, 1, count,
		"另一候选的正文只应随主帧下发一次，frames=%q", frameContents(frames))
	require.True(t, containsContent(frames, "R1"), "推理内容仍须下发")
}
