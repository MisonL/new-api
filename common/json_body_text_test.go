package common

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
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

// 快速跳段（IndexAny）只是省掉逐字节 emit，不得改变输出。参照实现直接调用
// push（不经 feed 的跳段分支），另加一路 1 字节 feed 钉住跨块状态；语料含
// 32K 读块边界上的转义串、块尾反斜杠与 EOF 未闭合转义。
func TestJSONNULScannerFastPathMatchesPushReference(t *testing.T) {
	fragments := []string{"a", `\\`, `\`, "u0000", "u1234", "ux", "\x00", "b"}
	bodies := make([]string, 0, 600)
	for _, first := range fragments {
		for _, second := range fragments {
			for _, third := range fragments {
				for _, fourth := range fragments {
					bodies = append(bodies, first+second+third+fourth)
				}
			}
		}
	}
	for _, offset := range []int{jsonNULChunkBytes - 6, jsonNULChunkBytes - 3, jsonNULChunkBytes - 2, jsonNULChunkBytes - 1, jsonNULChunkBytes, jsonNULChunkBytes + 1} {
		pad := strings.Repeat("a", offset)
		bodies = append(bodies,
			pad+"\\u0000tail",
			pad+"\x00tail",
			pad+"\\\\\\",
			pad+"\\u00",
			pad+"x\\u0000y",
		)
	}

	for _, body := range bodies {
		fast := &bytes.Buffer{}
		fastScanner := newJSONNULScanner(fast)
		require.NoError(t, fastScanner.feed([]byte(body)))
		require.NoError(t, fastScanner.finish())

		reference := &bytes.Buffer{}
		referenceScanner := newJSONNULScanner(reference)
		for index := range len(body) {
			referenceScanner.push(body[index])
		}
		require.NoError(t, referenceScanner.finish())

		chunked := &bytes.Buffer{}
		chunkedScanner := newJSONNULScanner(chunked)
		for index := range len(body) {
			require.NoError(t, chunkedScanner.feed([]byte{body[index]}))
		}
		require.NoError(t, chunkedScanner.finish())

		require.Equal(t, reference.String(), fast.String(), "输入 %.40q 的快速跳段与 push 参照不同", body)
		require.Equal(t, reference.String(), chunked.String(), "输入 %.40q 的跨块结果与参照不同", body)
		require.Equal(t, referenceScanner.changed, fastScanner.changed, "输入 %.40q 的检测结论不一致", body)
		require.Equal(t, referenceScanner.rawNULCount, fastScanner.rawNULCount, "输入 %.40q 的 raw NUL 计数不一致", body)
	}
}

// CJK、emoji 与普通 JSON 转义必须原样通过：清洗只针对 NUL，不碰其它字符。
func TestSanitizeJSONRequestBodyKeepsUnicodeAndOrdinaryEscapes(t *testing.T) {
	body := `{"content":"中文与 emoji  😀🙂","note":"line\nbreak\ttab \"quoted\" back\\slash \u4e2d\u6587","n":1.5,"arr":[true,null],"nested":{"deep":{"list":[1,2,3]}}}`
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	context, _ := gin.CreateTestContext(recorder)
	context.Request = request

	require.NoError(t, SanitizeJSONRequestBody(context))
	require.False(t, JSONRequestBodyWasSanitized(context), "无 NUL 的 body 不应被判定为已清洗")
	storage, err := GetBodyStorage(context)
	require.NoError(t, err)
	content, err := storage.Bytes()
	require.NoError(t, err)
	require.Equal(t, body, string(content), "非 NUL 文本被改写了")
}

// fakeDiskBodyStorage 模拟「入口已把 body 落盘」的 storage（IsDisk 为真）。
type fakeDiskBodyStorage struct {
	reader *bytes.Reader
}

func (f *fakeDiskBodyStorage) Read(p []byte) (int, error) { return f.reader.Read(p) }
func (f *fakeDiskBodyStorage) Seek(offset int64, whence int) (int64, error) {
	return f.reader.Seek(offset, whence)
}
func (f *fakeDiskBodyStorage) Close() error { return nil }
func (f *fakeDiskBodyStorage) IsDisk() bool { return true }
func (f *fakeDiskBodyStorage) Size() int64  { return int64(f.reader.Size()) }
func (f *fakeDiskBodyStorage) Bytes() ([]byte, error) {
	if _, err := f.reader.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	return io.ReadAll(f.reader)
}

func newFakeDiskBodyContext(t *testing.T, body string) *gin.Context {
	t.Helper()
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/responses/compact", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	context, _ := gin.CreateTestContext(recorder)
	context.Request = request
	context.Set(KeyBodyStorage, &fakeDiskBodyStorage{reader: bytes.NewReader([]byte(body))})
	return context
}

// 落盘 body 只含活动转义时同样必须清洗：这种 body 虽然是合法 JSON，但解码后是
// U+0000，上游（Anthropic / TokenRouter）会拒「Prompt text cannot contain a NUL」。
// 清洗走落盘流式重写，介质不变（活动转义替换是等长的）。
func TestSanitizeJSONRequestBodyRewritesDiskBodyWithLegalEscape(t *testing.T) {
	previousConfig := GetDiskCacheConfig()
	SetDiskCacheConfig(DiskCacheConfig{Enabled: true, ThresholdMB: 1, MaxSizeMB: 64, Path: t.TempDir()})
	ResetDiskCacheUsage()
	t.Cleanup(func() {
		SetDiskCacheConfig(previousConfig)
		SyncDiskCacheStats()
	})

	body := `{"model":"m","input":"ok ` + "\\u0000" + ` tail"}`
	storage, err := CreateRequiredDiskBodyStorageFromReader(strings.NewReader(body), RequiredDiskBodyStorageOptions{
		MaxBytes:      1 << 20,
		MaxDiskBytes:  8 << 20,
		ExpectedBytes: int64(len(body)),
	})
	require.NoError(t, err)
	require.True(t, storage.IsDisk())
	originalPath := storage.(*diskStorage).filePath

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	context, _ := gin.CreateTestContext(recorder)
	context.Request = request
	context.Set(KeyBodyStorage, storage)

	require.NoError(t, SanitizeJSONRequestBody(context))
	updated, err := GetBodyStorage(context)
	require.NoError(t, err)
	t.Cleanup(func() { _ = updated.Close() })
	require.True(t, updated.IsDisk(), "落盘 body 清洗后必须仍是落盘 storage")
	require.NotEqual(t, originalPath, updated.(*diskStorage).filePath)
	content, err := updated.Bytes()
	require.NoError(t, err)
	require.NotContains(t, string(content), "\\u0000", "活动转义必须被替换")
	require.Contains(t, string(content), "\\ufffd")
	require.Equal(t, int64(len(body)), updated.Size(), "活动转义替换是等长改写")
	require.True(t, JSONRequestBodyWasSanitized(context))
	var decoded map[string]any
	require.NoError(t, Unmarshal(content, &decoded))
	require.Equal(t, "ok "+string(rune(0xFFFD))+" tail", decoded["input"],
		"解码后的文本必须是 U+FFFD，不能仍是 U+0000")
	_, statErr := os.Stat(originalPath)
	require.True(t, os.IsNotExist(statErr))

	require.NoError(t, SanitizeJSONRequestBody(context))
	require.True(t, JSONRequestBodyWasSanitized(context))
}

// 落盘 body 含 raw NUL 时必须清洗，且保持落盘介质：换成内存 storage 会把整份
// 大 body（ingress 上限 768MB）拉回内存。
func TestSanitizeJSONRequestBodyRewritesDiskBodyWithRawNUL(t *testing.T) {
	previousConfig := GetDiskCacheConfig()
	SetDiskCacheConfig(DiskCacheConfig{Enabled: true, ThresholdMB: 1, MaxSizeMB: 64, Path: t.TempDir()})
	ResetDiskCacheUsage()
	t.Cleanup(func() {
		SetDiskCacheConfig(previousConfig)
		SyncDiskCacheStats()
	})

	body := `{"model":"m","input":"ok ` + "\x00 tail" + `"}`
	context := newFakeDiskBodyContext(t, body)

	require.NoError(t, SanitizeJSONRequestBody(context))
	storage, err := GetBodyStorage(context)
	t.Cleanup(func() { _ = storage.Close() })
	require.NoError(t, err)
	require.True(t, storage.IsDisk(), "落盘 body 清洗后必须仍是落盘 storage")
	content, err := storage.Bytes()
	require.NoError(t, err)
	require.NotContains(t, string(content), "\x00")
	require.True(t, JSONRequestBodyWasSanitized(context))
	var decoded map[string]any
	require.NoError(t, Unmarshal(content, &decoded))
	require.Equal(t, "ok "+string(rune(0xFFFD))+" tail", decoded["input"])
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

// flakyRewriteStorage 在预扫描阶段读成功、在重写阶段读失败，用来模拟已缓存 body
// 在清洗时存储不可用（服务端故障，不是客户端错误）。failErr 为 nil 时返回普通
// I/O 错误；disk 为真时走落盘重写分支。
type flakyRewriteStorage struct {
	reader    *bytes.Reader
	readCalls int
	failAt    int
	failErr   error
	disk      bool
}

func (f *flakyRewriteStorage) Read(p []byte) (int, error) {
	f.readCalls++
	if f.readCalls >= f.failAt {
		if f.failErr != nil {
			return 0, f.failErr
		}
		return 0, errors.New("read body cache file: input/output error")
	}
	return f.reader.Read(p)
}

// Seek 不重置读计数：预扫描与重写共用同一个 storage，前者的读也要算进去。
func (f *flakyRewriteStorage) Seek(offset int64, whence int) (int64, error) {
	return f.reader.Seek(offset, whence)
}
func (f *flakyRewriteStorage) Close() error { return nil }
func (f *flakyRewriteStorage) Bytes() ([]byte, error) {
	return nil, errors.New("flakyRewriteStorage does not keep a readable copy")
}
func (f *flakyRewriteStorage) Size() int64  { return int64(f.reader.Size()) }
func (f *flakyRewriteStorage) IsDisk() bool { return f.disk }

// 清洗阶段的存储失败必须带存储哨兵，让 Distribute 归到 507，而不是把服务端故障
// 当成客户端 400。
func TestSanitizeJSONRequestBodyWrapsStorageFailureWithSentinel(t *testing.T) {
	body := `{"model":"m","content":"tail` + "\x00" + `"}`
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	context, _ := gin.CreateTestContext(recorder)
	context.Request = request
	context.Set(KeyBodyStorage, &flakyRewriteStorage{
		reader: bytes.NewReader([]byte(body)),
		failAt: 3,
	})

	err := SanitizeJSONRequestBody(context)
	require.Error(t, err)
	require.ErrorIs(t, err, ErrRequiredDiskBodyStorageWrite, "存储失败必须带哨兵，供入口按 507 归类")
}

// Content-Type 缺失时按首字节判定 JSON：这类请求后续同样会按 JSON 解码，
// 缺省判定不能让它们在清洗阶段被漏掉；显式 multipart 仍不碰。
func TestSanitizeJSONRequestBodySniffsMissingContentType(t *testing.T) {
	body := `{"model":"m","messages":[{"role":"user","content":"tail` + "\x00" + `"}`
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	context, _ := gin.CreateTestContext(recorder)
	context.Request = request

	require.NoError(t, SanitizeJSONRequestBody(context))
	require.True(t, JSONRequestBodyWasSanitized(context), "缺省 Content-Type 的 JSON body 也要清洗")
	storage, err := GetBodyStorage(context)
	require.NoError(t, err)
	content, err := storage.Bytes()
	require.NoError(t, err)
	require.NotContains(t, string(content), "\x00")

	multipartBody := "------boundary" + "\x00"
	recorder2 := httptest.NewRecorder()
	request2 := httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", strings.NewReader(multipartBody))
	request2.Header.Set("Content-Type", "multipart/form-data; boundary=----boundary")
	context2, _ := gin.CreateTestContext(recorder2)
	context2.Request = request2

	require.NoError(t, SanitizeJSONRequestBody(context2))
	require.False(t, JSONRequestBodyWasSanitized(context2), "multipart body 不得被当作 JSON 改写")
	storage2, err := GetBodyStorage(context2)
	require.NoError(t, err)
	content2, err := storage2.Bytes()
	require.NoError(t, err)
	require.Equal(t, multipartBody, string(content2))
}

// 真实落盘 storage 的重写：独立 FD 在旧文件 unlink 后仍可读完（POSIX unlink 语义，
// Windows 依赖 Go 给打开句柄加的 FILE_SHARE_DELETE），清洗结果仍是落盘 storage，
// 旧缓存文件已删除。
func TestSanitizeJSONRequestBodyRewritesRealDiskBody(t *testing.T) {
	previousConfig := GetDiskCacheConfig()
	SetDiskCacheConfig(DiskCacheConfig{Enabled: true, ThresholdMB: 1, MaxSizeMB: 64, Path: t.TempDir()})
	ResetDiskCacheUsage()
	t.Cleanup(func() {
		SetDiskCacheConfig(previousConfig)
		SyncDiskCacheStats()
	})

	body := `{"model":"m","input":"ok ` + "\x00" + ` tail"}`
	storage, err := CreateRequiredDiskBodyStorageFromReader(strings.NewReader(body), RequiredDiskBodyStorageOptions{
		MaxBytes:      1 << 20,
		MaxDiskBytes:  8 << 20,
		ExpectedBytes: int64(len(body)),
	})
	require.NoError(t, err)
	require.True(t, storage.IsDisk())
	originalPath := storage.(*diskStorage).filePath

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/responses/compact", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	context, _ := gin.CreateTestContext(recorder)
	context.Request = request
	context.Set(KeyBodyStorage, storage)

	require.NoError(t, SanitizeJSONRequestBody(context))
	updated, err := GetBodyStorage(context)
	require.NoError(t, err)
	t.Cleanup(func() { _ = updated.Close() })
	require.True(t, updated.IsDisk(), "真实落盘 body 清洗后必须仍是落盘 storage")
	require.NotEqual(t, originalPath, updated.(*diskStorage).filePath)
	content, err := updated.Bytes()
	require.NoError(t, err)
	require.NotContains(t, string(content), "\x00")
	require.True(t, JSONRequestBodyWasSanitized(context))
	var decoded map[string]any
	require.NoError(t, Unmarshal(content, &decoded))
	require.Equal(t, "ok "+string(rune(0xFFFD))+" tail", decoded["input"])
	_, statErr := os.Stat(originalPath)
	require.True(t, os.IsNotExist(statErr), "旧缓存文件必须已删除，独立 FD 依赖 unlink 后仍可读")
}

// 前导空白判定必须有测试钉住：窗口若有上限（旧实现 64 字节 / 4 KiB），缩进更多的 JSON 会被漏清洗。
func TestSanitizeJSONRequestBodySniffWindowCoversLeadingWhitespace(t *testing.T) {
	cases := []struct {
		name      string
		spaces    int
		sanitized bool
	}{
		// 300 > 旧实现的单块读窗口，能照出「窗口回退到 64」这类改动；
		// 5000 / 200000 照出「窗口有上限」这类绕过（前导空白不设上限）。
		{name: "少量前导空白", spaces: 300, sanitized: true},
		{name: "超过旧 4 KiB 窗口的前导空白", spaces: 5000, sanitized: true},
		{name: "远超窗口的前导空白", spaces: 200000, sanitized: true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			body := strings.Repeat(" ", testCase.spaces) + `{"model":"m","content":"tail` + "\x00" + `"}`
			gin.SetMode(gin.TestMode)
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
			context, _ := gin.CreateTestContext(recorder)
			context.Request = request

			require.NoError(t, SanitizeJSONRequestBody(context))
			require.Equal(t, testCase.sanitized, JSONRequestBodyWasSanitized(context), "前导空白 %d 字节的 body 判定不符", testCase.spaces)
			storage, err := GetBodyStorage(context)
			require.NoError(t, err)
			content, err := storage.Bytes()
			require.NoError(t, err)
			if testCase.sanitized {
				require.NotContains(t, string(content), "\x00")
			} else {
				require.Contains(t, string(content), "\x00", "超出前看窗口的 body 不得被改写")
			}
		})
	}
}

// 纯空白 body 没有首字节，按非 JSON 处理（不清洗、不报错）：后续解码会给出 400。
func TestSanitizeJSONRequestBodyWhitespaceOnlyBodyIsNotJSON(t *testing.T) {
	body := strings.Repeat(" ", 9000) + strings.Repeat("\t", 200)
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	context, _ := gin.CreateTestContext(recorder)
	context.Request = request

	require.NoError(t, SanitizeJSONRequestBody(context))
	require.False(t, JSONRequestBodyWasSanitized(context), "纯空白 body 没有 JSON 首字节，不得当成 JSON 改写")
	// 判定为非 JSON 不置扫描完成标记：适配器可能随后换掉 body，后续入口还要再判一次。
	require.False(t, GetContextKeyBool(context, constant.ContextKeyRequestBodyNULScanComplete))
}

// 客户端断开（context 取消）不得标成服务端存储故障，否则取消会计入 5xx；落盘重写
// 失败后 body 已不可复用，必须标记扫描完成，后续入口不再对已关闭的 storage 重跑清洗。
func TestSanitizeJSONRequestBodyKeepsContextCancellationOutOfStorageSentinel(t *testing.T) {
	previousConfig := GetDiskCacheConfig()
	SetDiskCacheConfig(DiskCacheConfig{Enabled: true, ThresholdMB: 1, MaxSizeMB: 64, Path: t.TempDir()})
	ResetDiskCacheUsage()
	t.Cleanup(func() {
		SetDiskCacheConfig(previousConfig)
		SyncDiskCacheStats()
	})

	body := `{"model":"m","content":"tail` + "\x00" + `"}`
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/responses/compact", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	ginContext, _ := gin.CreateTestContext(recorder)
	ginContext.Request = request
	ginContext.Set(KeyBodyStorage, &flakyRewriteStorage{
		reader:  bytes.NewReader([]byte(body)),
		failAt:  3,
		failErr: context.Canceled,
		disk:    true,
	})

	err := SanitizeJSONRequestBody(ginContext)
	require.Error(t, err)
	require.ErrorIs(t, err, context.Canceled)
	require.NotErrorIs(t, err, ErrRequiredDiskBodyStorageWrite, "客户端取消不是存储故障")
	require.True(t, GetContextKeyBool(ginContext, constant.ContextKeyRequestBodyNULScanComplete))
	require.NoError(t, SanitizeJSONRequestBody(ginContext), "扫描完成标记后不得再对已关闭的 storage 重跑清洗")
}

// 清洗重写不得抬高磁盘缓存上限：清洗后超出配置上限时按容量不足失败（入口 507）。
func TestSanitizeJSONRequestBodyDiskRewriteRespectsDiskCacheQuota(t *testing.T) {
	previousConfig := GetDiskCacheConfig()
	SetDiskCacheConfig(DiskCacheConfig{Enabled: true, ThresholdMB: 1, MaxSizeMB: 1, Path: t.TempDir()})
	ResetDiskCacheUsage()
	t.Cleanup(func() {
		SetDiskCacheConfig(previousConfig)
		SyncDiskCacheStats()
	})

	// 600 KiB raw NUL 清洗后约 1.8 MiB，超过 1 MiB 的配置上限。
	body := `{"input":"` + strings.Repeat("\x00", 600*1024) + `"}`
	storage, err := CreateRequiredDiskBodyStorageFromReader(strings.NewReader(body), RequiredDiskBodyStorageOptions{
		MaxBytes:      1 << 20,
		MaxDiskBytes:  1 << 20,
		ExpectedBytes: int64(len(body)),
	})
	require.NoError(t, err)
	require.True(t, storage.IsDisk())

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/responses/compact", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	context, _ := gin.CreateTestContext(recorder)
	context.Request = request
	context.Set(KeyBodyStorage, storage)

	err = SanitizeJSONRequestBody(context)
	require.Error(t, err)
	// 容量不足（配额）或留白不足（预留）都算数：两者都由入口按 507 归类，且都不会
	// 把清洗后的 body 写进盘。受限 CI/tmpfs 上可用空间不到 128 MiB 时命中的是预留。
	require.True(t,
		errors.Is(err, ErrRequiredDiskBodyStorageCapacity) ||
			errors.Is(err, ErrRequiredDiskBodyStorageReserve),
		"清洗后超出磁盘缓存配额或留白必须失败，不得绕过限额，实际错误：%v", err)
	require.False(t, IsRequestBodyTooLargeError(err), "配额不足不是客户端超限，不得按 413 归类")
	require.False(t, JSONRequestBodyWasSanitized(context))
	require.True(t, GetContextKeyBool(context, constant.ContextKeyRequestBodyNULScanComplete))
}

// readFailureStorage 可读游标但 Read 报错，模拟已缓存 body 的存储不可用；缺省
// Content-Type 时的 JSON 判定不能把它静默当成「不是 JSON」。
type readFailureStorage struct {
	reader *bytes.Reader
}

func (s *readFailureStorage) Read(_ []byte) (int, error) {
	return 0, errors.New("read body cache file: input/output error")
}
func (s *readFailureStorage) Seek(offset int64, whence int) (int64, error) {
	return s.reader.Seek(offset, whence)
}
func (s *readFailureStorage) Close() error { return nil }
func (s *readFailureStorage) Bytes() ([]byte, error) {
	if _, err := s.reader.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	return io.ReadAll(s.reader)
}
func (s *readFailureStorage) Size() int64  { return int64(s.reader.Size()) }
func (s *readFailureStorage) IsDisk() bool { return true }

// 判定阶段的缓存故障必须带存储哨兵（入口按 507），不能静默放过未扫描的 body。
func TestSanitizeJSONRequestBodySniffStorageFailureIsNotSilent(t *testing.T) {
	body := `{"model":"m","content":"tail` + "\x00" + `"}`
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	context, _ := gin.CreateTestContext(recorder)
	context.Request = request
	context.Set(KeyBodyStorage, &readFailureStorage{reader: bytes.NewReader([]byte(body))})

	err := SanitizeJSONRequestBody(context)
	require.Error(t, err, "缓存读取失败不得按「非 JSON」静默返回")
	require.ErrorIs(t, err, ErrRequiredDiskBodyStorageWrite)
	require.False(t, JSONRequestBodyWasSanitized(context))
}

// 缺省 Content-Type 但首字节不是 { / [ 的二进制 body 不清洗：上传的图片里一定有
// raw NUL，按 JSON 文本处理会改写文件内容。
func TestSanitizeJSONRequestBodySkipsBinaryBodyWithoutContentType(t *testing.T) {
	body := string([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}) + "\x00" +
		strings.Repeat("z", 64)
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/images/edits", strings.NewReader(body))
	context, _ := gin.CreateTestContext(recorder)
	context.Request = request

	require.NoError(t, SanitizeJSONRequestBody(context))
	require.False(t, JSONRequestBodyWasSanitized(context), "PNG 首字节不是 JSON，不得被改写")
	storage, err := GetBodyStorage(context)
	require.NoError(t, err)
	content, err := storage.Bytes()
	require.NoError(t, err)
	require.Equal(t, body, string(content))
}

// 补删旧缓存文件的接缝断言：Windows 上 Close 的 os.Remove 会失败（Go 打开句柄不带
// FILE_SHARE_DELETE），POSIX 上文件此时已 unlink，因此本机无法用「去掉补删就变红」
// 证明；这里靠接缝断言事件顺序：先关 reader，再按原路径补删一次。
func TestRewriteDiskBodyRemovesOriginalCachePath(t *testing.T) {
	previousConfig := GetDiskCacheConfig()
	previousRemove := removeBodyCachePath
	previousClose := closeBodyStorageReader
	SetDiskCacheConfig(DiskCacheConfig{Enabled: true, ThresholdMB: 1, MaxSizeMB: 64, Path: t.TempDir()})
	ResetDiskCacheUsage()
	var events []string
	closeBodyStorageReader = func(closer io.Closer) error {
		events = append(events, "reader_closed")
		return closer.Close()
	}
	removeBodyCachePath = func(path string) error {
		events = append(events, "removed:"+path)
		return nil
	}
	t.Cleanup(func() {
		closeBodyStorageReader = previousClose
		removeBodyCachePath = previousRemove
		SetDiskCacheConfig(previousConfig)
		SyncDiskCacheStats()
	})

	body := `{"model":"m","input":"ok ` + "\x00" + ` tail"}`
	storage, err := CreateRequiredDiskBodyStorageFromReader(strings.NewReader(body), RequiredDiskBodyStorageOptions{
		MaxBytes:      1 << 20,
		MaxDiskBytes:  8 << 20,
		ExpectedBytes: int64(len(body)),
	})
	require.NoError(t, err)
	originalPath := storage.(*diskStorage).filePath

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/responses/compact", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	context, _ := gin.CreateTestContext(recorder)
	context.Request = request
	context.Set(KeyBodyStorage, storage)

	require.NoError(t, SanitizeJSONRequestBody(context))
	updated, err := GetBodyStorage(context)
	require.NoError(t, err)
	t.Cleanup(func() { _ = updated.Close() })
	require.Equal(t, []string{"reader_closed", "removed:" + originalPath}, events,
		"必须在 reader 关闭之后按原路径补删一次（顺序反了 Windows 上仍删不掉）")
}

// 缺省 Content-Type 判定完必须把游标复位：下游从当前游标读，不复位只能读到半截 body。
func TestBodyStorageLooksLikeJSONRestoresCursor(t *testing.T) {
	body := `{"model":"m"}` + strings.Repeat(" ", 64)
	storage, err := CreateBodyStorage([]byte(body))
	require.NoError(t, err)
	t.Cleanup(func() { _ = storage.Close() })

	looksLikeJSON, err := bodyStorageLooksLikeJSON(storage)
	require.NoError(t, err)
	require.True(t, looksLikeJSON)
	rest, err := io.ReadAll(storage)
	require.NoError(t, err)
	require.Equal(t, body, string(rest), "判定后游标未复位，下游读到的是半截 body")
}

// sharedCursorStorage 不提供独立 reader：Read 会推进共享游标，下游直接读它时会从
// 当前位置继续。含 NUL 的重写路径与无需清洗的提前返回路径各有一条用例。
type sharedCursorStorage struct {
	reader *bytes.Reader
}

func (s *sharedCursorStorage) Read(p []byte) (int, error)         { return s.reader.Read(p) }
func (s *sharedCursorStorage) Seek(o int64, w int) (int64, error) { return s.reader.Seek(o, w) }
func (s *sharedCursorStorage) Close() error                       { return nil }
func (s *sharedCursorStorage) Size() int64                        { return int64(s.reader.Size()) }
func (s *sharedCursorStorage) IsDisk() bool                       { return false }

// Bytes 故意不回到开头：读当前位置往后，用来暴露游标没有被复位的情况。
func (s *sharedCursorStorage) Bytes() ([]byte, error) { return io.ReadAll(s.reader) }

func TestSanitizeJSONRequestBodySeeksBackAfterPrescan(t *testing.T) {
	body := `{"model":"m","content":"ok ` + "\x00" + ` tail"}`
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	context, _ := gin.CreateTestContext(recorder)
	context.Request = request
	context.Set(KeyBodyStorage, &sharedCursorStorage{reader: bytes.NewReader([]byte(body))})

	require.NoError(t, SanitizeJSONRequestBody(context))
	updated, err := GetBodyStorage(context)
	require.NoError(t, err)
	t.Cleanup(func() { _ = updated.Close() })
	content, err := updated.Bytes()
	require.NoError(t, err)
	require.NotEmpty(t, content, "预扫描后游标未复位，重写读到的是空 body")
	require.Contains(t, string(content), "tail")
	require.NotContains(t, string(content), "\x00")
}

// 不含 NUL 的 body 也要打上扫描完成标记：否则同一请求会被每个入口重新全量预扫描。
func TestSanitizeJSONRequestBodyMarksScanCompleteWithoutNUL(t *testing.T) {
	body := `{"model":"m","content":"plain text"}`
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	context, _ := gin.CreateTestContext(recorder)
	context.Request = request

	require.NoError(t, SanitizeJSONRequestBody(context))
	require.True(t, GetContextKeyBool(context, constant.ContextKeyRequestBodyNULScanComplete),
		"未打标记时后续入口会重复整份预扫描")
	require.False(t, JSONRequestBodyWasSanitized(context))
}

var errFlakyRoot = errors.New("flaky root cause")

// 兜底包装必须保留内层错误身份（两个 %w），否则日志按原因分流的能力会被抹平。
func TestSanitizeJSONRequestBodyWrapsStorageFailureKeepsInnerIdentity(t *testing.T) {
	body := `{"model":"m","content":"tail` + "\x00" + `"}`
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	context, _ := gin.CreateTestContext(recorder)
	context.Request = request
	context.Set(KeyBodyStorage, &flakyRewriteStorage{
		reader:  bytes.NewReader([]byte(body)),
		failAt:  3,
		failErr: errFlakyRoot,
	})

	err := SanitizeJSONRequestBody(context)
	require.Error(t, err)
	require.ErrorIs(t, err, ErrRequiredDiskBodyStorageWrite)
	require.ErrorIs(t, err, errFlakyRoot, "包装后仍要能解出内层原因")
}

// 预扫描会推进共享游标（不提供 NewReader 的 storage 实现）。即使判定为无需清洗，
// 也必须把游标复位：下游是直接读这个 storage 的。
func TestSanitizeJSONRequestBodyLeavesSharedCursorStorageReadable(t *testing.T) {
	// 预扫描会推进共享游标（不提供 NewReader 的 storage 实现）；即使判定无需清洗也必须
	// 复位，否则下游直接读这个 storage 只会拿到空内容。
	body := `{"model":"m","content":"plain text"}`
	storage := &sharedCursorStorage{reader: bytes.NewReader([]byte(body))}
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	context, _ := gin.CreateTestContext(recorder)
	context.Request = request
	context.Set(KeyBodyStorage, storage)

	require.NoError(t, SanitizeJSONRequestBody(context))
	require.False(t, JSONRequestBodyWasSanitized(context))
	remaining, err := io.ReadAll(storage)
	require.NoError(t, err)
	require.Equal(t, body, string(remaining), "预扫描后游标未复位，下游直接读体只会拿到空内容")
}

// 内存 body 清洗后跨过磁盘阈值时直接流式写盘：不能先把整份输出拼在堆上再交给
// CreateBodyStorage 转存。5 MiB 全 raw NUL 输出 15 MiB，物化路径实测总分配约 4.1 倍
// 输入，流式路径只有块级缓冲，用 3 倍输入做上限钉住。
func TestSanitizeJSONRequestBodyStreamsToDiskWhenOutputCrossesThreshold(t *testing.T) {
	previousConfig := GetDiskCacheConfig()
	SetDiskCacheConfig(DiskCacheConfig{Enabled: true, ThresholdMB: 10, MaxSizeMB: 64, Path: t.TempDir()})
	ResetDiskCacheUsage()
	t.Cleanup(func() {
		SetDiskCacheConfig(previousConfig)
		SyncDiskCacheStats()
	})

	rawNULs := 5 << 20
	body := `{"input":"` + strings.Repeat("\x00", rawNULs) + `"}`
	input, err := CreateBodyStorage([]byte(body))
	require.NoError(t, err)
	t.Cleanup(func() { _ = input.Close() })
	require.False(t, input.IsDisk(), "5 MiB body 低于 10 MiB 阈值，入口 storage 应为内存")

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	context, _ := gin.CreateTestContext(recorder)
	context.Request = request
	context.Set(KeyBodyStorage, input)

	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	require.NoError(t, SanitizeJSONRequestBody(context))
	runtime.ReadMemStats(&after)

	updated, err := GetBodyStorage(context)
	require.NoError(t, err)
	t.Cleanup(func() { _ = updated.Close() })
	require.True(t, updated.IsDisk(), "清洗后 15 MiB 输出应落在磁盘")
	require.Equal(t, int64(len(body))+2*int64(rawNULs), updated.Size())
	allocated := int64(after.TotalAlloc) - int64(before.TotalAlloc)
	require.Less(t, allocated, 2*int64(len(body)),
		"流式落盘的总分配应小于 2 倍输入，实际 %.2f 倍（物化路径实测约 3.1 倍）", float64(allocated)/float64(len(body)))
}

type recordingReadSizer struct {
	maxRead int
}

func (r *recordingReadSizer) Read(p []byte) (int, error) {
	if len(p) > r.maxRead {
		r.maxRead = len(p)
	}
	return 0, io.EOF
}

// 零长度 body（空 POST + application/json）预扫描只该要 4 KiB 缓冲，不能付 32 KiB：
// sizeHint 为 0 时也要夹到下限。
func TestScanJSONBodyForNULZeroSizeHintUsesMinimumChunk(t *testing.T) {
	reader := &recordingReadSizer{}
	containsNUL, rawNULs, err := scanJSONBodyForNUL(reader, 0)
	require.NoError(t, err)
	require.False(t, containsNUL)
	require.Equal(t, int64(0), rawNULs)
	require.Equal(t, 4096, reader.maxRead, "sizeHint 为 0 也应夹到 4 KiB 下限，而不是回落 32 KiB")
}
