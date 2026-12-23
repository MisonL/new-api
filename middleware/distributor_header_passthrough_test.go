package middleware

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// buildCodexPassthroughChannel 造一个选中了 Codex 模板的渠道。存量清单用
// source=template 标记，等价于来源拆分迁移之后的样子。
func buildCodexPassthroughChannel(t *testing.T, id int, mode dto.HeaderProfilePassthroughMode, allowMissing bool, paramOverride string) *model.Channel {
	t.Helper()
	otherSettings, err := common.Marshal(dto.ChannelOtherSettings{
		HeaderProfileStrategy: &dto.HeaderProfileStrategy{
			Enabled:            true,
			Mode:               dto.HeaderProfileModeFixed,
			SelectedProfileIDs: []string{"codex-cli@latest"},
			PassthroughMode:    mode,
		},
		AllowMissingCodexDynamicRequestHeaders: &allowMissing,
	})
	require.NoError(t, err)

	override := paramOverride
	return &model.Channel{
		Id:            id,
		Type:          constant.ChannelTypeOpenAI,
		Name:          "codex-passthrough",
		Key:           "sk-codex-passthrough",
		Status:        common.ChannelStatusEnabled,
		Models:        "gpt-5-codex",
		Group:         "default",
		OtherSettings: string(otherSettings),
		ParamOverride: &override,
	}
}

func setupCodexPassthroughChannel(t *testing.T, channel *model.Channel) *gin.Context {
	t.Helper()
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	require.Nil(t, SetupContextForSelectedChannel(ctx, channel, "gpt-5-codex"))
	return ctx
}

func effectiveParamOperations(t *testing.T, ctx *gin.Context) []relaycommon.ParamOperation {
	t.Helper()
	override := common.GetContextKeyStringMap(ctx, constant.ContextKeyChannelParamOverride)
	operations, ok := relaycommon.ParseParamOperations(override)
	require.True(t, ok, "生效的 param_override 必须能被解析")
	return operations
}

func passedHeaderNames(t *testing.T, operation relaycommon.ParamOperation) []string {
	t.Helper()
	names, err := relaycommon.ParseHeaderPassThroughNames(operation.Value)
	require.NoError(t, err)
	return names
}

// 三档模式 × 存量配置的生效值。存量渠道的出站头集合必须换成当前内置预设，
// 而不是库里那份旧快照——这正是生产症状的根因。
func TestSetupContextAppliesPassthroughModeMatrix(t *testing.T) {
	const staleSnapshot = `{"operations":[{"mode":"pass_headers","source":"template","value":["X-Codex-Old-Snapshot"],"keep_origin":true}]}`
	const noPassthrough = `{"operations":[{"mode":"pass_headers","value":["X-Custom-Trace"],"keep_origin":true}]}`

	currentPreset := make([]string, 0, len(service.CodexPassthroughPresetHeaders("codex-cli")))
	for _, name := range service.CodexPassthroughPresetHeaders("codex-cli") {
		currentPreset = append(currentPreset, strings.ToLower(name))
	}

	cases := []struct {
		name           string
		mode           dto.HeaderProfilePassthroughMode
		stored         string
		expectInjected bool
		expectTemplate bool
	}{
		{
			name:   "none 不注入也不保留模板操作",
			mode:   dto.HeaderProfilePassthroughModeNone,
			stored: staleSnapshot,
		},
		{
			name:   "none 保留管理员手写的操作",
			mode:   dto.HeaderProfilePassthroughModeNone,
			stored: noPassthrough,
		},
		{
			name:           "passthrough 恒注入当前预设",
			mode:           dto.HeaderProfilePassthroughModePassthrough,
			stored:         staleSnapshot,
			expectInjected: true,
			expectTemplate: true,
		},
		{
			name:           "passthrough 无存量也注入",
			mode:           dto.HeaderProfilePassthroughModePassthrough,
			stored:         noPassthrough,
			expectInjected: true,
			expectTemplate: true,
		},
		{
			name:           "auto 有存量按当前预设注入",
			mode:           dto.HeaderProfilePassthroughModeAuto,
			stored:         staleSnapshot,
			expectInjected: true,
			expectTemplate: true,
		},
		{
			name:   "auto 无存量不注入",
			mode:   dto.HeaderProfilePassthroughModeAuto,
			stored: noPassthrough,
		},
	}

	for index, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			channel := buildCodexPassthroughChannel(t, 1500+index, testCase.mode, false, testCase.stored)
			ctx := setupCodexPassthroughChannel(t, channel)

			injected, ok := common.GetContextKeyType[bool](ctx, constant.ContextKeyChannelCodexPassthroughInjected)
			require.True(t, ok, "必须写入本次是否注入的结论")
			require.Equal(t, testCase.expectInjected, injected)

			operations := effectiveParamOperations(t, ctx)
			if !testCase.expectTemplate {
				for _, operation := range operations {
					require.False(t, operation.IsTemplateSourced(), "不注入的档位不得留下模板操作")
				}
				return
			}

			require.NotEmpty(t, operations)
			require.True(t, operations[0].IsTemplateSourced(), "模板操作必须排在最前")
			require.Equal(t, currentPreset, passedHeaderNames(t, operations[0]))
			for _, operation := range operations {
				require.NotContains(t, passedHeaderNames(t, operation), "x-codex-old-snapshot", "旧快照必须被摘除")
			}
		})
	}
}

