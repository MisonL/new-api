package dto

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

// 透传模式是渠道"使用身份模板"与"透传真实客户端动态头"拆分后的唯一开关。
// 存量数据没有这个字段，缺省必须落在 auto 上，否则一次升级就把所有 Codex
// 渠道的透传行为改掉。
func TestGetPassthroughModeDefaultsToAuto(t *testing.T) {
	var nilStrategy *HeaderProfileStrategy
	require.Equal(t, HeaderProfilePassthroughModeAuto, nilStrategy.GetPassthroughMode())

	require.Equal(t, HeaderProfilePassthroughModeAuto, (&HeaderProfileStrategy{}).GetPassthroughMode())
	require.Equal(t, HeaderProfilePassthroughModeAuto,
		(&HeaderProfileStrategy{PassthroughMode: HeaderProfilePassthroughMode("unknown-value")}).GetPassthroughMode())

	require.Equal(t, HeaderProfilePassthroughModeNone,
		(&HeaderProfileStrategy{PassthroughMode: HeaderProfilePassthroughModeNone}).GetPassthroughMode())
	require.Equal(t, HeaderProfilePassthroughModePassthrough,
		(&HeaderProfileStrategy{PassthroughMode: HeaderProfilePassthroughModePassthrough}).GetPassthroughMode())
}

// 字段名是前后端与数据库 settings 文本之间的契约：写错一个字母，模式就会
// 静默退回 auto（旧版按结构体重新序列化时同样丢弃未知字段）。
func TestPassthroughModeJSONRoundTrip(t *testing.T) {
	strategy := &HeaderProfileStrategy{
		Enabled:            true,
		Mode:               HeaderProfileModeFixed,
		PassthroughMode:    HeaderProfilePassthroughModeNone,
		SelectedProfileIDs: []string{"codex-cli"},
	}

	encoded, err := common.Marshal(strategy)
	require.NoError(t, err)
	require.Contains(t, string(encoded), `"passthrough_mode":"none"`)

	var decoded HeaderProfileStrategy
	require.NoError(t, common.UnmarshalJsonStr(string(encoded), &decoded))
	require.Equal(t, HeaderProfilePassthroughModeNone, decoded.GetPassthroughMode())
}

// 未显式设置模式时不得输出该键，避免把"缺省 auto"写成一份与旧版不同的
// settings 文本，让 diff 与回滚判断失真。
func TestPassthroughModeOmittedWhenUnset(t *testing.T) {
	encoded, err := common.Marshal(&HeaderProfileStrategy{Enabled: true, Mode: HeaderProfileModeFixed})
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "passthrough_mode")
}
