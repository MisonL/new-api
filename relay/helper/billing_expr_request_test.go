package helper

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	hostdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestResolveIncomingBillingExprRequestInput(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	ctx.Request.Header.Set("Content-Type", "application/json")

	body := []byte(`{"service_tier":"fast"}`)
	ctx.Request.Body = io.NopCloser(bytes.NewReader(body))
	ctx.Set(common.KeyRequestBody, body)

	info := &relaycommon.RelayInfo{
		RequestHeaders: map[string]string{"Content-Type": "application/json"},
	}

	input, err := ResolveIncomingBillingExprRequestInput(`tier("base", p * 4 + c * 20)`, ctx, info)
	require.NoError(t, err)
	require.Equal(t, body, input.Body)
	require.Equal(t, "application/json", input.Headers["content-type"])
}

func TestBuildBillingExprRequestInputFromRequest(t *testing.T) {
	request := &dto.GeneralOpenAIRequest{
		Model:  "gemini-3.1-pro-preview",
		Stream: lo.ToPtr(true),
		Messages: []dto.Message{
			{
				Role:    "user",
				Content: "hi",
			},
		},
		MaxTokens: lo.ToPtr(uint(3000)),
	}

	input, err := BuildBillingExprRequestInputFromRequest(request, map[string]string{
		"Content-Type": "application/json",
		"X-Test":       "1",
	})
	require.NoError(t, err)
	require.Equal(t, "application/json", input.Headers["Content-Type"])
	require.Equal(t, "1", input.Headers["X-Test"])
	require.True(t, gjson.GetBytes(input.Body, "stream").Bool())
	require.Equal(t, "user", gjson.GetBytes(input.Body, "messages.0.role").String())
	require.Equal(t, float64(3000), gjson.GetBytes(input.Body, "max_tokens").Float())
}

func TestResolveIncomingBillingExprRequestInputMergesHeadersCaseInsensitively(t *testing.T) {
	input, err := ResolveIncomingBillingExprRequestInput(`tier("base", p * 4)`, nil, &relaycommon.RelayInfo{
		RequestHeaders: map[string]string{"X-Test": "base"},
		BillingRequestInput: &billingexpr.RequestInput{
			Headers: map[string]string{"x-test": "override"},
		},
	})
	require.NoError(t, err)
	require.Equal(t, map[string]string{"x-test": "override"}, input.Headers)
}

func TestResolveIncomingBillingExprRequestInputRejectsOpaqueResponsesReplay(t *testing.T) {
	metadata := common.ResponsesRequestMetadata{
		Model:                     "gpt-5",
		HasOpaqueEncryptedContent: true,
	}
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	input, err := ResolveIncomingBillingExprRequestInput(
		`tier("base", p * (param("service_tier") == "fast" ? 2 : 1))`, ctx, &relaycommon.RelayInfo{
			Request: hostdto.NewOpaqueOpenAIResponsesRequest(metadata),
		})
	require.ErrorIs(t, err, ErrOpaqueResponsesTieredBillingUnsupported)
	require.Empty(t, input.Body)
}

// Codex 等 Agent 的多轮 Responses 会把上一轮的加密推理原样回传（opaque
// replay）。仅用 token 变量与头部的表达式不读请求体，必须照常计费，
// 不能因为回放形态把整类模型打成不可用。
func TestResolveIncomingBillingExprRequestInputAllowsNonParamExprForOpaqueReplay(t *testing.T) {
	metadata := common.ResponsesRequestMetadata{Model: "gpt-5", HasOpaqueEncryptedContent: true}
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	input, err := ResolveIncomingBillingExprRequestInput(
		`tier("base", p * 4 + c * 20 + cr * 0.4)`, ctx, &relaycommon.RelayInfo{
			Request:        hostdto.NewOpaqueOpenAIResponsesRequest(metadata),
			RequestHeaders: map[string]string{"X-Test": "1"},
		})
	require.NoError(t, err)
	require.Empty(t, input.Body)
	require.Equal(t, "1", input.Headers["x-test"])
}

func TestBuildBillingExprRequestInputFromRequestRejectsOpaqueResponsesReplay(t *testing.T) {
	request := hostdto.NewOpaqueOpenAIResponsesRequest(common.ResponsesRequestMetadata{
		Model:                     "gpt-5",
		HasOpaqueEncryptedContent: true,
	})
	input, err := BuildBillingExprRequestInputFromRequest(request, nil)
	require.ErrorIs(t, err, ErrOpaqueResponsesTieredBillingUnsupported)
	require.Empty(t, input.Body)
}
