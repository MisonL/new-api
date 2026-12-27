package common

import (
	"bytes"
	"io"
	"strings"

	"github.com/QuantumNous/new-api/constant"
	"github.com/gin-gonic/gin"
)

// 清洗输出用 ASCII 转义与实体字符两种形态，源文件里不写裸控制字符。
const jsonNULReplacement = `\ufffd`
const jsonNULReplacementRune = "\ufffd"
const jsonNULChunkBytes = 32 * 1024

// raw NUL 占 1 字节，换成 U+FFFD 占 3 字节；活动的 \u0000（6 字节）换成
// \ufffd（6 字节）长度不变。清洗后的上限只按 raw NUL 的个数放宽，见
// jsonNULSanitizedMaxBytes。
const jsonNULRawGrowthPerByte = int64(len(jsonNULReplacementRune)) - 1

var jsonNULZeroDigits = []byte{'0', '0', '0', '0'}
var jsonNULBackslashRun = bytes.Repeat([]byte{'\\'}, 16)

// jsonNULTriggerBytes 是快速跳段时要停下来看的两种字节：反斜杠与 raw NUL。
var jsonNULTriggerBytes = "\\\x00"

// jsonNULScanner 是 NUL 兼容的唯一状态机：sink 为 nil 时只检测（预扫描），
// 否则把清洗结果写进 sink。两条路径共用同一套反斜杠奇偶规则，避免「预扫描说
// 没有 NUL、清洗器却会改」或反向的分歧。旧实现两套状态机各写一遍，结果预扫描
// 遇到 u 用 ReadFull 吞掉后面 4 字节，把活动转义和窗口里的 raw NUL 一起漏掉。
//
// 检测模式不保留任何输出（emit* 直接返回，flush 也不写）：预扫描在每个 JSON
// 中继请求上都会跑，若把整份 body 复制进 s.out 且永不清空，就等于给每个请求
// 多付一份 body 大小的堆占用与一次全量拷贝。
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

