package model_setting

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/stretchr/testify/require"
)

// 思考等级黑名单支持 re: 正则条目后，ShouldPreserveThinkingSuffix 被多个
// 每请求路径调用（relay_info 构造、各通道 adaptor、填充器、等级尾缀解析）。
// 逐次调用重新 regexp.Compile 会把正则编译成本压到每个请求一次（实测
// compile+match 5.7µs/次，命中已编译正则 0.9µs/次）。因此编译结果必须缓存，
// 且黑名单变更后必须失效。
func setThinkingBlacklistForTest(t *testing.T, entries string) {
	t.Helper()
	previous := GetGlobalSettings().ThinkingModelBlacklist
	t.Cleanup(func() {
		raw, err := common.Marshal(previous)
		require.NoError(t, err)
		require.NoError(t, config.GlobalConfig.Update("global", map[string]string{
			"thinking_model_blacklist": string(raw),
		}))
	})
	require.NoError(t, config.GlobalConfig.Update("global", map[string]string{
		"thinking_model_blacklist": entries,
	}))
}

func TestCompiledThinkingBlacklistReusesCompiledRegexes(t *testing.T) {
	setThinkingBlacklistForTest(t, `["kimi-k2-thinking","re:^claude-sonnet-4-5.*"]`)

	_, first := compiledThinkingBlacklist()
	require.Len(t, first, 1)

	_, second := compiledThinkingBlacklist()
	require.Len(t, second, 1)
	require.Same(t, first[0], second[0], "重复调用必须复用已编译的正则，不能每次重新编译")
}

func TestCompiledThinkingBlacklistInvalidatesOnChange(t *testing.T) {
	setThinkingBlacklistForTest(t, `["re:^claude-sonnet-4-5.*"]`)

	_, before := compiledThinkingBlacklist()
	require.Len(t, before, 1)

	require.NoError(t, config.GlobalConfig.Update("global", map[string]string{
		"thinking_model_blacklist": `["re:^claude-opus-4-5.*"]`,
	}))

	_, after := compiledThinkingBlacklist()
	require.Len(t, after, 1)
	require.NotSame(t, before[0], after[0], "黑名单变更后必须重新编译正则")
}

// 缓存命中后仍要按新条目判定，不能拿旧快照作答。
func TestShouldPreserveThinkingSuffixFollowsBlacklistChangeWithCache(t *testing.T) {
	setThinkingBlacklistForTest(t, `["re:^claude-sonnet-4-5.*"]`)

	require.True(t, ShouldPreserveThinkingSuffix("claude-sonnet-4-5-20250929"))
	require.False(t, ShouldPreserveThinkingSuffix("claude-opus-4-5-20250929"))

	require.NoError(t, config.GlobalConfig.Update("global", map[string]string{
		"thinking_model_blacklist": `["re:^claude-opus-4-5.*"]`,
	}))

	require.False(t, ShouldPreserveThinkingSuffix("claude-sonnet-4-5-20250929"))
	require.True(t, ShouldPreserveThinkingSuffix("claude-opus-4-5-20250929"))
}
