package channel

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// codexHeaderScenario 描述一次运行期校验的场景。
type codexHeaderScenario struct {
	// profileID 是渠道选中的请求头模板。
	profileID string
	// mode 是渠道的透传模式。
	mode dto.HeaderProfilePassthroughMode
	// injected 表示选渠后的注入点是否真的注入了内置预设。
	injected bool
	// allowMissing 是旧的 allow_missing 开关。
	allowMissing bool
	// clientHeaders 是客户端请求带的动态头。
	clientHeaders map[string]string
	// headerOverride 是渠道侧写死的请求头（set_header 的结果）。
	headerOverride map[string]any
	// passedHeaders 是透传机制实际转发出去的动态头。
	passedHeaders map[string]string
}

func newCodexHeaderContext(t *testing.T, scenario codexHeaderScenario) (*gin.Context, *relaycommon.RelayInfo) {
	t.Helper()
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	for name, value := range scenario.clientHeaders {
		ctx.Request.Header.Set(name, value)
	}
	common.SetContextKey(ctx, constant.ContextKeyChannelCodexPassthroughInjected, scenario.injected)

	allowMissing := scenario.allowMissing
	info := &relaycommon.RelayInfo{
		RequestHeaders:              scenario.clientHeaders,
		RuntimePassedRequestHeaders: scenario.passedHeaders,
		ChannelMeta: &relaycommon.ChannelMeta{
			HeadersOverride: scenario.headerOverride,
			ChannelOtherSettings: dto.ChannelOtherSettings{
				HeaderProfileStrategy: &dto.HeaderProfileStrategy{
					Enabled:            true,
					Mode:               dto.HeaderProfileModeFixed,
					SelectedProfileIDs: []string{scenario.profileID},
					PassthroughMode:    scenario.mode,
				},
				AllowMissingCodexDynamicRequestHeaders: &allowMissing,
			},
		},
	}
	return ctx, info
}

// 反伪造检查与"要不要透传"无关：none 档下把客户端的动态头换成常量也必须被拒。
func TestCodexDynamicHeaderProvenanceRejectsForgedValuesInEveryMode(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		headerName string
	}{
		{name: "session-id", headerName: "Session-Id"},
		{name: "session_id", headerName: "Session_id"},
		{name: "thread-id", headerName: "Thread-Id"},
		{name: "x-client-request-id", headerName: "X-Client-Request-Id"},
		{name: "x-codex-*", headerName: "X-Codex-Window-Id"},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			scenario := codexHeaderScenario{
				profileID:     "codex-cli",
				mode:          dto.HeaderProfilePassthroughModeNone,
				clientHeaders: map[string]string{testCase.headerName: "client-value"},
				headerOverride: map[string]any{
					testCase.headerName: "forged-value",
				},
			}
			ctx, info := newCodexHeaderContext(t, scenario)

			_, _, err := validateCodexDynamicHeaderProvenance(scenario.profileID, info, ctx, map[string]string{
				normalizeTestHeaderName(testCase.headerName): "forged-value",
			})
			require.Error(t, err)
			require.Contains(t, err.Error(), "动态请求头")
		})
	}
}

// none 档不要求完整性：客户端发了动态头而网关没转发，不构成错误。
func TestCodexDynamicHeaderNoneModeDoesNotRequireCompleteness(t *testing.T) {
	t.Parallel()

	scenario := codexHeaderScenario{
		profileID:     "codex-cli",
		mode:          dto.HeaderProfilePassthroughModeNone,
		clientHeaders: map[string]string{"X-Codex-Window-Id": "window-live"},
	}
	ctx, info := newCodexHeaderContext(t, scenario)

	status, keys, err := validateCodexProfileRuntimeHeaders(scenario.profileID, info, ctx, map[string]string{})
	require.NoError(t, err)
	require.Equal(t, codexDynamicHeadersStatusPassed, status)
	require.Equal(t, []string{"x-codex-window-id"}, keys)
}

