package claude

import (
	"net/http/httptest"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// These tests pin the handler-level wiring of the Claude->OpenAI stream
// strictness layer (9.2.1): HandleStreamResponseData must reject the frames
// before relaykit converts them. Removing either call must fail here.
func newClaudeOpenAIStreamInfo() (*gin.Context, *relaycommon.RelayInfo, *ClaudeResponseInfo) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)

	info := &relaycommon.RelayInfo{
		OriginModelName: "claude-sonnet-4",
		IsStream:        true,
		RelayFormat:     types.RelayFormatOpenAI,
	}
	info.ChannelMeta = &relaycommon.ChannelMeta{UpstreamModelName: "claude-sonnet-4"}
	return c, info, &ClaudeResponseInfo{Usage: &dto.Usage{}}
}

func TestHandleStreamResponseDataRejectsToolUseBlockWithoutIDForOpenAI(t *testing.T) {
	c, info, claudeInfo := newClaudeOpenAIStreamInfo()

	data := `{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","name":"lookup"}}`
	apiErr := HandleStreamResponseData(c, info, claudeInfo, data)

	require.NotNil(t, apiErr, "缺 id 的 tool_use 流式块必须报错，不得产出空 id 的 tool_call")
}

func TestHandleStreamResponseDataRejectsUnknownStreamEventTypeForOpenAI(t *testing.T) {
	c, info, claudeInfo := newClaudeOpenAIStreamInfo()

	data := `{"type":"future_event"}`
	apiErr := HandleStreamResponseData(c, info, claudeInfo, data)

	require.NotNil(t, apiErr, "未知流式事件类型必须报错，不得被静默丢弃")
}

func TestHandleStreamResponseDataRejectsUnknownStopReasonForOpenAI(t *testing.T) {
	c, info, claudeInfo := newClaudeOpenAIStreamInfo()

	data := `{"type":"message_delta","delta":{"stop_reason":"future_reason"}}`
	apiErr := HandleStreamResponseData(c, info, claudeInfo, data)

	require.NotNil(t, apiErr, "未知 stop_reason 必须按本地严格语义报错")
}

func TestHandleStreamResponseDataAcceptsNormalFrameForOpenAI(t *testing.T) {
	c, info, claudeInfo := newClaudeOpenAIStreamInfo()

	data := `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hi"}}`
	apiErr := HandleStreamResponseData(c, info, claudeInfo, data)

	require.Nil(t, apiErr, "正常内容帧不得被严格校验误拒")
}
