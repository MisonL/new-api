package common

import (
	"errors"
	"fmt"
	"io"
	"strings"
)

// ErrTopLevelProbeRootNotObject 表示顶层探测的根值不是对象。调用方据此映射
// 自己的用户可见文案，common 不猜业务措辞。
var ErrTopLevelProbeRootNotObject = errors.New("top-level JSON probe: root is not an object")

// ErrTopLevelProbeTrailingContent 表示根值之后出现非空白内容。
var ErrTopLevelProbeTrailingContent = errors.New("top-level JSON probe: trailing content")

// ErrTopLevelProbeAmbiguousField 表示同一个目标键在顶层对象里出现多次，包含
// 只有大小写不同的变体（例如 {"model":"a","Model":"b"}）。
//
// 这类请求体对网关是有歧义的：结构化解码按 MatchCaseInsensitiveNames +
// AllowDuplicateNames 取最后一次出现，字节级探测无论选哪一次都是在替客户端
// 猜意图。历史缺陷正是两条链路口径不一致造成的——探测按精确大小写命中
// {"model":"cheap","Model":"gpt-5"} 里的 cheap 用于选渠与计价，解码却拿到
// gpt-5 送往上游，于是分组越权与计费错配同时成立。宁可显式拒绝，也不让
// 探测值与真正生效的解码值分叉。
var ErrTopLevelProbeAmbiguousField = errors.New("top-level JSON probe: duplicate target field")

// matchTopLevelProbeField 按与结构化解码相同的口径判定键名是否命中目标字段：
// strings.EqualFold 与 encoding/json/v2 的 MatchCaseInsensitiveNames 一致，
// 都是 Unicode 简单大小写折叠，不是仅 ASCII 小写化。
func matchTopLevelProbeField(targets []string, key string) (string, bool) {
	for _, target := range targets {
		if strings.EqualFold(key, target) {
			return target, true
		}
	}
	return "", false
}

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
// 结构性契约：根必须是对象；目标键的值必须是字符串或 null（null 记为空串并覆盖
// 前值）；根值之后只允许空白；嵌套深度上限 1000（扫描器统一口径，超过即报错，
// 不做静默降级）。键名匹配与结构化解码同口径：大小写折叠；同一个目标键出现多次
// 时按 ErrTopLevelProbeAmbiguousField 报错，不静默取值。
func ProbeTopLevelStringFields(source io.Reader, fields []string) (map[string]string, error) {
	if source == nil {
		return nil, errors.New("JSON source is required")
	}
	targets := make([]string, 0, len(fields))
	for _, field := range fields {
		if field == "" {
			continue
		}
		if _, duplicated := matchTopLevelProbeField(targets, field); duplicated {
			continue
		}
		targets = append(targets, field)
	}

	values := make(map[string]string, len(targets))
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

			target, isTarget := matchTopLevelProbeField(targets, key)
			if isTarget {
				if _, seen := values[target]; seen {
					return nil, fmt.Errorf("%w: %q", ErrTopLevelProbeAmbiguousField, target)
				}
			}
			switch {
			case !captured:
				return nil, fmt.Errorf("JSON field %q name exceeds %d bytes", key, maxTopLevelJSONStringCaptureBytes)
			case !isTarget:
				if err := scanner.skipValue(value, 1); err != nil {
					return nil, fmt.Errorf("skip JSON field value: %w", err)
				}
			case value == 'n':
				if err := scanner.expectLiteral("ull"); err != nil {
					return nil, fmt.Errorf("read JSON field %q: %w", target, err)
				}
				values[target] = ""
			case value == '"':
				capturedValue, targetCaptured, err := scanner.readJSONString(maxTopLevelJSONStringCaptureBytes)
				if err != nil {
					return nil, fmt.Errorf("read JSON field %q: %w", target, err)
				}
				if !targetCaptured {
					return nil, fmt.Errorf("JSON field %q exceeds %d bytes", target, maxTopLevelJSONStringCaptureBytes)
				}
				values[target] = capturedValue
			default:
				return nil, fmt.Errorf("field %s must be a string", target)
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
