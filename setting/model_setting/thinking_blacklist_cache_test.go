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

// 黑名单按「完整名 + 去命名空间裸名」两形式匹配，与 EffortTailModelIDs 同口径
// （方向为单向覆盖：裸名条目覆盖带命名空间的请求，带命名空间的条目只覆盖同名
// 请求）：填充器路径经 ParseLegacyModelSuffix 先拆命名空间、按裸名查黑名单，
// OpenAI chat/responses 适配器按完整名查——只匹配一种形式时，同一个
// 「openai/gpt-5.1-high」在两条路径上一留一裁。
func TestShouldPreserveThinkingSuffixMatchesBareEntryForNamespacedModel(t *testing.T) {
	setThinkingBlacklistForTest(t, `["gpt-5.1-high"]`)

	require.True(t, ShouldPreserveThinkingSuffix("gpt-5.1-high"), "条目精确匹配同名请求")
	require.True(t, ShouldPreserveThinkingSuffix("openai/gpt-5.1-high"),
		"裸名条目必须同样命中带命名空间前缀的同一模型")
	require.False(t, ShouldPreserveThinkingSuffix("gpt-5.6-high"))
	require.False(t, ShouldPreserveThinkingSuffix("openai/gpt-5.6-high"))
}

// 正则条目同样要覆盖两种名字形式：锚定 ^gpt-…$ 的条目按完整名匹配不到
// 「openai/gpt-5.1-high」，若不试裸名就会在适配器路径上漏判。
func TestShouldPreserveThinkingSuffixRegexMatchesBareFormForNamespacedModel(t *testing.T) {
	setThinkingBlacklistForTest(t, `["re:^gpt-5\\.1-high$"]`)

	require.True(t, ShouldPreserveThinkingSuffix("gpt-5.1-high"))
	require.True(t, ShouldPreserveThinkingSuffix("openai/gpt-5.1-high"),
		"正则条目也要对裸名形式判定")
	require.False(t, ShouldPreserveThinkingSuffix("openai/gpt-5.6-high"),
		"未登记的带命名空间模型仍不得命中")
}

// 尾随斜杠会拆出空裸名（"openai/" -> ""）。空串不是任何模型的裸名，
// 不能让 ^$ 一类正则借空裸名命中——否则「openai/」这种畸形模型名会被
// 误判为黑名单模型而跳过后缀处理。
func TestShouldPreserveThinkingSuffixDoesNotMatchEmptyBareForm(t *testing.T) {
	setThinkingBlacklistForTest(t, `["re:^$"]`)

	require.False(t, ShouldPreserveThinkingSuffix("openai/"),
		"尾随斜杠产生的空裸名不参与正则判定")
}
