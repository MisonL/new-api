package controller

import (
	"strconv"
	"testing"

	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

// max_prompt_tokens 过去只有「<=0 视为关闭」一条规则，任何正数都能落库：管理员把
// 上限误填成 1e9 时，守卫在实际请求里永不触发，而界面上看着像已配置了长上下文保护。
// 保存期把它夹回可信区间，越界要报错而不是静默生效。
func TestValidateMaxPromptTokensGuardRejectsOutOfRange(t *testing.T) {
	cases := []struct {
		name  string
		value int
		valid bool
	}{
		{name: "零表示关闭", value: 0, valid: true},
		{name: "常用模型上限", value: 120000, valid: true},
		{name: "最大上下文窗口的数倍仍可信", value: dto.MaxPromptTokensGuardCeiling, valid: true},
		{name: "超过可信上限", value: dto.MaxPromptTokensGuardCeiling + 1, valid: false},
		{name: "负数不再当作关闭", value: -1, valid: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			settings := &dto.ChannelOtherSettings{MaxPromptTokens: tc.value}
			err := validateMaxPromptTokensGuard(settings)
			if tc.valid {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			require.Contains(t, err.Error(), "max_prompt_tokens")
		})
	}
}

// 校验不得改写管理员填的值：夹取会让「填错」静默变成另一个上限。
func TestValidateMaxPromptTokensGuardDoesNotRewriteValue(t *testing.T) {
	settings := &dto.ChannelOtherSettings{MaxPromptTokens: dto.MaxPromptTokensGuardCeiling}
	require.NoError(t, validateMaxPromptTokensGuard(settings))
	require.Equal(t, dto.MaxPromptTokensGuardCeiling, settings.MaxPromptTokens)
}

func TestValidateMaxPromptTokensGuardAcceptsNilSettings(t *testing.T) {
	require.NoError(t, validateMaxPromptTokensGuard(nil))
}

// 保存路径必须真的调用它：否则值域再严也拦不住一次渠道保存。
func TestValidateChannelOtherSettingsRejectsOutOfRangeMaxPromptTokens(t *testing.T) {
	overLimit := &model.Channel{OtherSettings: `{"max_prompt_tokens":` +
		strconv.Itoa(dto.MaxPromptTokensGuardCeiling+1) + `}`}
	_, err := validateChannelOtherSettings(overLimit, map[string]struct{}{})
	require.Error(t, err)
	require.Contains(t, err.Error(), "max_prompt_tokens")

	negative := &model.Channel{OtherSettings: `{"max_prompt_tokens":-1}`}
	_, err = validateChannelOtherSettings(negative, map[string]struct{}{})
	require.Error(t, err)
	require.Contains(t, err.Error(), "max_prompt_tokens")

	disabled := &model.Channel{OtherSettings: `{"max_prompt_tokens":0}`}
	_, err = validateChannelOtherSettings(disabled, map[string]struct{}{})
	require.NoError(t, err)
}