// feed 处理一段原始字节，检测模式只记账，清洗模式把结果写进 sink。无转义状态时
// 用 IndexAny 整段跳过不含反斜杠与 NUL 的普通字节，常见 body 的代价接近一次
// memchr；命中触发字节后回到逐字节 push，状态机语义不变。
func (s *jsonNULScanner) feed(data []byte) error {
	for len(data) > 0 {
		if !s.inEscape && s.slashes == 0 {
			index := bytes.IndexAny(data, jsonNULTriggerBytes)
			if index < 0 {
				s.emit(data)
				break
			}
			s.emit(data[:index])
			data = data[index:]
		}
		s.push(data[0])
		data = data[1:]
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
	if s.sink == nil || len(data) == 0 {
		return
	}
	s.out = append(s.out, data...)
}

func (s *jsonNULScanner) emitString(value string) {
	if s.sink == nil {
		return
	}
	s.out = append(s.out, value...)
}

func (s *jsonNULScanner) emitByte(value byte) {
	if s.sink == nil {
		return
	}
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
	buffer := make([]byte, jsonNULChunkBytes)
	for {
		n, readErr := source.Read(buffer)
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

// jsonNULSanitizedMaxBytes 给出清洗后 body 的上限。入口限额按原始 body 判定，
// 清洗只会让 body 变长 rawNULs*2 字节（活动转义长度不变），所以上限取「配置值」
// 与「清洗后长度」的较大者：原本已通过更宽入口限额的 body（例如 compaction 通道）
// 不会在这一步变成 413，而清洗输出长度恒为 size + 2*rawNULs，也不会放过真正超限
// 的 body。放大上界是确定的：每个 raw NUL 1 字节换 3 字节，清洗后最长为原 body 的
// 3 倍（仅当整份 body 都是 raw NUL），内存 body 再受入口 defaultRequestBodyMaxBytes
// 约束；落盘 body 的活动转义不做重写，见 SanitizeJSONRequestBody。
func jsonNULSanitizedMaxBytes(configuredMax, size, rawNULs int64) int64 {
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
		buffer := make([]byte, jsonNULChunkBytes)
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
// any JSON 扫描：入口有两处必须在它之前拿到干净 body——middleware.Distribute 的
// 选渠探测（ProbeTopLevelStringFields）与 relay/helper 的协议解码。两处都调用本
// 函数，靠上下文标记保证一次请求只扫一次、只改一次。 It leaves non-JSON requests untouched and replaces only
// raw NUL bytes or an active JSON \u0000 escape. A literal \\u0000 remains text.
// 注意：合法的 \u0000 转义同样被替换成 U+FFFD，这是有意的语义变更（NUL 文本在
// 上游、日志与计费链路里都会引发问题），发生时会由 GetAndValidateRequest 记一条 warn。
func SanitizeJSONRequestBody(c *gin.Context) error {
	if c == nil || c.Request == nil {
		return nil
	}
	contentType := strings.ToLower(strings.TrimSpace(c.Request.Header.Get("Content-Type")))
	// 显式声明非 JSON 的类型（multipart / 表单 / 音视频 / text/*）一律不碰；
	// Content-Type 缺失时按 body 首字节判定，因为这类请求后续同样会按 JSON 解码
	// （getModelRequest 的 fallback 分支走 UnmarshalBodyReusable）。
	if contentType != "" && !strings.HasPrefix(contentType, "application/json") {
		return nil
	}
	if metadata, ok := GetResponsesRequestMetadata(c); ok && metadata.HasOpaqueEncryptedContent {
		return nil
	}
	if GetContextKeyBool(c, constant.ContextKeyRequestBodyNULScanComplete) {
		return nil
	}

	storage, err := GetBodyStorage(c)
	if err != nil {
		return err
	}
	if contentType == "" && !bodyStorageLooksLikeJSON(storage) {
		return nil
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
		SetContextKey(c, constant.ContextKeyRequestBodyNULScanComplete, true)
		return nil
	}

	// 落盘 body 且只含活动转义时不做重写：这种 body 本身是合法 JSON，重写只是语义
	// 改写，而重建 storage 会把整份（可达数百 MB）body 从磁盘拉回内存，峰值翻倍。
	// 含 raw NUL 的落盘 body 仍要清洗，否则后面必然解码失败。
	if rawNULs == 0 && storage.IsDisk() {
		SetContextKey(c, constant.ContextKeyRequestBodyNULScanComplete, true)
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
	SetContextKey(c, constant.ContextKeyRequestBodyNULScanComplete, true)
	SetContextKey(c, constant.ContextKeyRequestBodyNULSanitized, true)
	return nil
}

// jsonNULSniffBytes 是缺省 Content-Type 时判定 JSON 的前看长度：只需跳过首部空白。
const jsonNULSniffBytes = 64

// bodyStorageLooksLikeJSON 按首字节判定 { 或 [，判定后把游标复位，不改写 body。
func bodyStorageLooksLikeJSON(storage BodyStorage) bool {
	if _, err := storage.Seek(0, io.SeekStart); err != nil {
		return false
	}
	buffer := make([]byte, jsonNULSniffBytes)
	n, err := storage.Read(buffer)
	if _, seekErr := storage.Seek(0, io.SeekStart); seekErr != nil {
		return false
	}
	if err != nil && err != io.EOF {
		return false
	}
	for _, value := range buffer[:n] {
		switch value {
		case ' ', '\t', '\n', '\r':
			continue
		case '{', '[':
			return true
		default:
			return false
		}
	}
	return false
}

func JSONRequestBodyWasSanitized(c *gin.Context) bool {
	return c != nil && GetContextKeyBool(c, constant.ContextKeyRequestBodyNULSanitized)
}

func isJSONHexDigit(value byte) bool {
	return (value >= '0' && value <= '9') ||
		(value >= 'a' && value <= 'f') ||
		(value >= 'A' && value <= 'F')
}