// passthrough 档仍然要求完整性：注入了预设就必须把客户端的动态头原样送出去。
func TestCodexDynamicHeaderPassthroughModeStillRequiresCompleteness(t *testing.T) {
	t.Parallel()

	scenario := codexHeaderScenario{
		profileID:     "codex-cli",
		mode:          dto.HeaderProfilePassthroughModePassthrough,
		injected:      true,
		clientHeaders: map[string]string{"X-Codex-Window-Id": "window-live"},
	}
	ctx, info := newCodexHeaderContext(t, scenario)

	status, keys, err := validateCodexProfileRuntimeHeaders(scenario.profileID, info, ctx, map[string]string{})
	require.Error(t, err)
	require.Equal(t, codexDynamicHeadersStatusRejected, status)
	require.Equal(t, []string{"x-codex-window-id"}, keys)
	require.Contains(t, err.Error(), "x-codex-window-id")
}

// auto 档在阶段一不做完整性校验：观测结论要到阶段二才有。
func TestCodexDynamicHeaderAutoModeDoesNotRequireCompleteness(t *testing.T) {
	t.Parallel()

	scenario := codexHeaderScenario{
		profileID:     "codex-cli",
		mode:          dto.HeaderProfilePassthroughModeAuto,
		injected:      true,
		clientHeaders: map[string]string{"X-Codex-Window-Id": "window-live"},
	}
	ctx, info := newCodexHeaderContext(t, scenario)

	status, keys, err := validateCodexProfileRuntimeHeaders(scenario.profileID, info, ctx, map[string]string{})
	require.NoError(t, err)
	require.Equal(t, codexDynamicHeadersStatusPassed, status)
	require.Equal(t, []string{"x-codex-window-id"}, keys)
}

// 非 Codex 模板的渠道两项检查都不做：写死 x-codex-* 也按既有行为放行。
func TestCodexDynamicHeaderNonCodexProfileSkipsBothChecks(t *testing.T) {
	t.Parallel()

	scenario := codexHeaderScenario{
		profileID:     "claude-code",
		mode:          dto.HeaderProfilePassthroughModePassthrough,
		injected:      true,
		clientHeaders: map[string]string{"X-Codex-Window-Id": "client-value"},
	}
	ctx, info := newCodexHeaderContext(t, scenario)

	status, keys, err := validateCodexProfileRuntimeHeaders(scenario.profileID, info, ctx, map[string]string{
		"x-codex-window-id": "forged-value",
	})
	require.NoError(t, err)
	require.Equal(t, "", status)
	require.Nil(t, keys)
}

// 覆盖判定按头名归属：内置预设里的通配条目覆盖同前缀的所有动态头。
func TestCodexDynamicHeaderCompletenessUsesPresetCoverage(t *testing.T) {
	t.Parallel()

	scenario := codexHeaderScenario{
		profileID:     "codex-cli",
		mode:          dto.HeaderProfilePassthroughModePassthrough,
		injected:      true,
		clientHeaders: map[string]string{"X-Codex-Brand-New-Header": "brand-new"},
		passedHeaders: map[string]string{"x-codex-brand-new-header": "brand-new"},
	}
	ctx, info := newCodexHeaderContext(t, scenario)

	status, _, err := validateCodexProfileRuntimeHeaders(scenario.profileID, info, ctx, map[string]string{
		"x-codex-brand-new-header": "brand-new",
	})
	require.NoError(t, err)
	require.Equal(t, codexDynamicHeadersStatusPassed, status)
}

// 注入结论缺失时不要求完整性：没有注入就没有可要求的东西。
func TestCodexDynamicHeaderCompletenessRequiresInjection(t *testing.T) {
	t.Parallel()

	scenario := codexHeaderScenario{
		profileID:     "codex-cli",
		mode:          dto.HeaderProfilePassthroughModePassthrough,
		injected:      false,
		clientHeaders: map[string]string{"X-Codex-Window-Id": "window-live"},
	}
	ctx, info := newCodexHeaderContext(t, scenario)

	status, keys, err := validateCodexProfileRuntimeHeaders(scenario.profileID, info, ctx, map[string]string{})
	require.NoError(t, err)
	require.Equal(t, codexDynamicHeadersStatusPassed, status)
	require.Equal(t, []string{"x-codex-window-id"}, keys)
}

