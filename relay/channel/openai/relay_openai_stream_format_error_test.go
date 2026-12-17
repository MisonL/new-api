package openai

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 末帧在扫描期间不经过 HandleStreamFormat，只在流结束后由 sendStreamData
// 下发。转换失败原先被 `_ =`吞掉：客户端收不到末帧，请求却按成功结算。
func TestOaiStreamHandlerFailsWhenFinalFrameCannotBeConverted(t *testing.T) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	info := newErrorFrameRelayInfo()
	info.ChannelSetting = dto.ChannelSettings{ForceFormat: true}

	body := buildErrorFrameStream(`{"id":"first","choices":[]}`, `{not-json}`)
	_, apiErr := OaiStreamHandler(c, info, newErrorFrameResponse(body))
	require.NotNil(t, apiErr, "末帧无法转换为 JSON时不得按成功结算")
}

// 格式转换错误发生在 data handler协程，而 [DONE]由扫描协程并发写入
// Done。SetEndReason是 once语义，Done先到时会吞掉后续 Stop；错误必须
// 另存一份并优先返回。
func TestOaiStreamHandlerFailsWhenConvertedFramePrecedesDone(t *testing.T) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	info := newErrorFrameRelayInfo()
	info.ChannelSetting = dto.ChannelSettings{ForceFormat: true}

	body := buildErrorFrameStream(
		`{"id":"first","choices":[]}`,
		`{not-json}`,
		`{"id":"third","choices":[]}`,
	)
	_, apiErr := OaiStreamHandler(c, info, newErrorFrameResponse(body))
	require.NotNil(t, apiErr, "坏帧被排到下发位置后，错误不得因 [DONE]先到而丢失")
}
