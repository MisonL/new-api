package openai

import (
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/stretchr/testify/require"
)

// 上游按 choice.index 组织帧：一帧可以只带 index=1，此时切片位置 i=0 与
// choice 的真实索引不一致。think 块状态必须按 choice.index 记录，否则
// 推理会被记到 index 0 上，随后给从未推理的 index 0 凭空补一个 close 标签，
// 而 index 1 的 think 块永远不闭合。
func TestSendStreamDataTracksReasoningByChoiceIndexNotPosition(t *testing.T) {
	info := &relaycommon.RelayInfo{}
	info.ThinkingContentInfo = relaycommon.ThinkingContentInfo{IsFirstThinkingContent: true}
	c, recorder := newSendStreamDataRecorder(t)

	// 只带 index=1 的推理帧：切片位置是 0，choice 索引是 1。
	first := `{"id":"chatcmpl_idx","object":"chat.completion.chunk","choices":[` +
		`{"index":1,"delta":{"reasoning_content":"beta"}}]}`
	require.NoError(t, sendStreamData(c, info, first, false, true))

	// index 0 直接给正文（它从未推理），index 1 给终止词。
	second := `{"id":"chatcmpl_idx","object":"chat.completion.chunk","choices":[` +
		`{"index":0,"delta":{"content":"answer"}},` +
		`{"index":1,"finish_reason":"stop"}]}`
	require.NoError(t, sendStreamData(c, info, second, false, true))

	lines := dataLines(recorder.Body.String())
	require.Len(t, lines, 3, "reasoning frame + close frame + main frame")

	closeFrame := unmarshalStreamFrame(t, lines[1])
	var choice0, choice1 *dtoChoice
	for i := range closeFrame.Choices {
		switch closeFrame.Choices[i].Index {
		case 0:
			choice0 = &dtoChoice{content: closeFrame.Choices[i].Delta.GetContentString()}
		case 1:
			choice1 = &dtoChoice{content: closeFrame.Choices[i].Delta.GetContentString()}
		}
	}
	require.NotNil(t, choice1)
	require.Equal(t, "\n</think>\n", choice1.content,
		"推理发生在 index 1，闭合标签必须发给 index 1")
	if choice0 != nil {
		require.Empty(t, choice0.content,
			"index 0 从未推理，不能凭空得到 close 标签")
	}

	mainFrame := unmarshalStreamFrame(t, lines[2])
	for i := range mainFrame.Choices {
		if mainFrame.Choices[i].Index == 0 {
			require.Equal(t, "answer", mainFrame.Choices[i].Delta.GetContentString())
		}
	}
}

type dtoChoice struct{ content string }
