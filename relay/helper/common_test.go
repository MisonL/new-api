package helper

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestShouldTreatAsEventStreamForMislabelledJSON(t *testing.T) {
	resp := &http.Response{
		Header: http.Header{
			"Content-Type": []string{"text/event-stream"},
		},
		Body: io.NopCloser(strings.NewReader(`{"object":"chat.completion"}`)),
	}

	isStream := ShouldTreatAsEventStream(resp, false)
	require.False(t, isStream)

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, `{"object":"chat.completion"}`, string(body))
}

func TestShouldTreatAsEventStreamForActualSSE(t *testing.T) {
	resp := &http.Response{
		Header: http.Header{
			"Content-Type": []string{"text/event-stream"},
		},
		Body: io.NopCloser(strings.NewReader("data: {\"ok\":true}\n\n")),
	}

	isStream := ShouldTreatAsEventStream(resp, false)
	require.True(t, isStream)

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, "data: {\"ok\":true}\n\n", string(body))
}

func TestShouldTreatAsEventStreamKeepsRequestedStream(t *testing.T) {
	resp := &http.Response{
		Header: http.Header{
			"Content-Type": []string{"application/json"},
		},
		Body: io.NopCloser(strings.NewReader(`{"ok":true}`)),
	}

	require.True(t, ShouldTreatAsEventStream(resp, true))
}

// 非流请求的判定必须先看正文前缀、再看头部：上游把 SSE 流标成
// application/json 时，只信头部会让整条流进入 JSON 解析并报错。
func TestShouldTreatAsEventStreamOverridesJSONContentTypeForSSEBody(t *testing.T) {
	resp := &http.Response{
		Header: http.Header{
			"Content-Type": []string{"application/json"},
		},
		Body: io.NopCloser(strings.NewReader("data: {\"ok\":true}\n\n")),
	}

	isStream := ShouldTreatAsEventStream(resp, false)
	require.True(t, isStream)

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, "data: {\"ok\":true}\n\n", string(body), "判定时读取的前缀必须还给调用方")
}

// 无头部或头部缺省时同样以正文前缀为准。
func TestShouldTreatAsEventStreamUsesBodyPrefixWithoutContentType(t *testing.T) {
	sse := &http.Response{
		Header: http.Header{},
		Body:   io.NopCloser(strings.NewReader("\n\nevent: message\n")),
	}
	require.True(t, ShouldTreatAsEventStream(sse, false))

	jsonBody := &http.Response{
		Header: http.Header{},
		Body:   io.NopCloser(strings.NewReader("  {\"object\":\"chat.completion\"}")),
	}
	require.False(t, ShouldTreatAsEventStream(jsonBody, false))
}

// 无法从 512 字节前缀判定（如二进制体）时沿用头部声明，避免把正常
// JSON 之外的响应误当流。
func TestShouldTreatAsEventStreamFallsBackToContentTypeForOpaqueBody(t *testing.T) {
	resp := &http.Response{
		Header: http.Header{
			"Content-Type": []string{"application/json"},
		},
		Body: io.NopCloser(strings.NewReader("\x89PNG\r\n\x1a\n")),
	}
	require.False(t, ShouldTreatAsEventStream(resp, false))

	declared := &http.Response{
		Header: http.Header{
			"Content-Type": []string{"text/event-stream"},
		},
		Body: io.NopCloser(strings.NewReader("\x89PNG\r\n\x1a\n")),
	}
	require.True(t, ShouldTreatAsEventStream(declared, false))
}

// 上游响应体以 UTF-8 BOM 开头时，前缀判定同样必须认出 SSE：BOM 不在
// TrimLeft 的空白字符集里，不剥离会把低于 512 字节的纯 SSE 体误判成非流，
// 整条流进入 JSON 解析并失败。头部声明为 application/json 时尤其依赖正文。
func TestShouldTreatAsEventStreamRecognizesBOMPrefixedSSE(t *testing.T) {
	resp := &http.Response{
		Header: http.Header{
			"Content-Type": []string{"application/json"},
		},
		Body: io.NopCloser(strings.NewReader("\xef\xbb\xbfdata: {\"ok\":true}\n\n")),
	}

	require.True(t, ShouldTreatAsEventStream(resp, false))

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, "\xef\xbb\xbfdata: {\"ok\":true}\n\n", string(body), "判定时读取的前缀必须还给调用方")
}
