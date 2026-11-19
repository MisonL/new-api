package openai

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

// runImagesUsageHandler 用给定的 usage JSON 走真实的 OpenaiHandlerWithUsage
// （/images/generations、/images/edits 的响应处理），返回解析出的 usage。
func runImagesUsageHandler(t *testing.T, usageJSON string) int {
	t.Helper()
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil)

	body := `{"data":[],"usage":` + usageJSON + `}`
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{}}

	usage, apiErr := OpenaiHandlerWithUsage(c, info, resp)
	require.Nil(t, apiErr)
	require.NotNil(t, usage)
	return usage.PromptTokens
}

// input_tokens 与 prompt_tokens 是同量 token 的两种拼写（OpenAI 图像接口用前者，
// chat 接口用后者），不能相加。旧实现无条件 `PromptTokens += InputTokens`，
// 上游同时回报两种拼写时代理层会把输入 token 计成两倍。
func TestOpenaiHandlerWithUsageDoesNotDoubleCountAlternateSpellings(t *testing.T) {
	prompt := runImagesUsageHandler(t, `{
		"prompt_tokens": 100,
		"completion_tokens": 50,
		"total_tokens": 150,
		"input_tokens": 100,
		"output_tokens": 50,
		"input_tokens_details": {"text_tokens": 100}
	}`)
	require.Equal(t, 100, prompt,
		"两种拼写描述同一份用量，必须按其中之一计价而不是相加")
}

// 只带 Responses 拼写时必须仍能取到输入 token（gpt-image-1 的原始形态）。
func TestOpenaiHandlerWithUsageAcceptsInputTokensSpelling(t *testing.T) {
	prompt := runImagesUsageHandler(t, `{
		"input_tokens": 100,
		"output_tokens": 50,
		"total_tokens": 150
	}`)
	require.Equal(t, 100, prompt)
}
