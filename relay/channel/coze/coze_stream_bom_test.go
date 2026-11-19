package coze

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 共享扫描器按行剥离 UTF-8 BOM，但本渠道自建 bufio.Scanner，首行 `event:` 前缀
// 判定失败时对应 data 行没有事件名，整帧被静默丢弃。BOM 只可能出现在流开头。
func TestCozeStreamStripsLeadingBOM(t *testing.T) {
	bom := "\xef\xbb\xbf"
	body := bom + "event: conversation.message.delta\n" +
		"data: {\"content\":\"hi\"}\n\n" +
		"event: conversation.chat.completed\n" +
		"data: {\"usage\":{\"input_count\":3,\"output_count\":2,\"token_count\":5}}\n\n"

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
	info := &relaycommon.RelayInfo{
		IsStream:     true,
		StreamStatus: relaycommon.NewStreamStatus(),
		ChannelMeta:  &relaycommon.ChannelMeta{UpstreamModelName: "coze-model"},
	}

	_, apiErr := cozeChatStreamHandler(c, info, resp)
	require.Nil(t, apiErr)
	require.Contains(t, recorder.Body.String(), "hi",
		"首行带 BOM 时 event: 前缀判定不得失败，否则整帧被丢弃")
}