// allow_missing 与显式档位同时命中时，显式档位优先（spec §5.8）。
func TestCodexDynamicHeaderExplicitModeWinsOverAllowMissing(t *testing.T) {
	t.Parallel()

	scenario := codexHeaderScenario{
		profileID:     "codex-cli",
		mode:          dto.HeaderProfilePassthroughModePassthrough,
		injected:      true,
		allowMissing:  true,
		clientHeaders: map[string]string{"X-Codex-Window-Id": "window-live"},
	}
	ctx, info := newCodexHeaderContext(t, scenario)

	_, _, err := validateCodexProfileRuntimeHeaders(scenario.profileID, info, ctx, map[string]string{})
	require.Error(t, err)
	require.Contains(t, err.Error(), "x-codex-window-id")
}

// 注入结论由选渠后的注入点写入，重试换渠道时必须被重置。
func TestCodexDynamicHeaderInjectionFlagResetsBetweenAttempts(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	require.NotNil(t, ctx)

	common.SetContextKey(ctx, constant.ContextKeyChannelCodexPassthroughInjected, true)
	value, ok := common.GetContextKeyType[bool](ctx, constant.ContextKeyChannelCodexPassthroughInjected)
	require.True(t, ok)
	require.True(t, value)

	common.SetContextKey(ctx, constant.ContextKeyChannelCodexPassthroughInjected, false)
	value, ok = common.GetContextKeyType[bool](ctx, constant.ContextKeyChannelCodexPassthroughInjected)
	require.True(t, ok)
	require.False(t, value)
}

func normalizeTestHeaderName(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

// 反伪造与"要不要透传"解耦（spec §5.3）：三种模式下都必须拒伪造值。若日后有人把
// 反伪造重新并进完整性分支（只在 passthrough 档做），这三条要同时变红。
func TestCodexDynamicHeaderProvenanceChecksEveryMode(t *testing.T) {
	t.Parallel()

	for _, mode := range []dto.HeaderProfilePassthroughMode{
		dto.HeaderProfilePassthroughModeNone,
		dto.HeaderProfilePassthroughModePassthrough,
		dto.HeaderProfilePassthroughModeAuto,
	} {
		scenario := codexHeaderScenario{
			profileID:     "codex-cli",
			mode:          mode,
			clientHeaders: map[string]string{"X-Codex-Window-Id": "client-window"},
			headerOverride: map[string]any{
				"X-Codex-Window-Id": "forged-window",
			},
		}
		ctx, info := newCodexHeaderContext(t, scenario)

		_, _, err := validateCodexDynamicHeaderProvenance(scenario.profileID, info, ctx, map[string]string{
			"x-codex-window-id": "forged-window",
		})
		require.Errorf(t, err, "mode=%s", mode)
		require.Containsf(t, err.Error(), "动态请求头", "mode=%s", mode)
	}
}

// 客户端没发、但透传机制记录了受信任派生值（例如 copy_header 从 X-Client-Request-Id
// 派生出的 Session_id）时必须放行；值不一致仍要拒。
func TestCodexDynamicHeaderProvenanceAcceptsTrustedDerivedValue(t *testing.T) {
	t.Parallel()

	scenario := codexHeaderScenario{
		profileID:     "codex-cli",
		mode:          dto.HeaderProfilePassthroughModePassthrough,
		injected:      true,
		clientHeaders: map[string]string{},
		passedHeaders: map[string]string{"Session_id": "derived-from-cri"},
	}
	ctx, info := newCodexHeaderContext(t, scenario)

	_, _, err := validateCodexDynamicHeaderProvenance(scenario.profileID, info, ctx, map[string]string{
		"session_id": "derived-from-cri",
	})
	require.NoError(t, err)

	ctx2, info2 := newCodexHeaderContext(t, scenario)
	_, _, err = validateCodexDynamicHeaderProvenance(scenario.profileID, info2, ctx2, map[string]string{
		"session_id": "not-the-derived-value",
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "动态请求头")
}
