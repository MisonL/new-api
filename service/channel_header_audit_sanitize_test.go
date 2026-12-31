// 审计里按原样落库的 6 个头（originator / session_id / user-agent /
// x-client-request-id / x-codex-beta-features / x-codex-window-id）正是 Codex 透传
// 会从客户端原样带上来的那一批（CR-CODEX-HEADER-PASSTHROUGH-PHASE1-2026-12-20 §遗留：
// 日志里客户端可控字符串无白名单与截断）。写进请求日志前必须去掉控制字符并设长度上限，
// 否则登录用户就能往自己的日志行里塞任意长度的文本和换行，而这条记录会在日志页渲染。
package service

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
)

func TestSanitizeHeaderAuditValueStripsControlCharacters(t *testing.T) {
	out := sanitizeHeaderAuditValue("codex-cli\r\nINJECTED 行\t结束\x00")
	require.NotContains(t, out, "\r")
	require.NotContains(t, out, "\n")
	require.NotContains(t, out, "\t")
	require.NotContains(t, out, "\x00")
	require.Contains(t, out, "codex-cli")
	require.Contains(t, out, "INJECTED 行")
}

func TestSanitizeHeaderAuditValueBoundsLengthInRunes(t *testing.T) {
	long := strings.Repeat("字", headerAuditValueMaxRunes+50)
	out := sanitizeHeaderAuditValue(long)
	require.True(t, strings.HasSuffix(out, headerAuditValueTruncatedMarker))
	require.LessOrEqual(t, utf8.RuneCountInString(out), headerAuditValueMaxRunes+utf8.RuneCountInString(headerAuditValueTruncatedMarker))
	// 按字节切会把多字节字符切成非法序列
	require.True(t, utf8.ValidString(out))

	short := "Mozilla/5.0 (Macintosh) Codex/1.0"
	require.Equal(t, short, sanitizeHeaderAuditValue(short), "上限内的值原样保留")
}

func TestFinalizeRuntimeHeaderPolicyAuditSanitizesClientControlledValues(t *testing.T) {
	audit := &RuntimeHeaderPolicyAudit{}
	finalizeRuntimeHeaderPolicyAudit(audit, map[string]any{
		"User-Agent":    "ua\r\n伪造第二行 " + strings.Repeat("x", headerAuditValueMaxRunes+10),
		"session_id":    "sess\x1b[31m-1",
		"Authorization": "Bearer super-secret-token",
	})
	require.NotContains(t, audit.AppliedUserAgent, "\r\n")
	require.LessOrEqual(t, utf8.RuneCountInString(audit.AppliedUserAgent),
		headerAuditValueMaxRunes+utf8.RuneCountInString(headerAuditValueTruncatedMarker))

	byKey := map[string]string{}
	for _, entry := range audit.AppliedHeaders {
		byKey[strings.ToLower(entry.Key)] = entry.Value
	}
	require.NotContains(t, byKey["session_id"], "\x1b")
	require.Equal(t, AppliedHeaderAuditRedactedValue, byKey["authorization"],
		"脱敏规则不得被净化步骤绕过")
}
