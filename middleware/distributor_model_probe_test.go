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

func TestDecodeModelRequestFieldsKeepsFinalOccurrence(t *testing.T) {
	got, err := decodeModelRequestFields(strings.NewReader(`{"model":"stale","input":[],"model":"fresh"}`))
	require.NoError(t, err)
	require.Equal(t, "fresh", got.Model)

	// null 视为未提供，但重复键仍以最后一次为准（与原 v1 探测行为一致）。
	got, err = decodeModelRequestFields(strings.NewReader(`{"model":"stale","model":null,"group":"g"}`))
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
