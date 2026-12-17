package middleware

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
)

// 选渠、分组鉴权与计价按 decodeModelRequestFields 的探测值决策，而 playground
// 的分组准入按 common.Unmarshal 的结构化结果判定（见 distributor 的
// /pg/chat/completions 分支）。两条链路过去口径不一致：探测只认精确小写键，
// 解码按大小写不敏感取最后一次出现。于是
// {"model":"m","group":"svip","Group":"default"} 会让准入按 default 放行、
// 选渠按 svip 执行——用户拿到自己无权使用的分组的渠道。
//
// 这条测试钉住不变量：探测要么显式拒绝，要么给出与结构化解码完全一致的值。
func TestDecodeModelRequestFieldsAgreesWithStructuralDecode(t *testing.T) {
	corpus := []string{
		`{"model":"gpt-5","group":"default"}`,
		`{"model":"gpt-5","Group":"svip"}`,
		`{"MODEL":"gpt-5","GROUP":"svip"}`,
		`{"group":"svip","model":"gpt-5"}`,
		`{"model":"gpt-5","group":"svip","Group":"default"}`,
		`{"model":"gpt-5","Group":"default","group":"svip"}`,
		`{"model":"gpt-5","model":"gpt-5.6-sol","group":"default"}`,
		`{"messages":[{"role":"user","content":"model: 不应命中"}],"model":"m","group":"g"}`,
		`{"model":"中文模型","group":"分组"}`,
		`{"model":"m"}`,
		`{"group":"g"}`,
	}

	for _, body := range corpus {
		var decoded dto.PlayGroundRequest
		require.NoError(t, common.Unmarshal([]byte(body), &decoded), "body=%s", body)

		probed, err := decodeModelRequestFields(strings.NewReader(body))
		if err != nil {
			// 允许显式拒绝，但只在重复目标键这种无法判定意图的形状上拒绝。
			// 哨兵在 distributor 里被换成用户可见文案，此处按文案判定被拒绝。
			require.ErrorContains(t, err, "duplicate top-level field", "body=%s", body)
			continue
		}
		require.Equal(t, decoded.Model, probed.Model, "body=%s model 分叉", body)
		require.Equal(t, decoded.Group, probed.Group, "body=%s group 分叉", body)
	}
}

// 明确覆盖历史越权形状：过去探测到 svip 而解码为 default，两边都放行；
// 现在必须拒绝该请求，而不是任选一边继续。
func TestDecodeModelRequestFieldsRejectsCaseVariantGroupSpoofing(t *testing.T) {
	for _, body := range []string{
		`{"model":"gpt-5","group":"svip","Group":"default"}`,
		`{"model":"gpt-5","group":"default","Group":"svip"}`,
	} {
		_, err := decodeModelRequestFields(strings.NewReader(body))
		require.ErrorContains(t, err, "duplicate top-level field", "body=%s", body)
	}
}

// 大小写变体单独出现时必须被折叠识别，否则探测值为空，选渠会退回 token 自身
// 分组，与解码送往上游的分组再次分叉。
func TestDecodeModelRequestFieldsFoldsCaseVariantNames(t *testing.T) {
	probed, err := decodeModelRequestFields(strings.NewReader(`{"MODEL":"gpt-5","GROUP":"svip"}`))
	require.NoError(t, err)
	require.Equal(t, "gpt-5", probed.Model)
	require.Equal(t, "svip", probed.Group)
}

// 令牌后缀回归：管理员用 sk-<key>-<channelId> 指定渠道，解析必须保留第二段；
// 无后缀时 parts 只有一段（普通用户请求不得出现"指定渠道"判定）。
func TestSplitTokenKeyKeepsSpecificChannelSuffix(t *testing.T) {
	key, parts := splitTokenKey("sk-abc-42")
	require.Equal(t, "abc", key)
	require.Equal(t, []string{"abc", "42"}, parts)

	key, parts = splitTokenKey("sk-abc-42-99")
	require.Equal(t, "abc", key)
	require.Equal(t, []string{"abc", "42"}, parts, "只取前两段，多余后缀忽略")

	key, parts = splitTokenKey("abc")
	require.Equal(t, "abc", key)
	require.Len(t, parts, 1)

	key, parts = splitTokenKey("")
	require.Equal(t, "", key)
	require.Len(t, parts, 1)
}
