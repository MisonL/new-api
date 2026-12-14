package ollama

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

// 共享扫描器按行剥离 UTF-8 BOM，但本渠道自建 bufio.Scanner。Ollama 是逐行
// JSON，首行带 BOM 时 common.Unmarshal 失败，整个流被判成 502。BOM 只可能
// 出现在流开头。
func TestOllamaStreamStripsLeadingBOM(t *testing.T) {
	bom := "\xef\xbb\xbf"
	body := bom + `{"model":"qwen3","message":{"role":"assistant","content":"hi"},"done":false}` + "\n" +
		`{"model":"qwen3","message":{"role":"assistant","content":""},"done":true,"done_reason":"stop","prompt_eval_count":3,"eval_count":2}` + "\n"

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(body)),
	}
	info := &relaycommon.RelayInfo{
		IsStream:     true,
		StreamStatus: relaycommon.NewStreamStatus(),
		ChannelMeta:  &relaycommon.ChannelMeta{UpstreamModelName: "qwen3"},
	}

	_, apiErr := ollamaStreamHandler(c, info, resp)
	require.Nil(t, apiErr, "首行带 BOM 时不得把整个流判成解析失败")
	require.Contains(t, recorder.Body.String(), "hi",
		"首行带 BOM 时首个 JSON 帧必须照常下发")
}