// spec §5.8 的优先级：显式档位优先于旧开关 allow_missing；缺省或 auto 且
// allow_missing=true 时，本次行为固定为 none——不注入。
func TestSetupContextPassthroughModeAllowMissingPrecedence(t *testing.T) {
	const staleSnapshot = `{"operations":[{"mode":"pass_headers","source":"template","value":["X-Codex-Old-Snapshot"],"keep_origin":true}]}`

	cases := []struct {
		name           string
		mode           dto.HeaderProfilePassthroughMode
		allowMissing   bool
		expectInjected bool
	}{
		{
			name:         "auto 且 allow_missing 按 none 走",
			mode:         dto.HeaderProfilePassthroughModeAuto,
			allowMissing: true,
		},
		{
			name:         "缺省档位且 allow_missing 按 none 走",
			mode:         "",
			allowMissing: true,
		},
		{
			name:           "显式 passthrough 忽略 allow_missing",
			mode:           dto.HeaderProfilePassthroughModePassthrough,
			allowMissing:   true,
			expectInjected: true,
		},
		{
			name:           "显式 none 忽略 allow_missing",
			mode:           dto.HeaderProfilePassthroughModeNone,
			allowMissing:   false,
			expectInjected: false,
		},
	}

	for index, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			channel := buildCodexPassthroughChannel(t, 1700+index, testCase.mode, testCase.allowMissing, staleSnapshot)
			ctx := setupCodexPassthroughChannel(t, channel)

			injected, ok := common.GetContextKeyType[bool](ctx, constant.ContextKeyChannelCodexPassthroughInjected)
			require.True(t, ok)
			require.Equal(t, testCase.expectInjected, injected)

			hasTemplate := false
			for _, operation := range effectiveParamOperations(t, ctx) {
				if operation.IsTemplateSourced() {
					hasTemplate = true
				}
			}
			require.Equal(t, testCase.expectInjected, hasTemplate, "模板操作的有无必须与注入结论一致")
		})
	}
}

// 非 Codex profile 的渠道完全不受本机制影响：param_override 原样生效。
func TestSetupContextLeavesNonCodexChannelUntouched(t *testing.T) {
	otherSettings, err := common.Marshal(dto.ChannelOtherSettings{
		HeaderProfileStrategy: &dto.HeaderProfileStrategy{
			Enabled:            true,
			Mode:               dto.HeaderProfileModeFixed,
			SelectedProfileIDs: []string{"claude-code@latest"},
			PassthroughMode:    dto.HeaderProfilePassthroughModePassthrough,
		},
	})
	require.NoError(t, err)

	stored := `{"operations":[{"mode":"pass_headers","value":["Thread-Id","X-Codex-Window-Id"],"keep_origin":true}]}`
	override := stored
	channel := &model.Channel{
		Id:            1600,
		Type:          constant.ChannelTypeOpenAI,
		Name:          "claude-code-passthrough",
		Key:           "sk-claude-passthrough",
		Status:        common.ChannelStatusEnabled,
		Models:        "claude-sonnet-4-5",
		Group:         "default",
		OtherSettings: string(otherSettings),
		ParamOverride: &override,
	}

	ctx := setupCodexPassthroughChannel(t, channel)

	injected, ok := common.GetContextKeyType[bool](ctx, constant.ContextKeyChannelCodexPassthroughInjected)
	require.True(t, ok)
	require.False(t, injected, "非 Codex 渠道不得注入")

	operations := effectiveParamOperations(t, ctx)
	require.Len(t, operations, 1)
	require.False(t, operations[0].IsTemplateSourced())
	require.Equal(t, []string{"thread-id", "x-codex-window-id"}, passedHeaderNames(t, operations[0]))
}

