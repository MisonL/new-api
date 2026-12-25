package dto

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalizeClaudeUsageCacheScope(t *testing.T) {
	cases := []struct {
		name     string
		raw      string
		expected string
		wantErr  bool
	}{
		{name: "empty disables", raw: "", expected: ""},
		{name: "blank disables", raw: "   ", expected: ""},
		{name: "cache read", raw: ClaudeUsageCacheScopeCacheRead, expected: ClaudeUsageCacheScopeCacheRead},
		{name: "case and space tolerant", raw: "  Cache_Read ", expected: ClaudeUsageCacheScopeCacheRead},
		{name: "read and creation", raw: ClaudeUsageCacheScopeCacheReadAndCreation, expected: ClaudeUsageCacheScopeCacheReadAndCreation},
		{name: "hyphen alias", raw: "cache-read-and-creation", expected: ClaudeUsageCacheScopeCacheReadAndCreation},
		// 旧实验字段值必须报错而不是静默当作开启或关闭：布尔值无法说明折进了哪一组缓存。
		{name: "boolean rejected", raw: "true", wantErr: true},
		{name: "unknown rejected", raw: "everything", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NormalizeClaudeUsageCacheScope(tc.raw)
			if tc.wantErr {
				require.Error(t, err, "raw=%q", tc.raw)
				return
			}
			require.NoError(t, err, "raw=%q", tc.raw)
			assert.Equal(t, tc.expected, got)
		})
	}
}

func TestChannelOtherSettingsClaudeUsageCacheScope(t *testing.T) {
	settings := ChannelOtherSettings{}
	assert.Equal(t, "", settings.GetClaudeUsageCacheScope())
	assert.False(t, settings.ClaudeUsageDedupeCacheRead())
	assert.False(t, settings.ClaudeUsageDedupeCacheCreation())

	readOnly := ChannelOtherSettings{ClaudeUsageCacheScope: ClaudeUsageCacheScopeCacheRead}
	assert.True(t, readOnly.ClaudeUsageDedupeCacheRead())
	assert.False(t, readOnly.ClaudeUsageDedupeCacheCreation())

	both := ChannelOtherSettings{ClaudeUsageCacheScope: ClaudeUsageCacheScopeCacheReadAndCreation}
	assert.True(t, both.ClaudeUsageDedupeCacheRead())
	assert.True(t, both.ClaudeUsageDedupeCacheCreation())

	// 非法值只能关掉判重并回报 unknown，由接线处显式记日志，不静默当成某种声明。
	invalid := ChannelOtherSettings{ClaudeUsageCacheScope: "everything"}
	assert.Equal(t, "", invalid.GetClaudeUsageCacheScope())
	assert.True(t, invalid.ClaudeUsageCacheScopeUnknown())
	assert.False(t, invalid.ClaudeUsageDedupeCacheRead())
	assert.False(t, invalid.ClaudeUsageDedupeCacheCreation())

	known := ChannelOtherSettings{ClaudeUsageCacheScope: " Cache_Read_And_Creation "}
	assert.Equal(t, ClaudeUsageCacheScopeCacheReadAndCreation, known.GetClaudeUsageCacheScope())
	assert.False(t, known.ClaudeUsageCacheScopeUnknown())
}

func TestChannelOtherSettingsClaudeUsageCacheScopeJSON(t *testing.T) {
	// 缺键必须解成「关闭」：已存渠道的 settings 列不需要迁移。
	var absent ChannelOtherSettings
	require.NoError(t, common.UnmarshalJsonStr(`{"max_prompt_tokens":10}`, &absent))
	assert.Equal(t, "", absent.GetClaudeUsageCacheScope())

	// omitempty 关闭态不写键，避免给守规范渠道添加噪声 diff。
	raw, err := common.Marshal(ChannelOtherSettings{MaxPromptTokens: 10})
	require.NoError(t, err)
	assert.NotContains(t, string(raw), ClaudeUsageCacheScopeKey)

	rawOn, err := common.Marshal(ChannelOtherSettings{ClaudeUsageCacheScope: ClaudeUsageCacheScopeCacheRead})
	require.NoError(t, err)
	assert.Contains(t, string(rawOn), `"claude_usage_cache_scope":"cache_read"`)

	// 写入非法值必须被保存期校验拒掉，不能让坏值落库后静默生效。
	_, invalidErr := NormalizeClaudeUsageCacheScope(ChannelOtherSettings{ClaudeUsageCacheScope: "both"}.ClaudeUsageCacheScope)
	require.Error(t, invalidErr)
}
