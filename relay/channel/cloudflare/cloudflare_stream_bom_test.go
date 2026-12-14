package cloudflare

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

// 共享扫描器已按行剥离 UTF-8 BOM（relay/helper/stream_scanner.go），但本渠道
// 自建 bufio.Scanner，`strings.HasPrefix(data, "data:")` 遇到 BOM 前缀判定失败，
// 首帧被静默丢弃；只有一帧时响应为空。BOM 只可能出现在流的最开头。
func TestCloudflareStreamStripsLeadingBOM(t *testing.T) {
	bom := "\xef\xbb\xbf"
	body := bom + "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n" +
		"data: [DONE]\n\n"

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
		ChannelMeta:  &relaycommon.ChannelMeta{UpstreamModelName: "cf-model"},
	}

	apiErr, _ := cfStreamHandler(c, info, resp)
	require.Nil(t, apiErr)
	require.Contains(t, recorder.Body.String(), "hi",
		"首帧带 BOM 时 data: 前缀判定不得失败，否则整帧被丢弃")
}
