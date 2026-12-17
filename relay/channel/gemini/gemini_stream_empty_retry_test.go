package gemini

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// Gemini 上游同样会在首个内容帧之前断流（GOAWAY / EOF）。旧行为是直接
// return usage, nil，客户端拿到空回复还按成功结算；这里要求与 OpenAI/Claude
// 一致：尚未提交内容时返回可重试错误。

func newGeminiStreamContext(t *testing.T) *gin.Context {
	t.Helper()
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-pro:streamGenerateContent", nil)
	return c
}

func geminiStreamInfo() *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		IsStream:    true,
		RelayFormat: types.RelayFormatOpenAI,
		ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gemini-pro"},
	}
}

func geminiFrameBody(t *testing.T, chunk dto.GeminiChatResponse) string {
	t.Helper()
	data, err := common.Marshal(chunk)
	require.NoError(t, err)
	return "data: " + string(data) + "\n\n"
}

func TestGeminiStreamInterruptedBeforeContentIsRetryable(t *testing.T) {
	c := newGeminiStreamContext(t)
	info := geminiStreamInfo()

	// 只有 usageMetadata、没有候选内容的分片：客户端什么都没收到。
	body := geminiFrameBody(t, dto.GeminiChatResponse{
		UsageMetadata: dto.GeminiUsageMetadata{PromptTokenCount: 120000},
	})
	resp := &http.Response{Body: io.NopCloser(bytes.NewReader([]byte(body)))}

	usage, apiErr := geminiStreamHandler(c, info, resp, func(_ string, _ *dto.GeminiChatResponse) bool {
		return true
	})

	require.Nil(t, usage)
	require.NotNil(t, apiErr, "只收到元数据分片就断流时必须报错，而不是返回空回复")
	require.Equal(t, types.ErrorCodeUpstreamTransportInterrupted, apiErr.GetErrorCode())
}

func TestGeminiStreamInterruptedAfterContentIsNotRetryable(t *testing.T) {
	c := newGeminiStreamContext(t)
	info := geminiStreamInfo()

	body := geminiFrameBody(t, dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{{
			Content: dto.GeminiChatContent{
				Role:  "model",
				Parts: []dto.GeminiPart{{Text: "hi"}},
			},
		}},
	})
	resp := &http.Response{Body: io.NopCloser(bytes.NewReader([]byte(body)))}

	_, apiErr := geminiStreamHandler(c, info, resp, func(_ string, _ *dto.GeminiChatResponse) bool {
		return true
	})

	require.NotNil(t, apiErr, "内容已下发后断流不能按成功返回")
	require.Equal(t, types.ErrorCodeUpstreamTransportInterrupted, apiErr.GetErrorCode())
	require.True(t, types.IsSkipRetryError(apiErr), "内容已下发后断流不能重放")
	require.False(t, common.GetContextKeyBool(c, constant.ContextKeyResponsesStreamPreludeRetrySafe),
		"内容帧到达后必须清掉 prelude 重试标记")
}

func TestGeminiStreamHealthyWithFinishReasonSucceeds(t *testing.T) {
	c := newGeminiStreamContext(t)
	info := geminiStreamInfo()

	finishReason := "STOP"
	body := geminiFrameBody(t, dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{{
			Content: dto.GeminiChatContent{
				Role:  "model",
				Parts: []dto.GeminiPart{{Text: "hi"}},
			},
			FinishReason: &finishReason,
		}},
	})
	resp := &http.Response{Body: io.NopCloser(bytes.NewReader([]byte(body)))}

	_, apiErr := geminiStreamHandler(c, info, resp, func(_ string, _ *dto.GeminiChatResponse) bool {
		return true
	})

	require.Nil(t, apiErr)
}

// 流式请求被内容审核拒绝时，Gemini 以 promptFeedback.blockReason 表达，
// 随后断流。这是确定性拒绝而不是传输中断：必须报 PromptBlocked/400、禁止
// 重试，不能变成 502 upstream_transport_interrupted 换渠道重放。
func TestGeminiStreamBlockedPromptIsPromptBlockedNotInterrupted(t *testing.T) {
	c := newGeminiStreamContext(t)
	info := geminiStreamInfo()

	blockReason := "SAFETY"
	body := geminiFrameBody(t, dto.GeminiChatResponse{
		PromptFeedback: &dto.GeminiChatPromptFeedback{BlockReason: &blockReason},
	})
	resp := &http.Response{Body: io.NopCloser(bytes.NewReader([]byte(body)))}

	_, apiErr := geminiStreamHandler(c, info, resp, func(_ string, _ *dto.GeminiChatResponse) bool {
		return true
	})

	require.NotNil(t, apiErr)
	require.Equal(t, types.ErrorCodePromptBlocked, apiErr.GetErrorCode())
	require.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
	require.Equal(t, "gemini_block_reason=SAFETY",
		common.GetContextKeyString(c, constant.ContextKeyAdminRejectReason))
}
