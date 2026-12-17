package common

import (
	"encoding/base64"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
	"unsafe"

	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
)

const LocalLogContentLimit = 2048

func LocalLogPreview(content string) string {
	if DebugEnabled || len(content) <= LocalLogContentLimit {
		return content
	}
	end := LocalLogContentLimit
	validUTF8 := utf8.ValidString(content)
	if validUTF8 {
		for end > 0 && !utf8.RuneStart(content[end]) {
			end--
		}
		if end == 0 {
			// Defensive fallback: valid UTF-8 input should always have a rune start before the limit.
			SysLog(fmt.Sprintf("LocalLogPreview unexpected rune boundary fallback: content_length=%d limit=%d", len(content), LocalLogContentLimit))
			end = LocalLogContentLimit
		}
	}
	preview := content[:end]
	if !validUTF8 {
		preview = strings.ToValidUTF8(preview, "?")
		return fmt.Sprintf("%s... [truncated, contains invalid UTF-8, original_length=%d, limit=%d]", preview, len(content), LocalLogContentLimit)
	}
	return fmt.Sprintf("%s... [truncated, original_length=%d, limit=%d]", preview, len(content), LocalLogContentLimit)
}

// LocalUpstreamErrorMessageLimit 是拼进用户可见错误消息的上游响应体上限。
// 上游错误页可能达到 MB 级（Ollama 8MB、Dify 1MB），整段回显既占内存也把
// 内部堆栈、文件路径带进 API 响应。
const LocalUpstreamErrorMessageLimit = 512

const boundedPreviewMarkerReserve = 64

// LocalUpstreamErrorPreview 把上游错误体收敛成可安全回显的片段：
// 先按日志规则脱敏，再按字节上限截断（保留 UTF-8 边界），并标注原长度。
func LocalUpstreamErrorPreview(content string) string {
	content = strings.TrimSpace(content)
	content = MaskSensitiveInfo(content)
	if len(content) <= LocalUpstreamErrorMessageLimit {
		return content
	}
	originalLength := len(content)
	end := LocalUpstreamErrorMessageLimit
	for end > 0 && !utf8.RuneStart(content[end]) {
		end--
	}
	if end == 0 {
		end = LocalUpstreamErrorMessageLimit
	}
	return fmt.Sprintf("%s... [truncated, original_length=%d]", content[:end], originalLength)
}

func GetStringIfEmpty(str string, defaultValue string) string {
	if str == "" {
		return defaultValue
	}
	return str
}

// IsAutoGroup reports whether a group value denotes the reserved automatic
// group. The sentinel is case-insensitive at all request boundaries so
// "auto", "AUTO", and "Auto" cannot take different routing paths.
func IsAutoGroup(group string) bool {
	return strings.EqualFold(strings.TrimSpace(group), "auto")
}

func GetRandomString(length int) string {
	if length <= 0 {
		return ""
	}
	return randomStringFromCrypto(length)
}

func MapToJsonStr(m map[string]interface{}) string {
	bytes, err := Marshal(m)
	if err != nil {
		return ""
	}
	return string(bytes)
}

func StrToMap(str string) (map[string]interface{}, error) {
	m := make(map[string]interface{})
	err := Unmarshal([]byte(str), &m)
	if err != nil {
		return nil, err
	}
	return m, nil
}

func StrToJsonArray(str string) ([]interface{}, error) {
	var js []interface{}
	err := Unmarshal([]byte(str), &js)
	if err != nil {
		return nil, err
	}
	return js, nil
}

func IsJsonArray(str string) bool {
	var js []interface{}
	return Unmarshal([]byte(str), &js) == nil
}

func IsJsonObject(str string) bool {
	var js map[string]interface{}
	return Unmarshal([]byte(str), &js) == nil
}

func String2Int(str string) int {
	num, err := strconv.Atoi(str)
	if err != nil {
		return 0
	}
	return num
}

func StringsContains(strs []string, str string) bool {
	for _, s := range strs {
		if s == str {
			return true
		}
	}
	return false
}

// StringToByteSlice []byte only read, panic on append
func StringToByteSlice(s string) []byte {
	tmp1 := (*[2]uintptr)(unsafe.Pointer(&s))
	tmp2 := [3]uintptr{tmp1[0], tmp1[1], tmp1[1]}
	return *(*[]byte)(unsafe.Pointer(&tmp2))
}

func EncodeBase64(str string) string {
	return base64.StdEncoding.EncodeToString([]byte(str))
}

func GetJsonString(data any) string {
	if data == nil {
		return ""
	}
	b, _ := Marshal(data)
	return string(b)
}

// NormalizeBillingPreference clamps the billing preference to valid values.
func NormalizeBillingPreference(pref string) string {
	switch strings.TrimSpace(pref) {
	case "subscription_first", "wallet_first", "subscription_only", "wallet_only":
		return strings.TrimSpace(pref)
	default:
		return "subscription_first"
	}
}

// MaskEmail masks a user email to prevent PII leakage in logs
// Returns "***masked***" if email is empty, otherwise shows only the domain part
func MaskEmail(email string) string {
	if email == "" {
		return "***masked***"
	}

	// Find the @ symbol
	atIndex := strings.Index(email, "@")
	if atIndex == -1 {
		// No @ symbol found, return masked
		return "***masked***"
	}

	// Return only the domain part with @ symbol
	return "***@" + email[atIndex+1:]
}

// MaskSensitiveInfo moved to the conversion kit (kitutil) because the error
// types that need it live there and the kit must not import host packages.
func MaskSensitiveInfo(str string) string {
	return kitutil.MaskSensitiveInfo(str)
}

// MaskURLCredentials 只脱敏 URL 中的凭据部分（userinfo 与全部 query 值），
// 保留 scheme、host 和 path。
//
// DEBUG 日志需要看清打到哪个上游端点，但 Vertex API-key 模式把渠道密钥放在
// query（?key=AIza...），用户配置的渠道也可能在 userinfo 里带账号密码。
// MaskSensitiveInfo 会把 host 与 path 一并抹掉，不适合这个用途。
func MaskURLCredentials(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return raw
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return MaskSensitiveInfo(raw)
	}
	if parsed.User != nil {
		parsed.User = url.User("***")
	}
	if parsed.RawQuery != "" {
		keys := make([]string, 0)
		for key := range parsed.Query() {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		masked := make([]string, 0, len(keys))
		for _, key := range keys {
			masked = append(masked, key+"=***")
		}
		parsed.RawQuery = strings.Join(masked, "&")
	}
	parsed.Fragment = ""
	return parsed.String()
}
