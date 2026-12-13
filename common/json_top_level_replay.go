package common

import (
	"bufio"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"sync"
)

const maxTopLevelJSONStringCaptureBytes = 64 * 1024

var ErrTopLevelJSONStringNotFound = errors.New("top-level JSON string field not found")

// TopLevelJSONStringLocation identifies the complete JSON string token for a
// field in a top-level JSON object. End is exclusive.
type TopLevelJSONStringLocation struct {
	Start int64
	End   int64
	Value string
}

// LocateTopLevelJSONString scans a JSON object without materializing nested
// values and returns the final occurrence of a top-level string field.
//
// 实现基于 jsontext 流式解码（ReadToken/PeekKind/SkipValue/ReadValue），不再
// 逐字节手写扫描；计费与回放链路要求与旧实现逐值等价（见
// json_top_level_replay_test.go 的对照测试）。与旧实现的两处已知差异：
//  1. 嵌套深度上限从 1000 放宽到 jsontext 默认的 10000（两者都拒绝病态深度）；
//  2. 键比较沿用旧实现的 64KB 捕获上限语义：解码后长度超过
//     maxTopLevelJSONStringCaptureBytes 的键按不匹配处理。
//
// 保留旧 jsonTopLevelScanner 供 responses_request_metadata*.go 使用。
func LocateTopLevelJSONString(source io.ReadSeeker, field string) (TopLevelJSONStringLocation, error) {
	if source == nil {
		return TopLevelJSONStringLocation{}, errors.New("JSON source is required")
	}
	field = strings.TrimSpace(field)
	if field == "" {
		return TopLevelJSONStringLocation{}, errors.New("JSON field is required")
	}
	if _, err := source.Seek(0, io.SeekStart); err != nil {
		return TopLevelJSONStringLocation{}, fmt.Errorf("reset JSON source: %w", err)
	}
	defer func() {
		_, _ = source.Seek(0, io.SeekStart)
	}()

	// common.NewJsonTextDecoder 同时开启 AllowInvalidUTF8 与 AllowDuplicateNames：
	// 前者对齐旧实现的字节级宽容，后者是下方 last-wins 键语义的前提
	// （jsontext 默认拒绝重复键）。
	decoder := NewJsonTextDecoder(source)

	root, err := decoder.ReadToken()
	if err != nil {
		return TopLevelJSONStringLocation{}, fmt.Errorf("read JSON root: %w", err)
	}
	if root.Kind() != '{' {
		return TopLevelJSONStringLocation{}, errors.New("JSON root must be an object")
	}

	var location TopLevelJSONStringLocation
	found := false
	lastTargetWasNonString := false
	for {
		token, err := decoder.ReadToken()
		if err != nil {
			return TopLevelJSONStringLocation{}, fmt.Errorf("read JSON object field: %w", err)
		}
		if token.Kind() == '}' {
			break
		}
		if token.Kind() != '"' {
			return TopLevelJSONStringLocation{}, errors.New("JSON object field name must be a string")
		}
		key := token.String()
		// 键名必须与结构化解码同口径（大小写折叠）：jsonv2 开着
		// MatchCaseInsensitiveNames，"Model" 同样会被 model 字段接收，
		// 这里若只认精确大小写，定位到的就不是真正生效的那个值，
		// 透传体重写会改错位置，上游拿到的模型名与计费依据分叉。
		// 键长上限仍按「解码后长度」判定，与旧实现的 raw 字节口径只对
		// 转义形态的同义键有差异。
		matches := len(key) <= maxTopLevelJSONStringCaptureBytes && strings.EqualFold(key, field)

		if matches && decoder.PeekKind() == '"' {
			// ReadValue 返回输入中的精确字节（保留 \uXXXX 等转义原样）；
			// 该切片只在下一次 Peek/Read/Skip 前有效，必须当场消费——
			// 这里立即用 Unmarshal 解码出 Value，只保留偏移。
			raw, err := decoder.ReadValue()
			if err != nil {
				return TopLevelJSONStringLocation{}, fmt.Errorf("read top-level JSON field %q: %w", field, err)
			}
			end := decoder.InputOffset()
			if len(raw) > maxTopLevelJSONStringCaptureBytes+2 {
				return TopLevelJSONStringLocation{}, fmt.Errorf("top-level JSON field %q exceeds %d bytes", field, maxTopLevelJSONStringCaptureBytes)
			}
			var value string
			if err := Unmarshal(raw, &value); err != nil {
				return TopLevelJSONStringLocation{}, fmt.Errorf("decode JSON string: %w", err)
			}
			location = TopLevelJSONStringLocation{
				Start: end - int64(len(raw)),
				End:   end,
				Value: value,
			}
			found = true
			lastTargetWasNonString = false
			continue
		}

		if err := decoder.SkipValue(); err != nil {
			if matches {
				return TopLevelJSONStringLocation{}, fmt.Errorf("skip top-level JSON field %q: %w", field, err)
			}
			return TopLevelJSONStringLocation{}, fmt.Errorf("skip JSON object field value: %w", err)
		}
		if matches {
			// 顶层目标键的最后一次出现是非字符串值：与旧实现一致，
			// 最终报 "must be a string" 而不是 NotFound。
			found = false
			lastTargetWasNonString = true
		}
	}

	// 根值之后只允许空白；旧实现对任意非空白尾随字节报
	// "JSON contains trailing content"，对 IO 错误原样包装。
	if _, err := decoder.ReadToken(); !errors.Is(err, io.EOF) {
		var syntaxErr *jsontext.SyntacticError
		if err == nil || errors.As(err, &syntaxErr) {
			return TopLevelJSONStringLocation{}, errors.New("JSON contains trailing content")
		}
		return TopLevelJSONStringLocation{}, fmt.Errorf("read trailing JSON content: %w", err)
	}
	if lastTargetWasNonString {
		return TopLevelJSONStringLocation{}, fmt.Errorf("top-level JSON field %q must be a string", field)
	}
	if !found {
		return TopLevelJSONStringLocation{}, fmt.Errorf("%w: %s", ErrTopLevelJSONStringNotFound, field)
	}
	return location, nil
}

