package service

import (
	"errors"
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/types"
	"github.com/stretchr/testify/require"
)

// 上游回答"这个模型我不知道或被停用"是该线路的路由属性，不是客户端请求参数错误：
// 渠道各自把同一个客户端模型映射到不同上游模型名，换一条线路就能成功。旧判定把所有
// 上游 400 归为 parameter/request/ignore，于是一条已经停用该模型的线路永远不会被冷却，
// 每个新请求都要重新撞一次（正式网关 2026-12-29 该形态占错误样本 28%）。
func TestClassifyChannelHealthFailureTreatsDisabledModelAsRouteFailure(t *testing.T) {
	cases := []struct {
		name string
		err  *types.NewAPIError
	}{
		{
			name: "upstream_400_unknown_or_disabled_model",
			err: types.WithOpenAIError(types.OpenAIError{
				Message: `Qoder CN: unknown or disabled model "efficient"`,
				Type:    "invalid_request_error",
			}, http.StatusBadRequest),
		},
		{
			name: "upstream_500_unknown_or_disabled_model",
			err: types.WithOpenAIError(types.OpenAIError{
				Message: `Qoder CN: unknown or disabled model "Efficient"`,
				Type:    "api_error",
				Code:    "api_error",
			}, http.StatusInternalServerError),
		},
		{
			name: "upstream_404_model_not_found",
			err: types.NewErrorWithStatusCode(
				errors.New("model not found"),
				types.ErrorCodeModelNotFound,
				http.StatusNotFound,
			),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			decision := ClassifyChannelHealthFailure(nil, nil, tc.err)
			require.Equal(t, "model_unavailable", decision.Class)
			require.Equal(t, "cooldown", decision.HealthAction)
			require.True(t, decision.Immediate, "停用模型是确定性的，不需要等连续失败阈值")
			require.Equal(t, "retry", decision.RequestRetry, "换渠道仍应继续")
			require.Equal(t, "suppress", decision.AutoBanAction, "只冷却该线路，不禁用整个渠道")
		})
	}
}

// 边界钉：真正的请求级错误必须继续留在 parameter/request/ignore，否则客户端发超长
// 请求或畸形参数会把好渠道一起冷却掉。
func TestClassifyChannelHealthFailureKeepsRequestLevelErrorsOutOfRouteCooldown(t *testing.T) {
	promptTooLong := types.WithOpenAIError(types.OpenAIError{
		Message: "prompt is too long: about 262851 tokens, more than efficient's context window of 200000",
		Type:    "invalid_request_error",
	}, http.StatusBadRequest)
	promptDecision := ClassifyChannelHealthFailure(nil, nil, promptTooLong)
	require.Equal(t, ChannelHealthFailureClassParameter, promptDecision.Class)
	require.Equal(t, "request", promptDecision.Scope)
	require.Equal(t, "ignore", promptDecision.HealthAction)

	unknownParameter := types.WithOpenAIError(types.OpenAIError{
		Message: "Invalid 'temperature': unknown parameter",
		Type:    "invalid_request_error",
		Code:    "unknown_parameter",
	}, http.StatusBadRequest)
	parameterDecision := ClassifyChannelHealthFailure(nil, nil, unknownParameter)
	require.Equal(t, ChannelHealthFailureClassParameter, parameterDecision.Class)
	require.Equal(t, "ignore", parameterDecision.HealthAction)
}
