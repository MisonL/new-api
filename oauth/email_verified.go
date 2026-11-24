package oauth

import (
	"strings"

	"github.com/tidwall/gjson"
)

func boolPointer(value bool) *bool {
	return &value
}

// ParseEmailVerifiedClaim 读取身份断言里顶层的 email_verified。
//
// 返回值是三种状态：nil 表示来源没有给出这个信号；true/false 是 IdP 的明确
// 断言。只接受布尔或字符串 "true"/"false"，其它形态（数字、任意字符串）都
// 按「没有信号」处理，避免把奇怪取值误读成已验证。
func ParseEmailVerifiedClaim(raw string) *bool {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	value := gjson.Get(raw, "email_verified")
	if !value.Exists() {
		return nil
	}
	return emailVerifiedFromClaimValue(value.Value())
}

// emailVerifiedFromClaimValue 供已经反序列化的 JSON 值复用同一判定。
func emailVerifiedFromClaimValue(value any) *bool {
	switch typed := value.(type) {
	case bool:
		return boolPointer(typed)
	case string:
		switch strings.ToLower(strings.TrimSpace(typed)) {
		case "true":
			return boolPointer(true)
		case "false":
			return boolPointer(false)
		}
	}
	return nil
}
