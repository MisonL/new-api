package common

import (
	"bufio"
	"bytes"
	"io"
	"strings"

	"github.com/gin-gonic/gin"
)

const jsonNULReplacement = `\ufffd`
const jsonNULReplacementRune = "�"
const jsonNULScanCompleteContextKey = "json_request_body_nul_scan_complete"
const jsonNULSanitizedContextKey = "json_request_body_nul_sanitized"

// raw NUL 占 1 字节，换成 U+FFFD 占 3 字节；活动的 \u0000（6 字节）换成
// \ufffd（6 字节）长度不变。清洗后的上限只按 raw NUL 的个数放宽，见
// jsonNULSanitizedMaxBytes。
const jsonNULRawGrowthPerByte = int64(len(jsonNULReplacementRune)) - 1

var jsonNULZeroDigits = []byte{'0', '0', '0', '0'}
var jsonNULBackslashRun = bytes.Repeat([]byte{'\\'}, 16)

// jsonNULScanner 是 NUL 兼容的唯一状态机：sink 为 nil 时只检测（预扫描），
// 否则把清洗结果写进 sink。两条路径共用同一套反斜杠奇偶规则，避免「预扫描说
// 没有 NUL、清洗器却会改」或反向的分歧。旧实现两套状态机各写一遍，结果预扫描
// 遇到 u 用 ReadFull 吞掉后面 4 字节，把活动转义和窗口里的 raw NUL 一起漏掉。
type jsonNULScanner struct {
	sink        io.Writer
	out         []byte
	slashes     int
	escape      []byte
	inEscape    bool
	changed     bool
	rawNULCount int64
}

func newJSONNULScanner(sink io.Writer) *jsonNULScanner {
	return &jsonNULScanner{sink: sink}
}

// feed 处理一段原始字节，检测模式只记账，清洗模式把结果写进 sink。
func (s *jsonNULScanner) feed(data []byte) error {
	for _, current := range data {
		s.push(current)
	}
	return s.flush()
}

// finish 收尾：未闭合的反斜杠串与 \u 前缀按字面量吐出，不吞字节。
func (s *jsonNULScanner) finish() error {
	if s.inEscape {
		s.emitString(`\u`)
		s.emit(s.escape)
		s.escape = s.escape[:0]
		s.inEscape = false
	}
	s.emitBackslashes(s.slashes)
	s.slashes = 0
	return s.flush()
}

func (s *jsonNULScanner) push(current byte) {
	if s.inEscape {
		if isJSONHexDigit(current) {
			s.escape = append(s.escape, current)
			if len(s.escape) == len(jsonNULZeroDigits) {
				if bytes.Equal(s.escape, jsonNULZeroDigits) {
					s.changed = true
					s.emitString(jsonNULReplacement)
				} else {
					s.emitString(`\u`)
					s.emit(s.escape)
				}
				s.escape = s.escape[:0]
				s.inEscape = false
			}
			return
		}
		// \u 后不是十六进制：这不是转义。把缓冲的 \u 与数位按字面量吐出，
		// 再让当前字节当普通字节重走一遍（raw NUL 因此仍会被替换，且只输出一次）。
		s.emitString(`\u`)
		s.emit(s.escape)
		s.escape = s.escape[:0]
		s.inEscape = false
	}

	if s.slashes > 0 {
		switch {
		case current == '\\':
			s.slashes++
			return
		case current == 'u' && s.slashes%2 == 1:
			// 奇数个反斜杠：最后一个反斜杠是转义前缀，前面的是字面量。
			s.emitBackslashes(s.slashes - 1)
			s.slashes = 0
			s.inEscape = true
			s.escape = s.escape[:0]
			return
		default:
			// 偶数个反斜杠（或后面不是 u）：整串都是字面量，当前字节走普通分支。
			s.emitBackslashes(s.slashes)
			s.slashes = 0
		}
	}

	switch current {
	case '\\':
		s.slashes = 1
	case 0:
		s.changed = true
		s.rawNULCount++
		s.emitString(jsonNULReplacementRune)
	default:
		s.emitByte(current)
	}
}

func (s *jsonNULScanner) emitBackslashes(count int) {
	for count > 0 {
		step := count
		if step > len(jsonNULBackslashRun) {
			step = len(jsonNULBackslashRun)
		}
		s.emit(jsonNULBackslashRun[:step])
		count -= step
	}
}

func (s *jsonNULScanner) emit(data []byte) {
	if len(data) == 0 {
		return
	}
	s.out = append(s.out, data...)
}

func (s *jsonNULScanner) emitString(value string) {
	s.out = append(s.out, value...)
}

func (s *jsonNULScanner) emitByte(value byte) {
	s.out = append(s.out, value)
}

func (s *jsonNULScanner) flush() error {
	if s.sink == nil || len(s.out) == 0 {
		return nil
	}
	if _, err := s.sink.Write(s.out); err != nil {
		return err
	}
	s.out = s.out[:0]
	return nil
}

