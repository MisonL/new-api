package common

import (
	"errors"
	"fmt"
	"io"
)

// ErrTopLevelProbeRootNotObject 表示顶层探测的根值不是对象。调用方据此映射
// 自己的用户可见文案，common 不猜业务措辞。
var ErrTopLevelProbeRootNotObject = errors.New("top-level JSON probe: root is not an object")

// ErrTopLevelProbeTrailingContent 表示根值之后出现非空白内容。
var ErrTopLevelProbeTrailingContent = errors.New("top-level JSON probe: trailing content")

// ProbeTopLevelStringFields 在顶层对象里按 last-wins 采集指定键的字符串值，
// 其余值只做结构性跳过。
//
// 与基于 jsontext 的等价实现（LocateTopLevelJSONString 那一路）相比，这里的
// 差别只有一处，也是它存在的理由：跳过非目标值时不做逐 rune 的 UTF-8 校验。
// jsontext 的 SkipValue 走 consumeString，会对被跳过的整段内容逐 rune 解码，
// 1.4MB 中文请求体上实测占到流式窗口 CPU 的 4.15%；而这些字节随后会被真正的
// 结构化解码再读一遍，这里的校验纯属重复。
//
// 目标键的值仍然完整解码（含转义展开与非法 UTF-8 替换为 U+FFFD），因为调用方
// 要用它做选路与计费；键与目标值共用 maxTopLevelJSONStringCaptureBytes 上限，
// 超限报错而不是静默丢值——模型名超过 64KB 只可能是畸形请求。
//
// 结构性契约保持不变：根必须是对象；目标键的值必须是字符串或 null（null 记为
// 空串并覆盖前值）；根值之后只允许空白；重复键后者生效；嵌套深度上限 1000
// （扫描器统一口径，超过即报错，不做静默降级）。
func ProbeTopLevelStringFields(source io.Reader, fields []string) (map[string]string, error) {
	if source == nil {
		return nil, errors.New("JSON source is required")
	}
	wanted := make(map[string]struct{}, len(fields))
	for _, field := range fields {
		if field != "" {
			wanted[field] = struct{}{}
		}
	}

	values := make(map[string]string, len(wanted))
	scanner := newJSONTopLevelScanner(source)
	defer scanner.release()

	first, err := scanner.nextNonWhitespace()
	if err != nil {
		return nil, fmt.Errorf("read JSON root: %w", err)
	}
	if first != '{' {
		return nil, ErrTopLevelProbeRootNotObject
	}

	next, err := scanner.nextNonWhitespace()
	if err != nil {
		return nil, fmt.Errorf("read JSON object field: %w", err)
	}
	if next != '}' {
		for {
			if next != '"' {
				return nil, errors.New("JSON object field name must be a string")
			}
			key, captured, err := scanner.readJSONString(maxTopLevelJSONStringCaptureBytes)
			if err != nil {
				return nil, fmt.Errorf("read JSON object field name: %w", err)
			}
			separator, err := scanner.nextNonWhitespace()
			if err != nil {
				return nil, fmt.Errorf("read JSON field separator: %w", err)
			}
			if separator != ':' {
				return nil, errors.New("JSON field is missing colon")
			}
			value, err := scanner.nextNonWhitespace()
			if err != nil {
				return nil, fmt.Errorf("read JSON field value: %w", err)
			}

			_, isTarget := wanted[key]
			switch {
			case !captured:
				return nil, fmt.Errorf("JSON field %q name exceeds %d bytes", key, maxTopLevelJSONStringCaptureBytes)
			case !isTarget:
				if err := scanner.skipValue(value, 1); err != nil {
					return nil, fmt.Errorf("skip JSON field value: %w", err)
				}
			case value == 'n':
				if err := scanner.expectLiteral("ull"); err != nil {
					return nil, fmt.Errorf("read JSON field %q: %w", key, err)
				}
				values[key] = ""
			case value == '"':
				target, targetCaptured, err := scanner.readJSONString(maxTopLevelJSONStringCaptureBytes)
				if err != nil {
					return nil, fmt.Errorf("read JSON field %q: %w", key, err)
				}
				if !targetCaptured {
					return nil, fmt.Errorf("JSON field %q exceeds %d bytes", key, maxTopLevelJSONStringCaptureBytes)
				}
				values[key] = target
			default:
				return nil, fmt.Errorf("field %s must be a string", key)
			}

			next, err = scanner.nextNonWhitespace()
			if err != nil {
				return nil, fmt.Errorf("read JSON field delimiter: %w", err)
			}
			switch next {
			case ',':
				next, err = scanner.nextNonWhitespace()
				if err != nil {
					return nil, fmt.Errorf("read next JSON field: %w", err)
				}
			case '}':
				if err := scanner.expectEOF(); err != nil {
					return nil, ErrTopLevelProbeTrailingContent
				}
				return values, nil
			default:
				return nil, errors.New("JSON field is missing comma")
			}
		}
	}

	if err := scanner.expectEOF(); err != nil {
		return nil, ErrTopLevelProbeTrailingContent
	}
	return values, nil
}