// 中间件级回归：换渠道重试时 SetupContextForSelectedChannel 必须清掉上一
// 次尝试的注入结论与模板操作，而不只是测试里手写 SetContextKey。
func TestSetupContextForSelectedChannelResetsCodexInjectedFlagBetweenChannels(t *testing.T) {
	const staleSnapshot = `{"operations":[{"mode":"pass_headers","source":"template","value":["X-Codex-Old-Snapshot"],"keep_origin":true}]}`
	first := buildCodexPassthroughChannel(t, 1810, dto.HeaderProfilePassthroughModePassthrough, false, staleSnapshot)
	ctx := setupCodexPassthroughChannel(t, first)

	injected, ok := common.GetContextKeyType[bool](ctx, constant.ContextKeyChannelCodexPassthroughInjected)
	require.True(t, ok)
	require.True(t, injected)
	require.NotEmpty(t, effectiveParamOperations(t, ctx))

	second := buildCodexPassthroughChannel(t, 1811, dto.HeaderProfilePassthroughModeNone, false, staleSnapshot)
	require.Nil(t, SetupContextForSelectedChannel(ctx, second, "gpt-5-codex"))
	require.Equal(t, second.Id, common.GetContextKeyInt(ctx, constant.ContextKeyChannelId))

	injected, ok = common.GetContextKeyType[bool](ctx, constant.ContextKeyChannelCodexPassthroughInjected)
	require.True(t, ok)
	require.False(t, injected, "换到 none 档渠道后必须写入本次结论 false")
	for _, operation := range effectiveParamOperations(t, ctx) {
		require.False(t, operation.IsTemplateSourced(), "上一渠道注入的模板操作不得残留")
		require.NotContains(t, passedHeaderNames(t, operation), "x-codex-old-snapshot")
	}
}

// 换渠道 setup 在注入结论写入之前失败（模板选择报错）时，也必须先清掉上一
// 次尝试的注入旗标。若 resetSelectedChannelContext 漏清该键，这里会看到 true。
func TestSetupContextForSelectedChannelClearsCodexInjectedFlagBeforeSetupFailure(t *testing.T) {
	const staleSnapshot = `{"operations":[{"mode":"pass_headers","source":"template","value":["X-Codex-Old-Snapshot"],"keep_origin":true}]}`
	first := buildCodexPassthroughChannel(t, 1820, dto.HeaderProfilePassthroughModePassthrough, false, staleSnapshot)
	ctx := setupCodexPassthroughChannel(t, first)

	injected, ok := common.GetContextKeyType[bool](ctx, constant.ContextKeyChannelCodexPassthroughInjected)
	require.True(t, ok)
	require.True(t, injected)

	invalidSettings, err := common.Marshal(dto.ChannelOtherSettings{
		HeaderProfileStrategy: &dto.HeaderProfileStrategy{
			Enabled:            true,
			Mode:               dto.HeaderProfileModeFixed,
			SelectedProfileIDs: []string{"missing-profile-for-reset-test@latest"},
			PassthroughMode:    dto.HeaderProfilePassthroughModePassthrough,
		},
	})
	require.NoError(t, err)
	invalid := buildCodexPassthroughChannel(t, 1821, dto.HeaderProfilePassthroughModePassthrough, false, staleSnapshot)
	invalid.OtherSettings = string(invalidSettings)

	setupErr := SetupContextForSelectedChannel(ctx, invalid, "gpt-5-codex")
	require.NotNil(t, setupErr)
	require.Equal(t, types.ErrorCodeChannelHeaderOverrideInvalid, setupErr.GetErrorCode())

	injected, ok = common.GetContextKeyType[bool](ctx, constant.ContextKeyChannelCodexPassthroughInjected)
	require.True(t, ok)
	require.False(t, injected, "失败的第二次 setup 也必须在 reset 阶段清掉上一渠道的注入旗标")
	require.Nil(t, common.GetContextKeyStringMap(ctx, constant.ContextKeyChannelParamOverride),
		"reset 必须同时丢弃上一渠道已生效的 param_override")
}