// scanJSONBodyForNUL 用与清洗器相同的状态机预扫描，返回是否会改动 body
// 以及 raw NUL 的个数（决定清洗后 body 最多长多少）。
func scanJSONBodyForNUL(source io.Reader) (bool, int64, error) {
	scanner := newJSONNULScanner(nil)
	reader := bufio.NewReaderSize(source, 32*1024)
	buffer := make([]byte, 32*1024)
	for {
		n, readErr := reader.Read(buffer)
		if n > 0 {
			if err := scanner.feed(buffer[:n]); err != nil {
				return false, 0, err
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return false, 0, readErr
		}
	}
	if err := scanner.finish(); err != nil {
		return false, 0, err
	}
	return scanner.changed, scanner.rawNULCount, nil
}

// jsonNULSanitizedMaxBytes 给出清洗后 body 的上限：入口限额是按原始 body 判的，
// raw NUL 换成 U+FFFD 每个多 2 字节，若原 body 恰好压着上限，沿用旧上限会让
// 本来已通过限额的请求在兼容清洗阶段变成 413。放宽量只覆盖这份增长，不随清洗
// 放大其它 body。
func jsonNULSanitizedMaxBytes(configuredMax, size, rawNULs int64) int64 {
	if rawNULs <= 0 {
		return configuredMax
	}
	needed := size + rawNULs*jsonNULRawGrowthPerByte
	if needed > configuredMax {
		return needed
	}
	return configuredMax
}

// jsonNULSanitizingReader 把状态机适配成 io.Reader，供 CreateBodyStorageFromReader 使用。
type jsonNULSanitizingReader struct {
	source  io.Reader
	scanner *jsonNULScanner
	sink    *bytes.Buffer
	eof     bool
	err     error
}

func newJSONNULSanitizingReader(source io.Reader) io.Reader {
	sink := &bytes.Buffer{}
	return &jsonNULSanitizingReader{
		source:  source,
		scanner: newJSONNULScanner(sink),
		sink:    sink,
	}
}

func (r *jsonNULSanitizingReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for r.sink.Len() == 0 && !r.eof && r.err == nil {
		buffer := make([]byte, 32*1024)
		n, readErr := r.source.Read(buffer)
		if n > 0 {
			if err := r.scanner.feed(buffer[:n]); err != nil {
				r.err = err
				break
			}
		}
		if readErr == io.EOF {
			if err := r.scanner.finish(); err != nil {
				r.err = err
			}
			r.eof = true
		} else if readErr != nil {
			r.err = readErr
		}
	}

	if r.sink.Len() > 0 {
		return r.sink.Read(p)
	}
	if r.err != nil {
		return 0, r.err
	}
	return 0, io.EOF
}

// SanitizeJSONRequestBody repairs NUL text in a cached JSON relay body before
// protocol decoding. It leaves non-JSON requests untouched and replaces only
// raw NUL bytes or an active JSON \u0000 escape. A literal \\u0000 remains text.
func SanitizeJSONRequestBody(c *gin.Context) error {
	if c == nil || c.Request == nil || !isJSONRequestContentType(c.Request.Header.Get("Content-Type")) {
		return nil
	}
	if metadata, ok := GetResponsesRequestMetadata(c); ok && metadata.HasOpaqueEncryptedContent {
		return nil
	}
	if c.GetBool(jsonNULScanCompleteContextKey) {
		return nil
	}

	storage, err := GetBodyStorage(c)
	if err != nil {
		return err
	}
	source, err := NewBodyStorageReader(storage)
	if err != nil {
		return err
	}
	containsNUL, rawNULs, scanErr := scanJSONBodyForNUL(source)
	_ = source.Close()
	if scanErr != nil {
		return scanErr
	}
	if _, seekErr := storage.Seek(0, io.SeekStart); seekErr != nil {
		return seekErr
	}
	if !containsNUL {
		c.Set(jsonNULScanCompleteContextKey, true)
		return nil
	}

	source, err = NewBodyStorageReader(storage)
	if err != nil {
		return err
	}
	defer source.Close()
	originalSize := storage.Size()
	sanitizedSize := originalSize + rawNULs*jsonNULRawGrowthPerByte
	newStorage, err := CreateBodyStorageFromReader(
		newJSONNULSanitizingReader(source),
		sanitizedSize,
		jsonNULSanitizedMaxBytes(defaultRequestBodyMaxBytes(), originalSize, rawNULs),
	)
	if err != nil {
		return err
	}
	if err := storage.Close(); err != nil {
		_ = newStorage.Close()
		return err
	}
	c.Set(KeyBodyStorage, newStorage)
	setRequestBodySize(c, newStorage)
	c.Request.ContentLength = newStorage.Size()
	c.Request.Body = io.NopCloser(newStorage)
	c.Set(jsonNULScanCompleteContextKey, true)
	c.Set(jsonNULSanitizedContextKey, true)
	return nil
}

func JSONRequestBodyWasSanitized(c *gin.Context) bool {
	return c != nil && c.GetBool(jsonNULSanitizedContextKey)
}

func isJSONHexDigit(value byte) bool {
	return (value >= '0' && value <= '9') ||
		(value >= 'a' && value <= 'f') ||
		(value >= 'A' && value <= 'F')
}

func isJSONRequestContentType(contentType string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(contentType)), "application/json")
}
