package zhipu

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

// 共享扫描器按行剥离 UTF-8 BOM，但本渠道自建 bufio.Scanner，首行 `data:` 前缀
// 判定失败，首帧内容被静默丢弃。BOM 只可能出现在流开头。
func TestZhipuStreamStripsLeadingBOM(t *testing.T) {
	bom := "\xef\xbb\xbf"
	body := bom + "data: hi\n" +
		"meta: {\"request_id\":\"r1\",\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":2,\"total_tokens\":5}}\n"

	gin.SetMode(gin.TestMode)
	recorder := &closeNotifyRecorder{ResponseRecorder: httptest.NewRecorder(), closeChan: make(chan bool)}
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
		ChannelMeta:  &relaycommon.ChannelMeta{UpstreamModelName: "glm-4"},
	}

	_, apiErr := zhipuStreamHandler(c, info, resp)
	require.Nil(t, apiErr)
	require.Contains(t, recorder.Body.String(), "hi",
		"首行带 BOM 时 data: 前缀判定不得失败，否则首帧被丢弃")
}
