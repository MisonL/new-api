package service

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// relaykit 的请求管线会用 context.WithValue 包装上下文（convdiag.WithCollector），
// 宿主媒体解析钩子里的 ctx.(*gin.Context) 断言会失败，文件源不会登记到请求
// 清理列表、请求内去重也失效（LOCAL_PATCHES P-4.40）。
func TestConvertRequestRecoversGinContextForMediaResolver(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	request := &dto.GeneralOpenAIRequest{
		Model: "claude-test",
		Messages: []dto.Message{{
			Role: "user",
			Content: []dto.MediaContent{{
				Type:     dto.ContentTypeImageURL,
				ImageUrl: &dto.MessageImageUrl{Url: "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="},
			}},
		}},
	}
	info := &relaycommon.RelayInfo{
		OriginModelName: request.Model,
		RelayFormat:     types.RelayFormatOpenAI,
		Request:         request,
		ChannelMeta:     &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeAnthropic, UpstreamModelName: request.Model},
	}
	_, err := ConvertRequest(c, info, types.RelayFormatClaude, request)
	require.NoError(t, err)
	_, registered := c.Get(string(constant.ContextKeyFileSourcesToCleanup))
	require.True(t, registered, "媒体解析必须看到 gin 上下文，文件源才会登记进请求清理列表")
}