// SizedReader bounds a reader to an explicit byte size and exposes that size to
// relay callers that need a deterministic upstream Content-Length.
type SizedReader struct {
	source    io.Reader
	remaining int64
	size      int64
}

const maxReplayReaderEmptyReads = 100

func NewSizedReader(source io.ReadSeeker, size int64) (*SizedReader, error) {
	if source == nil {
		return nil, errors.New("sized reader source is required")
	}
	if size < 0 {
		return nil, errors.New("sized reader size must not be negative")
	}
	if _, err := source.Seek(0, io.SeekStart); err != nil {
		return nil, fmt.Errorf("reset sized reader source: %w", err)
	}
	return &SizedReader{source: source, remaining: size, size: size}, nil
}

func (r *SizedReader) Read(p []byte) (int, error) {
	if r == nil || r.remaining <= 0 {
		return 0, io.EOF
	}
	if len(p) == 0 {
		return 0, nil
	}
	if int64(len(p)) > r.remaining {
		p = p[:r.remaining]
	}
	n, err := readReplaySource(r.source, p)
	if n > 0 {
		r.remaining -= int64(n)
		return n, nil
	}
	if err == io.EOF {
		return 0, io.ErrUnexpectedEOF
	}
	return n, err
}

func (r *SizedReader) ContentLength() int64 {
	if r == nil {
		return -1
	}
	return r.size
}

// TopLevelJSONStringReplacementReader replays a source body while replacing
// exactly one complete top-level JSON string token. It never buffers the body.
type TopLevelJSONStringReplacementReader struct {
	source          io.ReadSeeker
	location        TopLevelJSONStringLocation
	replacement     []byte
	prefixRemaining int64
	suffixRemaining int64
	replacementPos  int
	phase           topLevelJSONStringReplayPhase
	contentLength   int64
}

type topLevelJSONStringReplayPhase uint8

const (
	topLevelJSONStringReplayPrefix topLevelJSONStringReplayPhase = iota
	topLevelJSONStringReplayReplacement
	topLevelJSONStringReplaySuffix
	topLevelJSONStringReplayDone
)

