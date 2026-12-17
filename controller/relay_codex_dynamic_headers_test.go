package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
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

// A Codex client whose dynamic headers are not covered by pass_headers is
// still rejected: forwarding nothing would silently break session continuity.
func TestCodexDynamicHeaderPreflightRequiresCoverageForCodexClient(t *testing.T) {
	settings := dto.ChannelOtherSettings{HeaderProfileStrategy: codexHeaderProfileStrategy()}
	ctx, info, channel := newCodexPreflightContext(t, settings, 221)
	info.RequestHeaders = map[string]string{"X-Codex-Turn-Metadata": "turn"}

	require.Equal(t, []string{"x-codex-turn-metadata"}, missingResponsesCodexDynamicHeaders(ctx, info, channel))

	info.ChannelMeta.ParamOverride = withWildcardPassHeaders()
	require.Empty(t, missingResponsesCodexDynamicHeaders(ctx, info, channel))
}

// The legacy opt-out skips the routing preflight entirely.
func TestCodexDynamicHeaderPreflightHonoursChannelOptOut(t *testing.T) {
	allow := true
	settings := dto.ChannelOtherSettings{
		HeaderProfileStrategy:                  codexHeaderProfileStrategy(),
		AllowMissingCodexDynamicRequestHeaders: &allow,
	}
	ctx, info, channel := newCodexPreflightContext(t, settings, 221)
	info.RequestHeaders = map[string]string{"X-Codex-Turn-Metadata": "turn"}

	require.Empty(t, missingResponsesCodexDynamicHeaders(ctx, info, channel))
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
