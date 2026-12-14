package tencent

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

// 共享扫描器按行剥离 UTF-8 BOM，但本渠道自建 bufio.Scanner，`strings.HasPrefix
// (data, "data:")` 遇到 BOM 前缀判定失败，首帧被静默丢弃；只有一帧时响应为空。
func TestTencentStreamStripsLeadingBOM(t *testing.T) {
	bom := "\xef\xbb\xbf"
	body := bom + "data: {\"Choices\":[{\"Delta\":{\"Content\":\"hi\"}}]}\n\n" +
		"data: {\"Choices\":[{\"FinishReason\":\"stop\"}]}\n\n"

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
		ChannelMeta:  &relaycommon.ChannelMeta{UpstreamModelName: "hunyuan-lite"},
	}

	_, apiErr := tencentStreamHandler(c, info, resp)
	require.Nil(t, apiErr)
	require.Contains(t, recorder.Body.String(), "hi",
		"首帧带 BOM 时 data: 前缀判定不得失败，否则整帧被丢弃")
}
