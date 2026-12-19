package common

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

// pass_headers 操作的来源标记决定它是否受透传模式控制：缺省必须落在
// manual（管理员手写，始终生效），否则一次升级会把存量手写清单当成
// 模板清单而被 none 档摘掉。
func TestParamOperationSourceOmittedMeansManual(t *testing.T) {
	ops, ok := ParseParamOperations(map[string]interface{}{
		"operations": []interface{}{
			map[string]interface{}{"mode": "pass_headers", "value": []interface{}{"Thread-Id"}, "keep_origin": true},
		},
	})
	require.True(t, ok)
	require.Len(t, ops, 1)
	require.False(t, ops[0].IsTemplateSourced())
	require.Equal(t, ParamOperationSourceManual, ops[0].EffectiveSource())
}

func TestParamOperationSourceTemplateRoundTrip(t *testing.T) {
	raw := `{"operations":[{"mode":"pass_headers","source":"template","value":["Thread-Id"],"keep_origin":true}]}`
	var parsed map[string]interface{}
	require.NoError(t, common.UnmarshalJsonStr(raw, &parsed))

	ops, ok := ParseParamOperations(parsed)
	require.True(t, ok)
	require.True(t, ops[0].IsTemplateSourced())

	encoded, err := common.Marshal(ops)
	require.NoError(t, err)
	require.Contains(t, string(encoded), `"source":"template"`)
}

// 非 pass_headers 的操作不该带来源语义，但字段必须原样透传，不能被解析
// 过程丢掉（param_override 是管理员手写的 JSON）。
func TestParamOperationSourceIgnoredByOtherModes(t *testing.T) {
	ops, ok := ParseParamOperations(map[string]interface{}{
		"operations": []interface{}{
			map[string]interface{}{"mode": "set_header", "path": "X-Custom", "value": "1"},
		},
	})
	require.True(t, ok)
	require.False(t, ops[0].IsTemplateSourced())
}
