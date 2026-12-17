package openai

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/stretchr/testify/require"
)

// 只发过 response.created / response.in_progress 后断流时请求可以换渠道重试。
// 若这两帧已经写进响应，下一次尝试再发一遍，客户端会收到重复的生命周期帧。
// 前导帧必须缓冲到首个内容项下发前再一次性写出；没有内容项就中断时整体丢弃。
func TestResponsesViaChatPreludeFramesWithheldUntilFirstContent(t *testing.T) {
	c, recorder, info := newResponsesViaChatTestContext(t)

	roleChunk := dto.ChatCompletionsStreamResponse{
		Id:    "chatcmpl-buffered",
		Model: "gpt-5",
		Choices: []dto.ChatCompletionsStreamResponseChoice{
			{Index: 0, Delta: dto.ChatCompletionsStreamResponseChoiceDelta{Role: "assistant"}},
		},
	}
	body := marshalStreamChunk(t, roleChunk)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(&responsesViaChatInterruptingBody{payload: []byte(body)}),
	}

	_, apiErr := OaiChatToResponsesStreamHandlerWithOptions(c, info, resp, service.ResponsesChatCompatibilityOptions{})
	require.NotNil(t, apiErr)

	out := recorder.Body.String()
	require.NotContains(t, out, "response.created",
		"可重试的前导帧阶段不得把 response.created 写进响应: %s", out)
	require.NotContains(t, out, "response.in_progress",
		"可重试的前导帧阶段不得把 response.in_progress 写进响应: %s", out)
	require.False(t, recorder.Flushed || c.Writer.Written(),
		"前导帧阶段响应体仍应保持未写入，重试判定依赖这一点")
}

// 对照：正常完成时前导帧照常下发，且顺序是 created -> in_progress -> 内容。
func TestResponsesViaChatPreludeFramesEmittedBeforeContent(t *testing.T) {
	c, recorder, info := newResponsesViaChatTestContext(t)

	contentText := "hello"
	contentChunk := dto.ChatCompletionsStreamResponse{
		Id:    "chatcmpl-order",
		Model: "gpt-5",
		Choices: []dto.ChatCompletionsStreamResponseChoice{
			{Index: 0, Delta: dto.ChatCompletionsStreamResponseChoiceDelta{Content: &contentText}},
		},
	}
	stop := "stop"
	finishChunk := dto.ChatCompletionsStreamResponse{
		Id:    "chatcmpl-order",
		Model: "gpt-5",
		Choices: []dto.ChatCompletionsStreamResponseChoice{
			{Index: 0, Delta: dto.ChatCompletionsStreamResponseChoiceDelta{}, FinishReason: &stop},
		},
	}
	body := strings.Join([]string{
		marshalStreamChunk(t, contentChunk),
		marshalStreamChunk(t, finishChunk),
		"data: [DONE]\n",
	}, "")

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}

	_, apiErr := OaiChatToResponsesStreamHandlerWithOptions(c, info, resp, service.ResponsesChatCompatibilityOptions{})
	require.Nil(t, apiErr, "正常流不应报错")

	out := recorder.Body.String()
	created := strings.Index(out, "event: response.created")
	inProgress := strings.Index(out, "event: response.in_progress")
	delta := strings.Index(out, "event: response.output_text.delta")
	completed := strings.Index(out, "event: response.completed")
	require.NotEqual(t, -1, created, out)
	require.NotEqual(t, -1, inProgress, out)
	require.NotEqual(t, -1, delta, out)
	require.NotEqual(t, -1, completed, out)
	require.Less(t, created, inProgress, "created 必须先于 in_progress: %s", out)
	require.Less(t, inProgress, delta, "in_progress 必须先于首个内容增量: %s", out)
	require.Less(t, delta, completed, "内容增量必须先于终态: %s", out)
	require.False(t, common.GetContextKeyBool(c, constant.ContextKeyResponsesStreamPreludeRetrySafe),
		"内容项下发后必须清掉可重试标记")
}

// 控制器换渠道重试时复用同一个 gin.Context。第一次尝试只发过前导帧就中断，
// 第二次正常完成：客户端最终只能看到一组生命周期帧。
func TestResponsesViaChatRetryAfterPreludeDoesNotDuplicateLifecycleFrames(t *testing.T) {
	c, recorder, info := newResponsesViaChatTestContext(t)

	roleChunk := dto.ChatCompletionsStreamResponse{
		Id:    "chatcmpl-retry",
		Model: "gpt-5",
		Choices: []dto.ChatCompletionsStreamResponseChoice{
			{Index: 0, Delta: dto.ChatCompletionsStreamResponseChoiceDelta{Role: "assistant"}},
		},
	}
	roleBody := marshalStreamChunk(t, roleChunk)
	firstResp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(&responsesViaChatInterruptingBody{payload: []byte(roleBody)}),
	}
	_, firstErr := OaiChatToResponsesStreamHandlerWithOptions(c, info, firstResp, service.ResponsesChatCompatibilityOptions{})
	require.NotNil(t, firstErr, "第一次尝试必须以上游中断结束")
	require.Empty(t, recorder.Body.String(), "可重试的第一次尝试不得写出任何事件")

	// 控制器每次尝试都会重建 StreamStatus。
	info.StreamStatus = relaycommon.NewStreamStatus()

	contentText := "recovered"
	contentChunk := dto.ChatCompletionsStreamResponse{
		Id:    "chatcmpl-retry",
		Model: "gpt-5",
		Choices: []dto.ChatCompletionsStreamResponseChoice{
			{Index: 0, Delta: dto.ChatCompletionsStreamResponseChoiceDelta{Content: &contentText}},
		},
	}
	stop := "stop"
	finishChunk := dto.ChatCompletionsStreamResponse{
		Id:    "chatcmpl-retry",
		Model: "gpt-5",
		Choices: []dto.ChatCompletionsStreamResponseChoice{
			{Index: 0, Delta: dto.ChatCompletionsStreamResponseChoiceDelta{}, FinishReason: &stop},
		},
	}
	secondBody := strings.Join([]string{
		marshalStreamChunk(t, contentChunk),
		marshalStreamChunk(t, finishChunk),
		"data: [DONE]\n",
	}, "")
	secondResp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(secondBody)),
	}
	_, secondErr := OaiChatToResponsesStreamHandlerWithOptions(c, info, secondResp, service.ResponsesChatCompatibilityOptions{})
	require.Nil(t, secondErr)

	out := recorder.Body.String()
	require.Equal(t, 1, strings.Count(out, "event: response.created"),
		"重试后客户端只能看到一次 response.created: %s", out)
	require.Equal(t, 1, strings.Count(out, "event: response.in_progress"),
		"重试后客户端只能看到一次 response.in_progress: %s", out)
	require.Equal(t, 1, strings.Count(out, "event: response.completed"), out)
	require.Contains(t, out, "recovered")
}
