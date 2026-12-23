package openai

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 块级 <thinking> 标记：部分 DeepSeek 兼容聚合渠道把整段思考写进 content
// 并包在这对标签里，而不是返回 reasoning_content。OpenAI 协议客户端（dsh /
// dsh-tui 等）此前完全没有接提取，原文会直接显示在界面上。
const (
	testBlockOpen  = "\x3cthinking\x3e"
	testBlockClose = "\x3c/thinking\x3e"
)

func newOpenAIThinkTagStreamInfo() *relaycommon.RelayInfo {
	info := newErrorFrameRelayInfo()
	info.ChannelSetting = dto.ChannelSettings{}
	return info
}

// OaiStreamHandler 的 OpenAI 协议路径：首帧和中间帧走 HandleStreamFormat，
// 末帧在流结束前单独处理。两段都必须把 <thinking> 里的内容搬到
// reasoning_content，并且不能把原始标记留给客户端。
func TestOaiStreamHandlerExtractsBlockThinkingForOpenAIClient(t *testing.T) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	body := buildErrorFrameStream(
		`{"id":"c","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{"role":"assistant"}}]}`,
		`{"id":"c","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{"content":"`+testBlockOpen+`rea"}}]}`,
		`{"id":"c","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{"content":"soning`+testBlockClose+`answer"}}]}`,
		`{"id":"c","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
	)
	info := newOpenAIThinkTagStreamInfo()

	_, apiErr := OaiStreamHandler(c, info, newErrorFrameResponse(body))
	require.Nil(t, apiErr)

	var content, reasoning strings.Builder
	for _, payload := range sseDataPayloads(t, recorder.Body.String()) {
		if payload == "[DONE]" {
			continue
		}
		var chunk dto.ChatCompletionsStreamResponse
		require.NoError(t, common.UnmarshalJsonStr(payload, &chunk))
		for _, choice := range chunk.Choices {
			content.WriteString(choice.Delta.GetContentString())
			reasoning.WriteString(choice.Delta.GetReasoningContent())
		}
	}
	require.Equal(t, "answer", content.String())
	require.Equal(t, "reasoning", reasoning.String())
	require.NotContains(t, recorder.Body.String(), testBlockOpen,
		"the raw block marker must not reach an OpenAI-format client")
	require.NotContains(t, recorder.Body.String(), testBlockClose)
}

// 流在未闭合的 <thinking> 里结束时，末帧的 flush 必须把原始字节归还给
// 客户端，而不是因为按标签吞掉而丢字。
func TestOaiStreamHandlerFlushesUnterminatedBlockThinkingForOpenAIClient(t *testing.T) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	body := buildErrorFrameStream(
		`{"id":"c","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{"content":"`+testBlockOpen+`held"}}]}`,
		`{"id":"c","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{},"finish_reason":"length"}]}`,
	)
	info := newOpenAIThinkTagStreamInfo()

	_, apiErr := OaiStreamHandler(c, info, newErrorFrameResponse(body))
	require.Nil(t, apiErr)

	var content strings.Builder
	flushedOnTerminalFrame := false
	for _, payload := range sseDataPayloads(t, recorder.Body.String()) {
		if payload == "[DONE]" {
			continue
		}
		var chunk dto.ChatCompletionsStreamResponse
		require.NoError(t, common.UnmarshalJsonStr(payload, &chunk))
		for _, choice := range chunk.Choices {
			delta := choice.Delta.GetContentString()
			content.WriteString(delta)
			if strings.Contains(delta, testBlockOpen+"held") &&
				choice.FinishReason != nil && *choice.FinishReason == "length" {
				flushedOnTerminalFrame = true
			}
		}
	}
	require.Equal(t, testBlockOpen+"held", content.String(),
		"unterminated block bytes must be released as visible text, not dropped")
	require.True(t, flushedOnTerminalFrame,
		"the withheld bytes must be released by the terminal-frame flush, not passed through on the first frame")
}

// thinking_to_content 是运维显式要求把推理写成带标签正文的开关：即使客户端
// 走 OpenAI 协议，也不能被提取抵消。
func TestOaiStreamHandlerKeepsBlockThinkingForThinkingToContentChannel(t *testing.T) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	body := buildErrorFrameStream(
		`{"id":"c","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{"content":"`+testBlockOpen+`reasoning`+testBlockClose+`answer"}}]}`,
		`{"id":"c","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
	)
	info := newOpenAIThinkTagStreamInfo()
	info.ChannelSetting = dto.ChannelSettings{ThinkingToContent: true}

	_, apiErr := OaiStreamHandler(c, info, newErrorFrameResponse(body))
	require.Nil(t, apiErr)

	var content strings.Builder
	for _, payload := range sseDataPayloads(t, recorder.Body.String()) {
		if payload == "[DONE]" {
			continue
		}
		var chunk dto.ChatCompletionsStreamResponse
		require.NoError(t, common.UnmarshalJsonStr(payload, &chunk))
		for _, choice := range chunk.Choices {
			content.WriteString(choice.Delta.GetContentString())
			require.Empty(t, choice.Delta.GetReasoningContent())
		}
	}
	require.Equal(t, testBlockOpen+"reasoning"+testBlockClose+"answer", content.String())
}

func callNonStreamOpenAIHandler(t *testing.T, body string, setting dto.ChannelSettings) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	info := &relaycommon.RelayInfo{
		RelayFormat: types.RelayFormatOpenAI,
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "m",
			ChannelSetting:    setting,
		},
	}
	info.SetEstimatePromptTokens(11)
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
	_, apiErr := OpenaiHandler(c, info, resp)
	require.Nil(t, apiErr)
	return recorder
}

// 非流式 OpenAI 协议客户端同样要拿掉 content 里的 <thinking>：响应体原本是
// 原样透传的，不重新序列化的话提取结果不会出现在发给客户端的正文里。
func TestOpenaiHandlerExtractsBlockThinkingForOpenAIClient(t *testing.T) {
	body := `{"id":"c","object":"chat.completion","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"` +
		testBlockOpen + `reasoning` + testBlockClose + `answer"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`
	recorder := callNonStreamOpenAIHandler(t, body, dto.ChannelSettings{})

	var resp dto.OpenAITextResponse
	require.NoError(t, common.UnmarshalJsonStr(recorder.Body.String(), &resp))
	require.Len(t, resp.Choices, 1)
	require.Equal(t, "answer", resp.Choices[0].Message.StringContent())
	require.Equal(t, "reasoning", resp.Choices[0].Message.GetReasoningContent())
	require.NotContains(t, recorder.Body.String(), testBlockOpen)
}

func TestOpenaiHandlerKeepsBlockThinkingForThinkingToContentChannel(t *testing.T) {
	body := `{"id":"c","object":"chat.completion","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"` +
		testBlockOpen + `reasoning` + testBlockClose + `answer"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`
	recorder := callNonStreamOpenAIHandler(t, body, dto.ChannelSettings{ThinkingToContent: true})

	var resp dto.OpenAITextResponse
	require.NoError(t, common.UnmarshalJsonStr(recorder.Body.String(), &resp))
	require.Equal(t, testBlockOpen+"reasoning"+testBlockClose+"answer", resp.Choices[0].Message.StringContent())
}
