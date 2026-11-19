package controller

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// 渠道测试用 SSE 响应体以 BOM 开头时，`bytes.HasPrefix(line, "data:")` 失败，
// 上游在流里回报的错误（如鉴权失败、余额不足）不会被识别，渠道测试被判成功。
func TestDetectErrorFromTestResponseBodyRecognizesBOMPrefixedSSE(t *testing.T) {
	bom := "\xef\xbb\xbf"
	body := bom + "data: {\"error\":{\"message\":\"invalid api key\"}}\n\n"

	err := detectErrorFromTestResponseBody([]byte(body))
	require.Error(t, err)
	require.Contains(t, err.Error(), "invalid api key")
}
