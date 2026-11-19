package cohere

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

// 共享扫描器按行剥离 UTF-8 BOM，但本渠道自建扫描器。Cohere 流是逐行 JSON，
// 首行带 BOM 时 common.Unmarshal 失败，该帧被静默丢弃（只剩 [DONE]）。
func TestCohereStreamStripsLeadingBOM(t *testing.T) {
	bom := "\xef\xbb\xbf"
	body := bom + `{"is_finished":false,"event_type":"text-generation","text":"hi"}` + "\n" +
		`{"is_finished":true,"finish_reason":"COMPLETE","response":{"response_id":"r1","text":"hi","meta":{"billed_units":{"input_tokens":3,"output_tokens":2}}}}` + "\n"

	gin.SetMode(gin.TestMode)
	recorder := &closeNotifyRecorder{ResponseRecorder: httptest.NewRecorder(), closeChan: make(chan bool)}
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v2/chat", nil)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
	info := &relaycommon.RelayInfo{
		IsStream:     true,
		StreamStatus: relaycommon.NewStreamStatus(),
		ChannelMeta:  &relaycommon.ChannelMeta{UpstreamModelName: "command-r"},
	}

	_, apiErr := cohereStreamHandler(c, info, resp)
	require.Nil(t, apiErr)
	require.Contains(t, recorder.Body.String(), "hi",
		"首行带 BOM 时首个 JSON 帧必须照常下发")
}
