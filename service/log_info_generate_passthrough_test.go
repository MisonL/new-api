package service

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func requestHeaderPolicyLogInfo(t *testing.T, settings dto.ChannelOtherSettings, injected bool) map[string]interface{} {
	t.Helper()
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	common.SetContextKey(ctx, constant.ContextKeyChannelHeaderPolicyAudit, RuntimeHeaderPolicyAudit{
		HeaderPolicyMode:  "prefer_channel",
		HeaderProfileMode: "fixed",
	})
	common.SetContextKey(ctx, constant.ContextKeyChannelOtherSetting, settings)
	common.SetContextKey(ctx, constant.ContextKeyChannelCodexPassthroughInjected, injected)

	other := map[string]interface{}{}
	AppendRequestHeaderPolicyInfo(ctx, other)
	info, ok := other["request_header_policy"].(map[string]interface{})
	require.True(t, ok)
	return info
}

// 请求日志要能复核"本次按哪一档透传、是否真的注入了预设动态头"；
// header_profile_mode 仍然是 fixed/round_robin/random，不得被复用。
func TestRequestHeaderPolicyLogsPassthroughModeAndInjection(t *testing.T) {
	injectedInfo := requestHeaderPolicyLogInfo(t, dto.ChannelOtherSettings{
		HeaderProfileStrategy: &dto.HeaderProfileStrategy{
			Enabled:            true,
			Mode:               dto.HeaderProfileModeFixed,
			SelectedProfileIDs: []string{"codex-cli"},
			PassthroughMode:    dto.HeaderProfilePassthroughModePassthrough,
		},
	}, true)
	require.Equal(t, "passthrough", injectedInfo["codex_header_passthrough_mode"])
	require.Equal(t, true, injectedInfo["codex_passthrough_injected"])
	require.Equal(t, "fixed", injectedInfo["header_profile_mode"])

	// auto + allow_missing 按 none 走（spec §5.8），不注入。
	allowMissing := true
	notInjectedInfo := requestHeaderPolicyLogInfo(t, dto.ChannelOtherSettings{
		HeaderProfileStrategy: &dto.HeaderProfileStrategy{
			Enabled:            true,
			Mode:               dto.HeaderProfileModeFixed,
			SelectedProfileIDs: []string{"codex-cli"},
			PassthroughMode:    dto.HeaderProfilePassthroughModeAuto,
		},
		AllowMissingCodexDynamicRequestHeaders: &allowMissing,
	}, false)
	require.Equal(t, "none", notInjectedInfo["codex_header_passthrough_mode"])
	require.Equal(t, false, notInjectedInfo["codex_passthrough_injected"])
	require.Equal(t, "fixed", notInjectedInfo["header_profile_mode"])
}

// 非 Codex profile 的渠道不写这两个字段：它们只描述 Codex 透传模式。
func TestRequestHeaderPolicyOmitsPassthroughFieldsForNonCodexProfile(t *testing.T) {
	info := requestHeaderPolicyLogInfo(t, dto.ChannelOtherSettings{
		HeaderProfileStrategy: &dto.HeaderProfileStrategy{
			Enabled:            true,
			Mode:               dto.HeaderProfileModeFixed,
			SelectedProfileIDs: []string{"claude-code"},
		},
	}, false)
	require.NotContains(t, info, "codex_header_passthrough_mode")
	require.NotContains(t, info, "codex_passthrough_injected")
}