func NewTopLevelJSONStringReplacementReader(source io.ReadSeeker, sourceSize int64, location TopLevelJSONStringLocation, replacement string) (*TopLevelJSONStringReplacementReader, error) {
	if source == nil {
		return nil, errors.New("JSON replacement source is required")
	}
	if sourceSize < 0 {
		return nil, errors.New("JSON replacement source size must not be negative")
	}
	if location.Start < 0 || location.End <= location.Start || location.End > sourceSize {
		return nil, errors.New("invalid top-level JSON string location")
	}
	replacementJSON, err := Marshal(replacement)
	if err != nil {
		return nil, fmt.Errorf("encode replacement JSON string: %w", err)
	}
	originalSize := location.End - location.Start
	if int64(len(replacementJSON)) > math.MaxInt64-(sourceSize-originalSize) {
		return nil, errors.New("replacement JSON body size overflows int64")
	}
	if _, err := source.Seek(0, io.SeekStart); err != nil {
		return nil, fmt.Errorf("reset JSON replacement source: %w", err)
	}
	return &TopLevelJSONStringReplacementReader{
		source:          source,
		location:        location,
		replacement:     replacementJSON,
		prefixRemaining: location.Start,
		suffixRemaining: sourceSize - location.End,
		phase:           topLevelJSONStringReplayPrefix,
		contentLength:   sourceSize - originalSize + int64(len(replacementJSON)),
	}, nil
}

func (r *TopLevelJSONStringReplacementReader) Read(p []byte) (int, error) {
	if r == nil || r.phase == topLevelJSONStringReplayDone {
		return 0, io.EOF
	}
	if len(p) == 0 {
		return 0, nil
	}

	for {
		switch r.phase {
		case topLevelJSONStringReplayPrefix:
			if r.prefixRemaining == 0 {
				if _, err := r.source.Seek(r.location.End, io.SeekStart); err != nil {
					return 0, fmt.Errorf("seek JSON replacement suffix: %w", err)
				}
				r.phase = topLevelJSONStringReplayReplacement
				continue
			}
			n, err := readBounded(r.source, p, &r.prefixRemaining)
			if n > 0 {
				return n, nil
			}
			return 0, err
		case topLevelJSONStringReplayReplacement:
			if r.replacementPos >= len(r.replacement) {
				r.phase = topLevelJSONStringReplaySuffix
				continue
			}
			n := copy(p, r.replacement[r.replacementPos:])
			r.replacementPos += n
			return n, nil
		case topLevelJSONStringReplaySuffix:
			if r.suffixRemaining == 0 {
				r.phase = topLevelJSONStringReplayDone
				continue
			}
			n, err := readBounded(r.source, p, &r.suffixRemaining)
			if n > 0 {
				return n, nil
			}
			return 0, err
		default:
			return 0, io.EOF
		}
	}
}

func (r *TopLevelJSONStringReplacementReader) ContentLength() int64 {
	if r == nil {
		return -1
	}
	return r.contentLength
}

func readBounded(source io.Reader, target []byte, remaining *int64) (int, error) {
	if remaining == nil || *remaining <= 0 {
		return 0, io.EOF
	}
	if int64(len(target)) > *remaining {
		target = target[:*remaining]
	}
	n, err := readReplaySource(source, target)
	if n > 0 {
		*remaining -= int64(n)
		return n, nil
	}
	if err == io.EOF {
		return 0, io.ErrUnexpectedEOF
	}
	return n, err
}

func readReplaySource(source io.Reader, target []byte) (int, error) {
	for attempts := 0; attempts < maxReplayReaderEmptyReads; attempts++ {
		n, err := source.Read(target)
		if n > 0 || err != nil {
			return n, err
		}
	}
	return 0, io.ErrNoProgress
}

type jsonTopLevelScanner struct {
	reader *bufio.Reader
	offset int64
}

// jsonTopLevelReaderPool 复用 64KB 的 bufio 缓冲：扫描器每次调用新建缓冲是
// 元数据扫描里最大的一笔常驻分配（~54KB/请求）。池化只服务生产路径
// （ScanResponsesRequestMetadata 完成后 release），测试里的扫描器不归还，
// 由 GC 正常回收，不影响正确性。
var jsonTopLevelReaderPool = sync.Pool{
	New: func() any { return bufio.NewReaderSize(nil, 64*1024) },
}

func newJSONTopLevelScanner(source io.Reader) *jsonTopLevelScanner {
	reader := jsonTopLevelReaderPool.Get().(*bufio.Reader)
	reader.Reset(source)
	return &jsonTopLevelScanner{reader: reader}
}

