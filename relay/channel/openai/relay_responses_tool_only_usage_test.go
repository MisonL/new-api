package openai

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/stretchr/testify/require"

	"github.com/gin-gonic/gin"
)

// 上游正常完成、但 response.completed 不带 usage，且本 turn 只有工具调用
// （没有正文）时，估算语料里必须包含工具名与参数，否则 usage 全 0，
// 0 额度结算会把预扣全额退回。
func TestOaiResponsesStreamHandlerEstimatesToolOnlyOutputWithoutUsage(t *testing.T) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	body := strings.Join([]string{
		`data: {"type":"response.output_item.added","output_index":0,"item":{"id":"fc_1","type":"function_call","call_id":"call_1","name":"lookup","arguments":""}}`,
		`data: {"type":"response.function_call_arguments.delta","item_id":"fc_1","output_index":0,"delta":"{\"q\":\"status of order 12345\"}"}`,
		`data: {"type":"response.output_item.done","output_index":0,"item":{"id":"fc_1","type":"function_call","call_id":"call_1","name":"lookup","arguments":"{\"q\":\"status of order 12345\"}"}}`,
		`data: {"type":"response.completed","response":{"id":"resp_tool_only","object":"response","output":[{"id":"fc_1","type":"function_call","call_id":"call_1","name":"lookup","arguments":"{\"q\":\"status of order 12345\"}"}]}}`,
		`data: [DONE]`,
		``,
	}, "\n")
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
	info := &relaycommon.RelayInfo{
		StreamStatus: relaycommon.NewStreamStatus(),
		DisablePing:  true,
		ChannelMeta:  &relaycommon.ChannelMeta{UpstreamModelName: "glm-4.5"},
	}
	info.SetEstimatePromptTokens(42)

	usage, apiErr := OaiResponsesStreamHandler(c, info, resp)

	require.Nil(t, apiErr)
	require.NotNil(t, usage)
	require.Greater(t, usage.CompletionTokens, 0,
		"只有工具调用的流在缺 usage 时也必须估算出输出 token")
	require.Equal(t, 42, usage.PromptTokens, "缺 usage 时输入按请求估算补齐")
	require.Equal(t, usage.PromptTokens+usage.CompletionTokens, usage.TotalTokens)
}
