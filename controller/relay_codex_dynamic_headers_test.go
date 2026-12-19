package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func codexHeaderProfileStrategy() *dto.HeaderProfileStrategy {
	return &dto.HeaderProfileStrategy{
		Enabled:            true,
		Mode:               dto.HeaderProfileModeFixed,
		SelectedProfileIDs: []string{"codex-cli"},
		Profiles: []dto.HeaderProfile{
			{
				ID:      "codex-cli",
				Name:    "codex-cli",
				Headers: map[string]string{"User-Agent": dto.BuiltinCodexCLIUserAgent},
			},
		},
	}
}

func codexHeaderProfileStrategyWithMode(mode dto.HeaderProfilePassthroughMode) *dto.HeaderProfileStrategy {
	strategy := codexHeaderProfileStrategy()
	strategy.PassthroughMode = mode
	return strategy
}

func newCodexPreflightContext(t *testing.T, settings dto.ChannelOtherSettings, channelID int) (*gin.Context, *relaycommon.RelayInfo, *model.Channel) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)

	channel := &model.Channel{Id: channelID, Type: constant.ChannelTypeOpenAI}
	info := &relaycommon.RelayInfo{
		RelayMode: relayconstant.RelayModeResponses,
		Request:   &dto.OpenAIResponsesRequest{Model: "gpt-5.5"},
	}
	meta := relaycommon.ChannelMeta{
		ChannelOtherSettings: settings,
		ParamOverride:        map[string]interface{}{},
	}
	meta.ChannelId = channelID
	info.ChannelMeta = &meta
	return ctx, info, channel
}

func withWildcardPassHeaders() map[string]interface{} {
	return map[string]interface{}{
		"operations": []interface{}{
			map[string]interface{}{
				"mode":  "pass_headers",
				"value": []interface{}{"X-Codex-*"},
			},
		},
	}
}

// A client that is not Codex sends no dynamic headers. The default policy must
// let it use a channel that only applies a unified header template.
func TestCodexDynamicHeaderPreflightAllowsNonCodexClientByDefault(t *testing.T) {
	settings := dto.ChannelOtherSettings{HeaderProfileStrategy: codexHeaderProfileStrategy()}
	ctx, info, channel := newCodexPreflightContext(t, settings, 221)

	require.Empty(t, missingResponsesCodexDynamicHeaders(ctx, info, channel))

	skip, err := shouldSkipChannelForResponsesToChatCompatibility(ctx, info, channel)
	require.NoError(t, err)
	require.False(t, skip)
}

// 三档模式下都不再因为"渠道没有透传清单"而跳过渠道：缺覆盖不是错误，透传与否
// 由运行期按模式决定（spec §5.3.1、§5.9）。
func TestCodexDynamicHeaderPreflightDoesNotSkipAnyMode(t *testing.T) {
	modes := []dto.HeaderProfilePassthroughMode{
		dto.HeaderProfilePassthroughModeNone,
		dto.HeaderProfilePassthroughModePassthrough,
		dto.HeaderProfilePassthroughModeAuto,
	}

	for _, mode := range modes {
		t.Run(string(mode), func(t *testing.T) {
			settings := dto.ChannelOtherSettings{HeaderProfileStrategy: codexHeaderProfileStrategyWithMode(mode)}
			ctx, info, channel := newCodexPreflightContext(t, settings, 221)
			info.RequestHeaders = map[string]string{"X-Codex-Turn-Metadata": "turn"}

			require.Empty(t, missingResponsesCodexDynamicHeaders(ctx, info, channel))

			skip, err := shouldSkipChannelForResponsesToChatCompatibility(ctx, info, channel)
			require.NoError(t, err)
			require.False(t, skip)
		})
	}
}

// allow_missing 是旧开关，不再短路 require 那条独立的客户端身份门（spec §5.8）。
func TestCodexDynamicHeaderAllowMissingDoesNotShortCircuitIdentityGate(t *testing.T) {
	allow := true
	requireIdentity := true
	settings := dto.ChannelOtherSettings{
		HeaderProfileStrategy:                  codexHeaderProfileStrategy(),
		AllowMissingCodexDynamicRequestHeaders: &allow,
		RequireCodexDynamicHeaderIdentity:      &requireIdentity,
	}
	ctx, info, channel := newCodexPreflightContext(t, settings, 221)

	require.Equal(t, []string{"x-codex-*"}, missingResponsesCodexDynamicHeaders(ctx, info, channel))
}

// Upstreams that prove Codex identity can opt in to the strict sentinel.
func TestCodexDynamicHeaderPreflightRequiresIdentityWhenOptedIn(t *testing.T) {
	requireIdentity := true
	settings := dto.ChannelOtherSettings{
		HeaderProfileStrategy:             codexHeaderProfileStrategy(),
		RequireCodexDynamicHeaderIdentity: &requireIdentity,
	}
	ctx, info, channel := newCodexPreflightContext(t, settings, 221)

	require.Equal(t, []string{"x-codex-*"}, missingResponsesCodexDynamicHeaders(ctx, info, channel))

	info.RequestHeaders = map[string]string{"X-Codex-Turn-Metadata": "turn"}
	info.ChannelMeta.ParamOverride = withWildcardPassHeaders()
	require.Empty(t, missingResponsesCodexDynamicHeaders(ctx, info, channel))
}
