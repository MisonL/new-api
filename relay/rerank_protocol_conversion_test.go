package relay

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/relay/channel/aws"
	"github.com/QuantumNous/new-api/relay/channel/baidu"
	"github.com/QuantumNous/new-api/relay/channel/baidu_v2"
	"github.com/QuantumNous/new-api/relay/channel/claude"
	"github.com/QuantumNous/new-api/relay/channel/codex"
	"github.com/QuantumNous/new-api/relay/channel/coze"
	"github.com/QuantumNous/new-api/relay/channel/deepseek"
	"github.com/QuantumNous/new-api/relay/channel/dify"
	"github.com/QuantumNous/new-api/relay/channel/gemini"
	"github.com/QuantumNous/new-api/relay/channel/jimeng"
	"github.com/QuantumNous/new-api/relay/channel/minimax"
	"github.com/QuantumNous/new-api/relay/channel/mistral"
	"github.com/QuantumNous/new-api/relay/channel/mokaai"
	"github.com/QuantumNous/new-api/relay/channel/ollama"
	"github.com/QuantumNous/new-api/relay/channel/palm"
	"github.com/QuantumNous/new-api/relay/channel/perplexity"
	"github.com/QuantumNous/new-api/relay/channel/replicate"
	"github.com/QuantumNous/new-api/relay/channel/submodel"
	"github.com/QuantumNous/new-api/relay/channel/tencent"
	"github.com/QuantumNous/new-api/relay/channel/vertex"
	"github.com/QuantumNous/new-api/relay/channel/volcengine"
	"github.com/QuantumNous/new-api/relay/channel/xai"
	"github.com/QuantumNous/new-api/relay/channel/xunfei"
	"github.com/QuantumNous/new-api/relay/channel/zhipu"
	"github.com/QuantumNous/new-api/relay/channel/zhipu_4v"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// These channel protocols have no rerank support. They must fail the
// conversion locally instead of serialising a null request body and posting it
// upstream.
func TestRerankConversionRejectsUnsupportedChannelProtocols(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		name    string
		adaptor channel.Adaptor
	}{
		{name: "claude", adaptor: &claude.Adaptor{}},
		{name: "xai", adaptor: &xai.Adaptor{}},
		{name: "mistral", adaptor: &mistral.Adaptor{}},
		{name: "aws", adaptor: &aws.Adaptor{}},
		{name: "ollama", adaptor: &ollama.Adaptor{}},
		{name: "baidu", adaptor: &baidu.Adaptor{}},
		{name: "dify", adaptor: &dify.Adaptor{}},
		{name: "zhipu_4v", adaptor: &zhipu_4v.Adaptor{}},
		{name: "deepseek", adaptor: &deepseek.Adaptor{}},
		{name: "xunfei", adaptor: &xunfei.Adaptor{}},
		{name: "gemini", adaptor: &gemini.Adaptor{}},
		{name: "mokaai", adaptor: &mokaai.Adaptor{}},
		{name: "vertex", adaptor: &vertex.Adaptor{}},
		{name: "volcengine", adaptor: &volcengine.Adaptor{}},
		{name: "minimax", adaptor: &minimax.Adaptor{}},
		{name: "tencent", adaptor: &tencent.Adaptor{}},
		{name: "zhipu", adaptor: &zhipu.Adaptor{}},
		{name: "palm", adaptor: &palm.Adaptor{}},
		{name: "perplexity", adaptor: &perplexity.Adaptor{}},
		{name: "codex", adaptor: &codex.Adaptor{}},
		{name: "coze", adaptor: &coze.Adaptor{}},
		{name: "jimeng", adaptor: &jimeng.Adaptor{}},
		{name: "replicate", adaptor: &replicate.Adaptor{}},
		{name: "baidu_v2", adaptor: &baidu_v2.Adaptor{}},
		{name: "submodel", adaptor: &submodel.Adaptor{}},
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
			// A protocol-level conversion failure is mapped to the shared
			// mapping error so the relay loop can fail over without spending
			// the retry budget; it must not carry SkipRetry, which would stop
			// the failover instead.
			require.Equal(t, types.ErrorCodeChannelModelMappedError, err.GetErrorCode())
			require.Equal(t, http.StatusServiceUnavailable, err.StatusCode)
			require.False(t, types.IsSkipRetryError(err))
			require.True(t, errors.Is(err, service.ErrProtocolConversionUnsupported))
		})
	}
}
