package common

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestJSONNULSanitizingReader(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{name: "raw nul", body: "a\x00b", want: "a�b"},
		{name: "escaped nul", body: `a\u0000b`, want: `a\ufffdb`},
		{name: "literal escaped slash", body: `a\\u0000b`, want: `a\\u0000b`},
		{name: "active escape after literal slash", body: `a\\\u0000b`, want: `a\\\ufffdb`},
		{name: "other escape", body: `a\u000Ab`, want: `a\u000Ab`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reader := newJSONNULSanitizingReader(bytes.NewReader([]byte(tt.body)))
			got, err := io.ReadAll(reader)
			require.NoError(t, err)
			require.Equal(t, tt.want, string(got))
		})
	}
}

func TestJSONNULSanitizingReaderHandlesChunkBoundaries(t *testing.T) {
	reader := newJSONNULSanitizingReader(&oneByteReader{data: []byte("a\\\\\\u0000b\x00c")})
	got, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.Equal(t, "a\\\\\\ufffdb�c", string(got))
}

// 偶数反斜杠后紧跟活动转义，逐字节分块时反斜杠奇偶判定与跨块状态不能错位。
func TestJSONNULSanitizingReaderHandlesChunkBoundariesForEvenBackslashes(t *testing.T) {
	reader := newJSONNULSanitizingReader(&oneByteReader{data: []byte(`a\\\\u\u0000b`)})
	got, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.Equal(t, `a\\\\u\ufffdb`, string(got))
}

func TestUnmarshalBodyReusableSanitizesJSONNUL(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewReader([]byte(`{"model":"m","messages":[{"role":"user","content":"a\u0000b"}]}`)))
	request.Header.Set("Content-Type", "application/json")
	context, _ := gin.CreateTestContext(recorder)
	context.Request = request

	var payload struct {
		Messages []struct {
			Content string `json:"content"`
		} `json:"messages"`
	}
	require.NoError(t, SanitizeJSONRequestBody(context))
	require.NoError(t, UnmarshalBodyReusable(context, &payload))
	require.Equal(t, "a�b", payload.Messages[0].Content)
	storage, err := GetBodyStorage(context)
	require.NoError(t, err)
	body, err := storage.Bytes()
	require.NoError(t, err)
	require.NotContains(t, string(body), `\u0000`)
	require.Contains(t, string(body), `\ufffd`)
}

func TestSanitizeJSONRequestBodyReplacesNULWithoutTouchingLiteral(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewReader([]byte("{\"content\":\"a\\\\u0000 b\\u0000 c\x00\"}")))
	request.Header.Set("Content-Type", "application/json")
	context, _ := gin.CreateTestContext(recorder)
	context.Request = request

	require.NoError(t, SanitizeJSONRequestBody(context))
	storage, err := GetBodyStorage(context)
	require.NoError(t, err)
	body, err := storage.Bytes()
	require.NoError(t, err)
	require.Equal(t, "{\"content\":\"a\\\\u0000 b\\ufffd c�\"}", string(body))
	require.True(t, JSONRequestBodyWasSanitized(context))
}

// 偶数个反斜杠后的 u 是普通字符：不能当成 \u 转义起点，更不能把非十六进制字符复制两遍。
func TestJSONNULSanitizingReaderKeepsLiteralUnicodeText(t *testing.T) {
	reader := newJSONNULSanitizingReader(bytes.NewReader([]byte(`a\\uxb c`)))
	got, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.Equal(t, `a\\uxb c`, string(got))
}

// 预扫描与清洗器曾各写一套反斜杠状态机：预扫描遇到 u 后 ReadFull 四个字节，
// 把后面的活动 \u0000 吞掉，误判无 NUL。这里 4 个反斜杠（字面量 \\u）后紧跟活动 \u0000。
func TestSanitizeJSONRequestBodyEvenBackslashesBeforeActiveEscape(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewReader([]byte(`{"content":"a\\\\u\u0000b"}`)))
	request.Header.Set("Content-Type", "application/json")
	context, _ := gin.CreateTestContext(recorder)
	context.Request = request

	require.NoError(t, SanitizeJSONRequestBody(context))
	storage, err := GetBodyStorage(context)
	require.NoError(t, err)
	body, err := storage.Bytes()
	require.NoError(t, err)
	require.Equal(t, `{"content":"a\\\\u\ufffdb"}`, string(body))
	require.True(t, JSONRequestBodyWasSanitized(context))
}

// \u 探针窗口里的 raw NUL 不能被预扫描吞掉：预扫描要判有 NUL，清洗器要把它换掉且只输出一次。
func TestSanitizeJSONRequestBodyRawNULInsideEscapeProbe(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewReader([]byte("{\"x\":\"a\\u\x00000b\"}")))
	request.Header.Set("Content-Type", "application/json")
	context, _ := gin.CreateTestContext(recorder)
	context.Request = request

	require.NoError(t, SanitizeJSONRequestBody(context))
	storage, err := GetBodyStorage(context)
	require.NoError(t, err)
	body, err := storage.Bytes()
	require.NoError(t, err)
	require.Equal(t, "{\"x\":\"a\\u�000b\"}", string(body))
	require.NotContains(t, string(body), "\x00")
	require.True(t, JSONRequestBodyWasSanitized(context))
}

// raw NUL 换成 3 字节 U+FFFD 会让 body 变长；原 body 恰好等于入口上限时，
// 清洗后的 storage 不能用旧上限（旧实现直接 413）。
func TestSanitizeJSONRequestBodyAllowsGrowthAtExactBodyLimit(t *testing.T) {
	previousMax := constant.MaxRequestBodyMB
	constant.MaxRequestBodyMB = 1
	t.Cleanup(func() { constant.MaxRequestBodyMB = previousMax })

	limit := defaultRequestBodyMaxBytes()
	prefix := `{"content":"`
	suffix := `"}`
	fill := int(limit) - len(prefix) - len(suffix) - 1
	body := prefix + strings.Repeat("a", fill) + "\x00" + suffix
	require.Equal(t, int(limit), len(body))

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewReader([]byte(body)))
	request.Header.Set("Content-Type", "application/json")
	context, _ := gin.CreateTestContext(recorder)
	context.Request = request

	require.NoError(t, SanitizeJSONRequestBody(context))
	storage, err := GetBodyStorage(context)
	require.NoError(t, err)
	require.Equal(t, limit+2, storage.Size())
	require.True(t, JSONRequestBodyWasSanitized(context))
}

type oneByteReader struct {
	data  []byte
	index int
}

func (r *oneByteReader) Read(target []byte) (int, error) {
	if r.index >= len(r.data) {
		return 0, io.EOF
	}
	target[0] = r.data[r.index]
	r.index++
	return 1, nil
}
