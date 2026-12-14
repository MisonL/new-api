package middleware

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDecodeModelRequestFieldsExtractsTopLevelFieldsOnly(t *testing.T) {
	body := `{
		"system": [{"type":"text","text":"model: nested-ignored"}],
		"messages": [{"role":"user","content":[{"type":"text","text":"{\"model\":\"also-ignored\"}"}]}],
		"model": "deepseek-v4.1-flash",
		"group": "default",
		"tools": [{"name":"tool","input_schema":{"model":"nested-tool-ignored"}}],
		"stream": true
	}`
	got, err := decodeModelRequestFields(strings.NewReader(body))
	require.NoError(t, err)
	require.Equal(t, "deepseek-v4.1-flash", got.Model)
	require.Equal(t, "default", got.Group)
}

func TestDecodeModelRequestFieldsDecodesEscapedString(t *testing.T) {
	body := `{"model":"client-\"model\\path","group":"g\/1"}`
	got, err := decodeModelRequestFields(strings.NewReader(body))
	require.NoError(t, err)
	require.Equal(t, `client-"model\path`, got.Model)
	require.Equal(t, "g/1", got.Group)
}

// 契约变更：顶层重复的目标键过去按 last-wins 取值，现在显式拒绝。
//
// 理由不是探测与解码会分叉（折叠大小写后两者同口径），而是转发完整性：
// Responses 透传体重写按定位到的字节区间替换单个模型令牌，若请求里同时存在
// "model" 与 "Model"，被改写的只有其中一处，另一处原样送往上游；上游按自己的
// 大小写口径取值，实际模型与计费依据就此分叉。歧义请求对网关无法安全择一，
// 因此 fail-closed。纯重复键（同大小写）同样拒绝，避免为两类形状维护不同口径。
func TestDecodeModelRequestFieldsRejectsDuplicateTargetFields(t *testing.T) {
	for _, body := range []string{
		`{"model":"stale","input":[],"model":"fresh"}`,
		`{"model":"stale","model":null,"group":"g"}`,
		`{"model":"m","Model":"M"}`,
		`{"group":"g","GROUP":"G"}`,
	} {
		_, err := decodeModelRequestFields(strings.NewReader(body))
		require.Error(t, err, "body=%s", body)
		require.Contains(t, err.Error(), "duplicate top-level field", "body=%s", body)
	}
}

// 单次出现的 null 仍按「未提供」处理，不受上面的收紧影响。
func TestDecodeModelRequestFieldsTreatsNullAsAbsent(t *testing.T) {
	got, err := decodeModelRequestFields(strings.NewReader(`{"model":null,"group":"g"}`))
	require.NoError(t, err)
	require.Equal(t, "", got.Model)
	require.Equal(t, "g", got.Group)
}

func TestDecodeModelRequestFieldsRejectsNonStringModel(t *testing.T) {
	_, err := decodeModelRequestFields(strings.NewReader(`{"model":123}`))
	require.Error(t, err)
	require.Contains(t, err.Error(), "field model must be a string")
}

func TestDecodeModelRequestFieldsRejectsNonObjectRoot(t *testing.T) {
	for _, body := range []string{`[]`, `"x"`, `null`, `123`} {
		_, err := decodeModelRequestFields(strings.NewReader(body))
		require.Error(t, err)
		require.Contains(t, err.Error(), "invalid JSON request body")
	}
}

func TestDecodeModelRequestFieldsRejectsTrailingContent(t *testing.T) {
	// 第二个 JSON 值：与原实现一致，返回明确的尾随 token 错误。
	_, err := decodeModelRequestFields(strings.NewReader(`{"model":"m"} {"x":1}`))
	require.Error(t, err)
	require.Contains(t, err.Error(), "unexpected JSON token after request body")

	// 非 JSON 垃圾：直接返回语法错误即可（原实现同样透传 v1 语法错误）。
	_, err = decodeModelRequestFields(strings.NewReader(`{"model":"m"} garbage`))
	require.Error(t, err)
}

func TestDecodeModelRequestFieldsToleratesInvalidUTF8(t *testing.T) {
	body := "{\"model\":\"m\xff\",\"text\":\"bad \xff bytes\"}"
	got, err := decodeModelRequestFields(strings.NewReader(body))
	require.NoError(t, err)
	require.Equal(t, "m�", got.Model)
}

func TestDecodeModelRequestFieldsEmptyBody(t *testing.T) {
	_, err := decodeModelRequestFields(strings.NewReader(""))
	require.Error(t, err)
}
