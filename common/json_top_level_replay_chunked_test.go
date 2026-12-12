package common

import (
	"bytes"
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// referenceReadJSONString 是分块实现替换前的逐字节版本（原样保留作差分参照）。
func referenceReadJSONString(scanner *jsonTopLevelScanner, captureLimit int) (string, bool, error) {
	var raw []byte
	captured := captureLimit > 0
	if captured {
		raw = append(raw, '"')
	}
	for {
		b, err := scanner.readByte()
		if err != nil {
			return "", false, fmt.Errorf("read JSON string: %w", err)
		}
		if b < 0x20 {
			return "", false, errJSONControlForReference
		}
		if captured {
			if len(raw) >= captureLimit+2 {
				captured = false
				raw = nil
			} else {
				raw = append(raw, b)
			}
		}
		if b == '"' {
			break
		}
		if b != '\\' {
			continue
		}
		escape, err := scanner.readByte()
		if err != nil {
			return "", false, fmt.Errorf("read JSON string escape: %w", err)
		}
		if captured {
			if len(raw) >= captureLimit+2 {
				captured = false
				raw = nil
			} else {
				raw = append(raw, escape)
			}
		}
		switch escape {
		case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
		case 'u':
			for index := 0; index < 4; index++ {
				hex, err := scanner.readByte()
				if err != nil {
					return "", false, fmt.Errorf("read JSON unicode escape: %w", err)
				}
				if !isJSONHex(hex) {
					return "", false, errJSONInvalidUnicodeForReference
				}
				if captured {
					if len(raw) >= captureLimit+2 {
						captured = false
						raw = nil
					} else {
						raw = append(raw, hex)
					}
				}
			}
		default:
			return "", false, errJSONInvalidEscapeForReference
		}
	}
	if !captured {
		return "", false, nil
	}
	var value string
	if err := Unmarshal(raw, &value); err != nil {
		return "", false, fmt.Errorf("decode JSON string: %w", err)
	}
	return value, true, nil
}

var (
	errJSONControlForReference        = fmt.Errorf("JSON string contains control character")
	errJSONInvalidUnicodeForReference = fmt.Errorf("invalid JSON unicode escape")
	errJSONInvalidEscapeForReference  = fmt.Errorf("invalid JSON string escape")
)

// 逐字节参照与分块实现在同一输入上的 (值, 捕获位, 错误文案, 偏移) 必须完全一致。
func requireSameJSONStringOutcome(t *testing.T, body []byte, captureLimit int) {
	t.Helper()
	referenceScanner := newJSONTopLevelScanner(bytes.NewReader(body))
	referenceValue, referenceCaptured, referenceErr := referenceReadJSONString(referenceScanner, captureLimit)

	chunkedScanner := newJSONTopLevelScanner(bytes.NewReader(body))
	chunkedValue, chunkedCaptured, chunkedErr := chunkedScanner.readJSONString(captureLimit)

	label := fmt.Sprintf("limit=%d bodyLen=%d", captureLimit, len(body))
	var wantErr, gotErr string
	if referenceErr != nil {
		wantErr = referenceErr.Error()
	}
	if chunkedErr != nil {
		gotErr = chunkedErr.Error()
	}
	require.Equal(t, wantErr, gotErr, "错误文案必须一致 %s", label)
	require.Equal(t, referenceValue, chunkedValue, "解码值必须一致 %s", label)
	require.Equal(t, referenceCaptured, chunkedCaptured, "捕获位必须一致 %s", label)
	require.Equal(t, referenceScanner.offset, chunkedScanner.offset, "偏移必须一致 %s", label)
}

func TestChunkedReadJSONStringMatchesReferenceOnCorpus(t *testing.T) {
	bodies := []string{
		`"simple"`,
		`""`,
		`"中文与 emoji 中文"`,
		`"escaped \" quote"`,
		`"backslash \\ at end"`,
		`"run \\\\ then quote\""`,
		`"\\\""`,
		`"tab\ttab"`,
		`"bad escape \q"`,
		`"short hex \u12"`,
		`"short hex \u12G4"`,
		"\"raw control \x01\"",
		`"unterminated`,
		`"unterminated with escape \`,
		`"unterminated unicode \u12`,
		`"trailing after" garbage`,
		``,
		`null`,
	}
	for _, body := range bodies {
		for _, limit := range []int{0, 4, 12, maxTopLevelJSONStringCaptureBytes} {
			requireSameJSONStringOutcome(t, []byte(body), limit)
		}
	}
}

// 随机语料：转义、引号、反斜杠串、控制字符、截断在各位置组合。
func TestChunkedReadJSONStringMatchesReferenceRandomized(t *testing.T) {
	rng := rand.New(rand.NewSource(20261212))
	alphabet := []string{
		"a", "中", "\\\"", "\\\\", "\\n", "\\u4e2d", "\\uD83D\\uDE00",
		"\\/", "\\b", "\\f", "\\r", "\\t", "\x01", "\\q", "\\u12", "\"",
	}
	for round := 0; round < 600; round++ {
		var sb strings.Builder
		sb.WriteByte('"')
		fragments := rng.Intn(12)
		for index := 0; index < fragments; index++ {
			sb.WriteString(alphabet[rng.Intn(len(alphabet))])
		}
		if rng.Intn(6) != 0 {
			sb.WriteByte('"')
		}
		body := []byte(sb.String())
		requireSameJSONStringOutcome(t, body, 0)
		requireSameJSONStringOutcome(t, body, 6)
	}
}

// 跨 64KB 缓冲边界的形状：反斜杠/引号/\\u 恰好落在边界附近。
func TestChunkedReadJSONStringMatchesReferenceAtBufferBoundary(t *testing.T) {
	const boundary = 64 * 1024
	patterns := []string{`\`, `中`, `\\`, `"`, `\"`}
	for _, pattern := range patterns {
		for delta := -3; delta <= 3; delta++ {
			padding := boundary + delta
			var sb strings.Builder
			sb.WriteByte('"')
			sb.WriteString(strings.Repeat("a", padding))
			sb.WriteString(pattern)
			sb.WriteString(strings.Repeat("b", 8))
			sb.WriteByte('"')
			body := []byte(sb.String())
			requireSameJSONStringOutcome(t, body, maxTopLevelJSONStringCaptureBytes)
			requireSameJSONStringOutcome(t, body, 0)
		}
	}
	// 长字符串捕获上限截断也要一致。
	long := `"` + strings.Repeat("x", maxTopLevelJSONStringCaptureBytes+10) + `"`
	requireSameJSONStringOutcome(t, []byte(long), maxTopLevelJSONStringCaptureBytes)
}
