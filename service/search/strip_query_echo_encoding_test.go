// 错误文案里回显的用户查询可能是 URL 编码形态（CR-SEARCH-REVIEW-ROUND-2026-12-21
// §未覆盖边界：编码或变形写法不剥离，仍可能残留信号词）。上游把查询拼进 URL 或
// query string 时给出的是 %20 / + / %E5%8C%97 这类写法，与请求里的原文不同形，
// 按原文做的整词剥离一条也删不掉，于是用户的查询词仍会留在返回给客户端的文案里。
package search

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestStripQueryEchoRemovesURLEncodedForms(t *testing.T) {
	cases := []struct {
		name    string
		text    string
		query   string
		residue string
	}{
		{
			name:    "百分号编码的空格",
			text:    `search failed for q=weather%20in%20Paris`,
			query:   "weather in Paris",
			residue: "%20in%20",
		},
		{
			name:    "加号表示的空格",
			text:    `bad query weather+in+Paris rejected`,
			query:   "weather in Paris",
			residue: "weather+in+Paris",
		},
		{
			name:    "编码形态里的裸词也一并去掉",
			text:    `upstream rejected weather%20in%20Paris for weather in Paris`,
			query:   "weather in Paris",
			residue: "%20in%20",
		},
		{
			name:    "非 ASCII 的大写十六进制",
			text:    `query %E5%8C%97%E4%BA%AC not allowed`,
			query:   "北京",
			residue: "%E5%8C%97",
		},
		{
			name:    "非 ASCII 的小写十六进制",
			text:    `query %e5%8c%97%e4%ba%ac not allowed`,
			query:   "北京",
			residue: "%e5%8c%97",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := stripQueryEcho(tc.text, tc.query)
			require.NotContains(t, out, tc.residue)
			require.NotContains(t, out, tc.query)
		})
	}
}

// 编码剥离不能顺手掏空与查询无关的机器码：单字符查询的编码形态与原文相同，
// 只走原有的整词边界规则。
func TestStripQueryEchoKeepsMachineCodesForShortQuery(t *testing.T) {
	const text = "insufficient_quota for tier free"
	require.Equal(t, text, stripQueryEcho(text, "q"))
}
