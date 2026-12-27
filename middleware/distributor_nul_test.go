// NUL 兼容必须发生在任何 JSON 扫描之前：Distribute 的选渠探测
// （getModelRequest -> ProbeTopLevelStringFields）对 JSON 字符串里的控制字符直接报错，
// 若清洗挂在后面的 GetAndValidateRequest，raw NUL 请求在选渠阶段就 400，修复不生效。
package middleware

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestDistributeSanitizesNULRequestBodyBeforeChannelSelection(t *testing.T) {
	db := setupDistributorBootstrapTestDB(t)

	channel := &model.Channel{
		Id:     2411,
		Type:   constant.ChannelTypeOpenAI,
		Key:    "nul-chain-key",
		Status: common.ChannelStatusEnabled,
		Name:   "nul-chain-channel",
		Models: "gpt-5.5",
		Group:  "default",
	}
	require.NoError(t, db.Create(channel).Error)
	require.NoError(t, channel.AddAbilities(nil))
	model.InitChannelCache()

	tests := []struct {
		name string
		body []byte
	}{
		{
			// raw NUL 0x00 直接出现在 JSON 字符串里（协议非法，客户端误发）。
			name: "raw NUL",
			body: []byte(`{"model":"gpt-5.5","messages":[{"role":"user","content":"ok"}],"note":"tail` + "\x00" + `"}`),
		},
		{
			// 活动转义：JSON 合法，解码后是 NUL 字符。
			name: "active escape",
			body: []byte(`{"model":"gpt-5.5","messages":[{"role":"user","content":"ok"}],"note":"tail\u0000"}`),
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			var downstreamBody []byte
			var downstreamSanitized bool
			reached := false

			recorder := httptest.NewRecorder()
			router := gin.New()
			router.Use(func(c *gin.Context) {
				common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
				common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
				c.Next()
			})
			router.POST("/v1/chat/completions", Distribute(), func(c *gin.Context) {
				reached = true
				storage, err := common.GetBodyStorage(c)
				require.NoError(t, err)
				downstreamBody, err = io.ReadAll(storage)
				require.NoError(t, err)
				downstreamSanitized = common.JSONRequestBodyWasSanitized(c)
				c.Status(http.StatusOK)
			})

			request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(testCase.body))
			request.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(recorder, request)

			require.True(t, reached, "带 NUL 的请求必须在选渠前完成清洗，不能停在 Distribute：%s", recorder.Body.String())
			require.Equal(t, http.StatusOK, recorder.Code)
			require.True(t, downstreamSanitized, "下游必须能看到清洗已发生的标记")
			require.NotContains(t, string(downstreamBody), "\x00")

			var decoded map[string]any
			require.NoError(t, common.Unmarshal(downstreamBody, &decoded))
			require.Equal(t, "tail\ufffd", decoded["note"])
		})
	}
}