// release 归还池化缓冲；调用后 scanner 不可再使用。
func (s *jsonTopLevelScanner) release() {
	if s.reader == nil {
		return
	}
	s.reader.Reset(nil)
	jsonTopLevelReaderPool.Put(s.reader)
	s.reader = nil
}

func (s *jsonTopLevelScanner) readByte() (byte, error) {
	b, err := s.reader.ReadByte()
	if err == nil {
		s.offset++
	}
	return b, err
}

func (s *jsonTopLevelScanner) peekByte() (byte, error) {
	value, err := s.reader.Peek(1)
	if err != nil {
		return 0, err
	}
	return value[0], nil
}

func (s *jsonTopLevelScanner) nextNonWhitespace() (byte, error) {
	for {
		b, err := s.readByte()
		if err != nil {
			return 0, err
		}
		if !isJSONWhitespace(b) {
			return b, nil
		}
	}
}

func (s *jsonTopLevelScanner) expectEOF() error {
	for {
		b, err := s.readByte()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read trailing JSON content: %w", err)
		}
		if !isJSONWhitespace(b) {
			return errors.New("JSON contains trailing content")
		}
	}
}

func (s *jsonTopLevelScanner) readJSONString(captureLimit int) (string, bool, error) {
	var raw []byte
	captured := captureLimit > 0
	if captured {
		raw = append(raw, '"')
	}
	appendCaptured := func(b byte) {
		if !captured {
			return
		}
		if len(raw) >= captureLimit+2 {
			captured = false
			raw = nil
			return
		}
		raw = append(raw, b)
	}
	// 分块扫描：ReadSlice 一次取到缓冲内的下一个引号，逐字节校验与转义处理
	// 在块内顺序完成。除跨块边界（反斜杠恰在块尾 / \u 十六进制跨块）外
	// 不再走 bufio.ReadByte——该函数此前占据元数据扫描 ~80% 的 CPU。
	for {
		chunk, err := s.reader.ReadSlice('"')
		s.offset += int64(len(chunk))
		position := 0
		for position < len(chunk) {
			b := chunk[position]
			if b < 0x20 {
				return "", false, errors.New("JSON string contains control character")
			}
			appendCaptured(b)
			if b == '"' {
				if !captured {
					return "", false, nil
				}
				var value string
				if decodeErr := Unmarshal(raw, &value); decodeErr != nil {
					return "", false, fmt.Errorf("decode JSON string: %w", decodeErr)
				}
				return value, true, nil
			}
			if b != '\\' {
				position++
				continue
			}
			// 转义字符：优先取块内下一个字节；反斜杠恰在块尾时（仅满缓冲
			// 可能出现）回退到 readByte。
			var escape byte
			if position+1 < len(chunk) {
				escape = chunk[position+1]
				position += 2
			} else {
				readEscape, readErr := s.readByte()
				if readErr != nil {
					return "", false, fmt.Errorf("read JSON string escape: %w", readErr)
				}
				escape = readEscape
				position = len(chunk)
			}
			appendCaptured(escape)
			switch escape {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
			case 'u':
				for index := 0; index < 4; index++ {
					var hex byte
					if position < len(chunk) {
						hex = chunk[position]
						position++
					} else {
						readHex, readErr := s.readByte()
						if readErr != nil {
							return "", false, fmt.Errorf("read JSON unicode escape: %w", readErr)
						}
						hex = readHex
					}
					if !isJSONHex(hex) {
						return "", false, errors.New("invalid JSON unicode escape")
					}
					appendCaptured(hex)
				}
			default:
				return "", false, errors.New("invalid JSON string escape")
			}
		}
		// 块内未遇到终止引号：满缓冲或「引号被当作转义字符消费」时继续；
		// 其余读错误表示字符串未闭合。
		if err == nil || err == bufio.ErrBufferFull {
			continue
		}
		return "", false, fmt.Errorf("read JSON string: %w", err)
	}
}

func (s *jsonTopLevelScanner) skipValue(first byte, depth int) error {
	if depth > 1000 {
		return errors.New("JSON nesting depth exceeds 1000")
	}
	switch first {
	case '{':
		return s.skipObject(depth + 1)
	case '[':
		return s.skipArray(depth + 1)
	case '"':
		_, _, err := s.readJSONString(0)
		return err
	case 't':
		return s.expectLiteral("rue")
	case 'f':
		return s.expectLiteral("alse")
	case 'n':
		return s.expectLiteral("ull")
	case '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		return s.skipNumber(first)
	default:
		return errors.New("invalid JSON value")
	}
}

