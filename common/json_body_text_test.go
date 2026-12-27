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

func TestSanitizeJSONRequestBodyThenUnmarshalBodyReplacesNUL(t *testing.T) {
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

// 预扫描（sink 为 nil）不得保留任何输出字节：它在每个 JSON 中继请求上都会跑，
// 旧实现把整份 body 追加进 s.out 且永不清空，等于每请求多付一份 body 大小的堆。
func TestJSONNULDetectModeKeepsNoOutput(t *testing.T) {
	body := strings.Repeat("a", 4*jsonNULChunkBytes) + "\x00" + `\u0000` + `\\u0000`
	scanner := newJSONNULScanner(nil)
	require.NoError(t, scanner.feed([]byte(body)))
	require.NoError(t, scanner.finish())

	require.Zero(t, len(scanner.out), "检测模式不应累积输出")
	require.True(t, scanner.changed)
	require.Equal(t, int64(1), scanner.rawNULCount)
}

// 快速跳段（IndexAny）与逐字节状态机必须给出同一结果，包括触发字节正好位于
// 32K 读块边界、反斜杠串跨块、以及未闭合转义在 EOF 收尾的情况。
func TestJSONNULScannerFastPathMatchesByteWiseFeed(t *testing.T) {
	fragments := []string{"a", "\\\\", "\\", "u0000", "u1234", "ux", "\x00", "b"}
	checked := 0
	for _, first := range fragments {
		for _, second := range fragments {
			for _, third := range fragments {
				for _, fourth := range fragments {
					body := first + second + third + fourth
					whole := &bytes.Buffer{}
					wholeScanner := newJSONNULScanner(whole)
					require.NoError(t, wholeScanner.feed([]byte(body)))
					require.NoError(t, wholeScanner.finish())

					stepwise := &bytes.Buffer{}
					stepScanner := newJSONNULScanner(stepwise)
					for index := range len(body) {
						require.NoError(t, stepScanner.feed([]byte{body[index]}))
					}
					require.NoError(t, stepScanner.finish())

					require.Equal(t, stepwise.String(), whole.String(), "输入 %q 的快速跳段与逐字节结果不同", body)
					require.Equal(t, stepScanner.changed, wholeScanner.changed, "输入 %q 的检测结论不一致", body)
					require.Equal(t, stepScanner.rawNULCount, wholeScanner.rawNULCount, "输入 %q 的 raw NUL 计数不一致", body)
					checked++
				}
			}
		}
	}
	require.Equal(t, len(fragments)*len(fragments)*len(fragments)*len(fragments), checked)
}

// finish 收尾时未闭合的反斜杠串与 \u 前缀按字面量吐出，不吞字节。
func TestJSONNULScannerFinishKeepsUnclosedEscapePrefix(t *testing.T) {
	tests := []string{
		`a\`,
		`a\u`,
		`a\u00`,
		`a\u000`,
		`a\\u12`,
	}
	for _, body := range tests {
		got, err := io.ReadAll(newJSONNULSanitizingReader(bytes.NewReader([]byte(body))))
		require.NoError(t, err, body)
		require.Equal(t, body, string(got), "输入 %q 在 EOF 处被吞字节", body)
	}
}

// 活动转义长度不变，但原 body 可能已经比 defaultRequestBodyMaxBytes 大（compaction
// 等入口用更宽限额）。清洗不得把本来已通过限额的请求变成 413。
func TestSanitizeJSONRequestBodyAllowsActiveEscapeAboveDefaultMax(t *testing.T) {
	previousMax := constant.MaxRequestBodyMB
	constant.MaxRequestBodyMB = 1
	t.Cleanup(func() { constant.MaxRequestBodyMB = previousMax })

	limit := defaultRequestBodyMaxBytes()
	body := `{"content":"` + strings.Repeat("a", int(limit)-len(`{"content":"`)-len(`"}`)) + `\u0000` + `"}`
	require.Greater(t, int64(len(body)), limit)

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	context, _ := gin.CreateTestContext(recorder)
	context.Request = request
	storage, err := CreateBodyStorage([]byte(body))
	require.NoError(t, err)
	t.Cleanup(func() { _ = storage.Close() })
	context.Set(KeyBodyStorage, storage)

	require.NoError(t, SanitizeJSONRequestBody(context))
	updated, err := GetBodyStorage(context)
	require.NoError(t, err)
	require.Equal(t, int64(len(body)), updated.Size())
	require.True(t, JSONRequestBodyWasSanitized(context))
}
