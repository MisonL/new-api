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

// jsonNULSanitizingReader replaces NUL characters in a JSON request body with
// U+FFFD before the body is decoded or replayed to an upstream channel. It
// handles both raw NUL bytes and the JSON escape \u0000. A backslash escaped
// literal (\\u0000) remains literal text.
type jsonNULSanitizingReader struct {
	source        io.Reader
	output        []byte
	slashRun      []byte
	unicodeEscape []byte
	eof           bool
	err           error
}

func newJSONNULSanitizingReader(source io.Reader) io.Reader {
	return &jsonNULSanitizingReader{source: source}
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
	containsNUL, scanErr := jsonRequestBodyContainsNUL(source)
	_ = source.Close()
	if scanErr == nil {
		if _, seekErr := storage.Seek(0, io.SeekStart); seekErr != nil {
			return seekErr
		}
	} else {
		return scanErr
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
	newStorage, err := CreateBodyStorageFromReader(
		newJSONNULSanitizingReader(source),
		storage.Size(),
		defaultRequestBodyMaxBytes(),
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

func jsonRequestBodyContainsNUL(source io.Reader) (bool, error) {
	reader := bufio.NewReaderSize(source, 32*1024)
	slashRun := 0
	for {
		current, err := reader.ReadByte()
		if err == io.EOF {
			return false, nil
		}
		if err != nil {
			return false, err
		}

		if slashRun > 0 {
			switch current {
			case '\\':
				slashRun++
				continue
			case 'u':
				digits := make([]byte, 4)
				if _, err := io.ReadFull(reader, digits); err != nil {
					return false, nil
				}
				if slashRun%2 == 1 && isJSONZeroEscape(digits) {
					return true, nil
				}
				slashRun = 0
				continue
			}
			slashRun = 0
		}
		if current == '\\' {
			slashRun = 1
			continue
		}
		if current == 0 {
			return true, nil
		}
	}
}

func (r *jsonNULSanitizingReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for len(r.output) == 0 && !r.eof && r.err == nil {
		buffer := make([]byte, 32*1024)
		n, err := r.source.Read(buffer)
		if n > 0 {
			r.consume(buffer[:n])
		}
		switch err {
		case nil:
		case io.EOF:
			r.finish()
			r.eof = true
		default:
			r.err = err
		}
	}

	if len(r.output) > 0 {
		n := copy(p, r.output)
		r.output = r.output[n:]
		return n, nil
	}
	if r.err != nil {
		return 0, r.err
	}
	return 0, io.EOF
}

func (r *jsonNULSanitizingReader) consume(data []byte) {
	for _, current := range data {
		if len(r.unicodeEscape) > 0 {
			r.consumeUnicodeEscapeByte(current)
			continue
		}
		if len(r.slashRun) > 0 {
			r.consumeAfterSlashRun(current)
			continue
		}
		r.consumePlainByte(current)
	}
}

func (r *jsonNULSanitizingReader) consumeUnicodeEscapeByte(current byte) {
	r.unicodeEscape = append(r.unicodeEscape, current)
	if len(r.unicodeEscape) < 5 {
		if !isJSONHexDigit(current) {
			r.flushPendingEscape()
			r.consumePlainByte(current)
		}
		return
	}

	if isJSONZeroEscape(r.unicodeEscape[1:]) && len(r.slashRun)%2 == 1 {
		r.emit(r.slashRun[:len(r.slashRun)-1])
		r.emitString(jsonNULReplacement)
	} else {
		r.emit(r.slashRun)
		r.emit(r.unicodeEscape)
	}
	r.slashRun = nil
	r.unicodeEscape = nil
}

func (r *jsonNULSanitizingReader) consumeAfterSlashRun(current byte) {
	if current == '\\' {
		r.slashRun = append(r.slashRun, current)
		return
	}
	if current == 'u' {
		r.unicodeEscape = []byte{'u'}
		return
	}

	r.emit(r.slashRun)
	r.slashRun = nil
	r.consumePlainByte(current)
}

func (r *jsonNULSanitizingReader) consumePlainByte(current byte) {
	if current == '\\' {
		r.slashRun = []byte{'\\'}
		return
	}
	if current == 0 {
		r.emitString(jsonNULReplacementRune)
		return
	}
	r.output = append(r.output, current)
}

func (r *jsonNULSanitizingReader) flushPendingEscape() {
	r.emit(r.slashRun)
	r.emit(r.unicodeEscape)
	r.slashRun = nil
	r.unicodeEscape = nil
}

func (r *jsonNULSanitizingReader) finish() {
	if len(r.unicodeEscape) > 0 {
		r.flushPendingEscape()
	}
	if len(r.slashRun) > 0 {
		r.emit(r.slashRun)
		r.slashRun = nil
	}
}

func (r *jsonNULSanitizingReader) emit(data []byte) {
	r.output = append(r.output, data...)
}

func (r *jsonNULSanitizingReader) emitString(value string) {
	r.output = append(r.output, value...)
}

func isJSONHexDigit(value byte) bool {
	return (value >= '0' && value <= '9') ||
		(value >= 'a' && value <= 'f') ||
		(value >= 'A' && value <= 'F')
}

func isJSONZeroEscape(value []byte) bool {
	return len(value) == 4 && bytes.Equal(value, []byte{'0', '0', '0', '0'})
}

func isJSONRequestContentType(contentType string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(contentType)), "application/json")
}