func (s *jsonTopLevelScanner) skipObject(depth int) error {
	next, err := s.nextNonWhitespace()
	if err != nil {
		return err
	}
	if next == '}' {
		return nil
	}
	for {
		if next != '"' {
			return errors.New("JSON object field name must be a string")
		}
		if _, _, err := s.readJSONString(0); err != nil {
			return err
		}
		next, err = s.nextNonWhitespace()
		if err != nil {
			return err
		}
		if next != ':' {
			return errors.New("JSON object field is missing colon")
		}
		next, err = s.nextNonWhitespace()
		if err != nil {
			return err
		}
		if err := s.skipValue(next, depth); err != nil {
			return err
		}
		next, err = s.nextNonWhitespace()
		if err != nil {
			return err
		}
		switch next {
		case ',':
			next, err = s.nextNonWhitespace()
			if err != nil {
				return err
			}
			if next == '}' {
				return errors.New("JSON object cannot end after comma")
			}
		case '}':
			return nil
		default:
			return errors.New("JSON object field is missing comma")
		}
	}
}

func (s *jsonTopLevelScanner) skipArray(depth int) error {
	next, err := s.nextNonWhitespace()
	if err != nil {
		return err
	}
	if next == ']' {
		return nil
	}
	for {
		if err := s.skipValue(next, depth); err != nil {
			return err
		}
		next, err = s.nextNonWhitespace()
		if err != nil {
			return err
		}
		switch next {
		case ',':
			next, err = s.nextNonWhitespace()
			if err != nil {
				return err
			}
		case ']':
			return nil
		default:
			return errors.New("JSON array value is missing comma")
		}
	}
}

func (s *jsonTopLevelScanner) expectLiteral(suffix string) error {
	for _, expected := range suffix {
		actual, err := s.readByte()
		if err != nil {
			return err
		}
		if actual != byte(expected) {
			return errors.New("invalid JSON literal")
		}
	}
	return nil
}

func (s *jsonTopLevelScanner) skipNumber(first byte) error {
	if first == '-' {
		next, err := s.readByte()
		if err != nil {
			return err
		}
		if next < '0' || next > '9' {
			return errors.New("invalid JSON number")
		}
		first = next
	}
	if first == '0' {
		next, err := s.peekByte()
		if err == nil && next >= '0' && next <= '9' {
			return errors.New("invalid JSON number leading zero")
		}
	} else {
		for {
			next, err := s.peekByte()
			if err != nil || next < '0' || next > '9' {
				break
			}
			_, _ = s.readByte()
		}
	}
	if next, err := s.peekByte(); err == nil && next == '.' {
		_, _ = s.readByte()
		digit, err := s.readByte()
		if err != nil {
			return err
		}
		if digit < '0' || digit > '9' {
			return errors.New("invalid JSON number fraction")
		}
		for {
			next, err := s.peekByte()
			if err != nil || next < '0' || next > '9' {
				break
			}
			_, _ = s.readByte()
		}
	}
	if next, err := s.peekByte(); err == nil && (next == 'e' || next == 'E') {
		_, _ = s.readByte()
		if sign, err := s.peekByte(); err == nil && (sign == '+' || sign == '-') {
			_, _ = s.readByte()
		}
		digit, err := s.readByte()
		if err != nil {
			return err
		}
		if digit < '0' || digit > '9' {
			return errors.New("invalid JSON number exponent")
		}
		for {
			next, err := s.peekByte()
			if err != nil || next < '0' || next > '9' {
				break
			}
			_, _ = s.readByte()
		}
	}
	if next, err := s.peekByte(); err == nil && !isJSONValueDelimiter(next) {
		return errors.New("invalid JSON number terminator")
	}
	return nil
}

func isJSONWhitespace(value byte) bool {
	return value == ' ' || value == '\n' || value == '\r' || value == '\t'
}

func isJSONHex(value byte) bool {
	return (value >= '0' && value <= '9') || (value >= 'a' && value <= 'f') || (value >= 'A' && value <= 'F')
}

func isJSONValueDelimiter(value byte) bool {
	return isJSONWhitespace(value) || value == ',' || value == ']' || value == '}'
}
