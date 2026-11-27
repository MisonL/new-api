package relay

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/relay/channel/claude"
	"github.com/QuantumNous/new-api/relay/channel/mistral"
	"github.com/QuantumNous/new-api/relay/channel/xai"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// Rerank is not part of the Claude Messages, xAI chat completions or Mistral
// chat completions protocols. These channels must fail the conversion locally
// instead of serialising a null request body and posting it upstream.
func TestRerankConversionRejectsUnsupportedChannelProtocols(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		name    string
		adaptor channel.Adaptor
	}{
		{name: "claude", adaptor: &claude.Adaptor{}},
		{name: "xai", adaptor: &xai.Adaptor{}},
		{name: "mistral", adaptor: &mistral.Adaptor{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			converted, err := tc.adaptor.ConvertRerankRequest(ctx, relayconstant.RelayModeRerank, dto.RerankRequest{
				Model:     "rerank-test-model",
				Query:     "query",
				Documents: []any{"document"},
			})
			require.Nil(t, converted)
			require.NotNil(t, err)
			require.True(t, errors.Is(err, service.ErrProtocolConversionUnsupported))
			require.Contains(t, err.Error(), "rerank")
		})
	}
}

func TestRerankHelperFailsConversionForUnsupportedChannelProtocols(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		name        string
		channelType int
	}{
		{name: "claude", channelType: constant.ChannelTypeAnthropic},
		{name: "xai", channelType: constant.ChannelTypeXai},
		{name: "mistral", channelType: constant.ChannelTypeMistral},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/rerank", nil)
			common.SetContextKey(ctx, constant.ContextKeyChannelId, 6110)
			common.SetContextKey(ctx, constant.ContextKeyChannelType, tc.channelType)
			common.SetContextKey(ctx, constant.ContextKeyChannelKey, "sk-test-rerank")
			common.SetContextKey(ctx, constant.ContextKeyChannelModelMapping, "")
			info := &relaycommon.RelayInfo{
				RelayMode:       relayconstant.RelayModeRerank,
				OriginModelName: "rerank-test-model",
				Request: &dto.RerankRequest{
					Model:     "rerank-test-model",
					Query:     "query",
					Documents: []any{"document"},
				},
			}

			err := RerankHelper(ctx, info)

			require.NotNil(t, err)
			require.Equal(t, types.ErrorCodeConvertRequestFailed, err.GetErrorCode())
			require.True(t, types.IsSkipRetryError(err))
			require.True(t, errors.Is(err, service.ErrProtocolConversionUnsupported))
		})
	}
}
