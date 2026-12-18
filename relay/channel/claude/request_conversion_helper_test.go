package claude

import (
	"fmt"
	"net/http"
	"net/http/httptest"

	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

// convertOpenAIRequestToClaude drives the production entry point the way the
// chat handler does: reasoning-model suffix parsing (helper filler) then
// Adaptor.ConvertOpenAIRequest → service.ConvertRequest → relaykit. The legacy
// local request converter has been deleted; tests exercise only the path
// production uses. A nil context gets a fresh test context so the converter's
// media resolver still sees a request.
func convertOpenAIRequestToClaude(c *gin.Context, request dto.GeneralOpenAIRequest) (*dto.ClaudeRequest, error) {
	if c == nil {
		gin.SetMode(gin.TestMode)
		c, _ = gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	}
	info := &relaycommon.RelayInfo{
		OriginModelName: request.Model,
		RelayFormat:     types.RelayFormatOpenAI,
		Request:         &request,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:       constant.ChannelTypeAnthropic,
			UpstreamModelName: request.Model,
		},
	}
	if err := helper.ApplyReasoningModelSuffix(c, info, &request); err != nil {
		return nil, err
	}
	result, err := (&Adaptor{}).ConvertOpenAIRequest(c, info, &request)
	if err != nil {
		return nil, err
	}
	claudeRequest, ok := result.(*dto.ClaudeRequest)
	if !ok {
		return nil, fmt.Errorf("unexpected conversion result %T", result)
	}
	return claudeRequest, nil
}
