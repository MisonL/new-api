package service

import (
	"errors"
	"net/http"
	"testing"
	"time"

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
			// 健康层不再对本请求追加线路排除；本请求最终是否换渠道仍由 shouldRetry
			// 决定（确定性模型缺失门会把部分 400/404 文案钉在当前渠道上）。
			require.Equal(t, "retry", decision.RequestRetry)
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

// 评审第一轮的两条误伤面必须钉住：
//   - 网关自己也用 types.ErrorCodeModelNotFound 表达"此刻没有空闲渠道"（本地选路失败），
//     这类本地错误不能被算成线路死亡；
//   - 参数名里带 model 的 400（unknown model_name field）是请求级问题，不能冷却线路。
func TestClassifyChannelHealthFailureDoesNotCoolLocalOrParameterErrors(t *testing.T) {
	localNoChannel := types.NewErrorWithStatusCode(
		errors.New("no available channel for model gpt-6.2-sol"),
		types.ErrorCodeModelNotFound,
		http.StatusServiceUnavailable,
	)
	localDecision := ClassifyChannelHealthFailure(nil, nil, localNoChannel)
	require.NotEqual(t, ChannelHealthFailureClassModelUnavailable, localDecision.Class)
	require.Equal(t, ChannelHealthFailureClassGateway, localDecision.Class)

	unknownField := types.WithOpenAIError(types.OpenAIError{
		Message: "Invalid request body: unknown model_name field provided",
		Type:    "invalid_request_error",
	}, http.StatusBadRequest)
	fieldDecision := ClassifyChannelHealthFailure(nil, nil, unknownField)
	require.NotEqual(t, ChannelHealthFailureClassModelUnavailable, fieldDecision.Class)
	require.Equal(t, ChannelHealthFailureClassParameter, fieldDecision.Class)
}

// 新分支排在凭证/限流之前时，会把 429 的 Retry-After 冷却和凭证级线路归因一起吃掉，
// 所以这两类必须仍由原有分支判定。
func TestClassifyChannelHealthFailureKeepsAuthAndRateLimitAheadOfModelUnavailable(t *testing.T) {
	rateLimited := types.WithOpenAIError(types.OpenAIError{
		Message: "model is disabled, retry later",
		Type:    "rate_limit_error",
	}, http.StatusTooManyRequests)
	rateLimited.RetryAfterSeconds = 120
	rateDecision := ClassifyChannelHealthFailure(nil, nil, rateLimited)
	require.Equal(t, ChannelHealthFailureClassRateLimit, rateDecision.Class)
	require.Equal(t, time.Duration(120)*time.Second, rateDecision.Cooldown,
		"429 必须沿用上游 Retry-After，不能被固定冷却时长覆盖")

	authFailure := types.WithOpenAIError(types.OpenAIError{
		Message: "authentication failed: model not found for this api key",
		Type:    "authentication_error",
	}, http.StatusUnauthorized)
	authDecision := ClassifyChannelHealthFailure(nil, nil, authFailure)
	require.NotEqual(t, ChannelHealthFailureClassModelUnavailable, authDecision.Class)
}

// 模型名插在中间的真实写法（Ollama、带反引号的停用文案）也要归到线路死亡。
func TestClassifyChannelHealthFailureCoversQuotedModelWordings(t *testing.T) {
	ollama := types.WithOpenAIError(types.OpenAIError{
		Message: "model 'qwen3:32b' not found",
		Type:    "invalid_request_error",
	}, http.StatusNotFound)
	ollamaDecision := ClassifyChannelHealthFailure(nil, nil, ollama)
	require.Equal(t, ChannelHealthFailureClassModelUnavailable, ollamaDecision.Class)
	require.Equal(t, "cooldown", ollamaDecision.HealthAction)

	disabled := types.WithOpenAIError(types.OpenAIError{
		Message: "The model grok-9 is disabled on this workspace",
		Type:    "invalid_request_error",
	}, http.StatusBadRequest)
	disabledDecision := ClassifyChannelHealthFailure(nil, nil, disabled)
	require.Equal(t, ChannelHealthFailureClassModelUnavailable, disabledDecision.Class)
}

// 排除表与邻接窗口两侧都必须有牙（评审注入 I5/I6 证明旧用例挡不住删排除项）。
func TestClassifyChannelHealthFailureModelUnavailableWindowAndExclusions(t *testing.T) {
	positives := []struct {
		name    string
		message string
		status  int
	}{
		{"lists_available_models_with_tokens", "Model not found. Available models: gpt-4o (128000 tokens)", http.StatusBadRequest},
		{"hedged_not_found_or_not_supported", "The model gpt-6x was not found or not supported", http.StatusBadRequest},
		{"disabled_for_plan_with_token_balance", "This model is disabled for your plan (0 tokens remaining)", http.StatusBadRequest},
		{"ollama_quoted_name", "model 'qwen3:32b' not found", http.StatusNotFound},
	}
	for _, tc := range positives {
		t.Run("cool_"+tc.name, func(t *testing.T) {
			err := types.WithOpenAIError(types.OpenAIError{Message: tc.message, Type: "invalid_request_error"}, tc.status)
			decision := ClassifyChannelHealthFailure(nil, nil, err)
			require.Equal(t, ChannelHealthFailureClassModelUnavailable, decision.Class, tc.message)
			require.Equal(t, "cooldown", decision.HealthAction)
			require.True(t, decision.Immediate)
		})
	}

	negatives := []struct {
		name    string
		message string
		status  int
	}{
		{"route_not_found_with_model_after", "upstream route not found for this model request", http.StatusBadGateway},
		{"payload_field_not_found_in_model_message", "failed to parse upstream payload, required field not found in model message", http.StatusInternalServerError},
		{"previous_response_not_found", "Previous response with id 'resp_1' not found for model gpt-5", http.StatusBadRequest},
		{"tool_not_found_in_model_list", "Tool 'web_search' not found in the model's tool list", http.StatusBadRequest},
		{"uploaded_file_not_found_semicolon", "uploaded file not found; model gpt-4o cannot read it", http.StatusBadRequest},
		{"unknown_model_field_is_parameter", "Invalid request: unknown model field in body", http.StatusBadRequest},
		{"capacity_wording", "The model is at capacity, please retry later", http.StatusServiceUnavailable},
	}
	for _, tc := range negatives {
		t.Run("keep_"+tc.name, func(t *testing.T) {
			err := types.WithOpenAIError(types.OpenAIError{Message: tc.message, Type: "invalid_request_error"}, tc.status)
			decision := ClassifyChannelHealthFailure(nil, nil, err)
			require.NotEqual(t, ChannelHealthFailureClassModelUnavailable, decision.Class, tc.message)
		})
	}
}

// 第四轮评审（两条独立评审线在同一处收敛：跨句邻接、引号缺失、裸子串碰撞）。
// 每一组都要能被注入打断：放宽点号规则会让跨句用例变红，去掉短语支的 \b 收口会让
// "unknown model namespace" 变红，去掉 gap 里的双引号会让带引号的模型名变红。
func TestClassifyChannelHealthFailureModelUnavailableRound4Boundaries(t *testing.T) {
	positives := []struct {
		name    string
		message string
		status  int
	}{
		{"dotted_model_name_before_not_found", "The model gpt-4.1 was not found", http.StatusBadRequest},
		{"double_quoted_model_name", "The model \"gpt-4o\" does not exist", http.StatusNotFound},
		{"was_disabled_wording", "The model grok-9 was disabled by the provider", http.StatusBadRequest},
		{"plural_no_such_models", "No such models were found for this deployment", http.StatusBadRequest},
	}
	for _, tc := range positives {
		t.Run("cool_"+tc.name, func(t *testing.T) {
			err := types.WithOpenAIError(types.OpenAIError{Message: tc.message, Type: "invalid_request_error"}, tc.status)
			decision := ClassifyChannelHealthFailure(nil, nil, err)
			require.Equal(t, ChannelHealthFailureClassModelUnavailable, decision.Class, tc.message)
			require.True(t, decision.Immediate)
		})
	}

	negatives := []struct {
		name    string
		message string
		status  int
	}{
		// 句号后接空格 = 句子结束，谓语属于下一句，不能缝成相邻。
		{"cross_sentence_after_period", "The model responded normally. The referenced field not found in cache", http.StatusInternalServerError},
		// 短语必须以词边界收口，否则与 "namespace" 这类同前缀单词碰撞。
		{"unknown_model_namespace_word", "unknown model namespace provided for this route", http.StatusBadRequest},
		// 逗号不是 gap 字符。
		{"comma_ends_the_gap", "The model list is long, not found elsewhere", http.StatusBadRequest},
	}
	for _, tc := range negatives {
		t.Run("keep_"+tc.name, func(t *testing.T) {
			err := types.WithOpenAIError(types.OpenAIError{Message: tc.message, Type: "invalid_request_error"}, tc.status)
			decision := ClassifyChannelHealthFailure(nil, nil, err)
			require.NotEqual(t, ChannelHealthFailureClassModelUnavailable, decision.Class, tc.message)
		})
	}
}

// 状态码白名单收紧后必须还能挡住「谓语先于 model」的 500 文案：这类错误属于网关态，
// 要走 threshold=3 的连续观测，不能被 model_unavailable 的 Immediate 单点冷却。
func TestClassifyChannelHealthFailureModelUnavailableStatusWhitelist(t *testing.T) {
	positives := []struct {
		name    string
		message string
		status  int
	}{
		{"colon_form_model_not_found", "Model not found: gpt-4o", http.StatusInternalServerError},
	}
	for _, tc := range positives {
		t.Run("cool_"+tc.name, func(t *testing.T) {
			err := types.WithOpenAIError(types.OpenAIError{Message: tc.message, Type: "invalid_request_error"}, tc.status)
			decision := ClassifyChannelHealthFailure(nil, nil, err)
			require.Equal(t, ChannelHealthFailureClassModelUnavailable, decision.Class, tc.message)
			require.True(t, decision.Immediate)
		})
	}

	negatives := []struct {
		name    string
		message string
		status  int
	}{
		{"route_not_found_before_model", "Route not found for model gpt-4o", http.StatusBadRequest},
		{"no_deployment_found_for_model", "No deployment found for model gpt-4o", http.StatusNotFound},
		{"gateway_500_route_wording_keeps_threshold", "Route not found for model gpt-4o; upstream hiccup", http.StatusInternalServerError},
	}
	for _, tc := range negatives {
		t.Run("keep_"+tc.name, func(t *testing.T) {
			err := types.WithOpenAIError(types.OpenAIError{Message: tc.message, Type: "invalid_request_error"}, tc.status)
			decision := ClassifyChannelHealthFailure(nil, nil, err)
			require.NotEqual(t, ChannelHealthFailureClassModelUnavailable, decision.Class, tc.message)
			require.False(t, decision.Immediate, tc.message)
		})
	}
}

// 第二条评审线（渠道健康分类）第三轮探针实测的形状，逐条钉住：
// 漏判（双引号 / 方括号 / 圆括号 / @ 后缀 / 超 60 字节窗口 / 单复数）与
// 误伤（no such model_name 参数名、多行错误体、句号后另起一句、逗号子句）。
func TestClassifyChannelHealthFailureModelUnavailableProbeShapes(t *testing.T) {
	positives := []struct {
		name    string
		message string
		status  int
	}{
		{"vertex_double_quoted_id", "Model \"text-bison-001\" not found", http.StatusNotFound},
		{"bracketed_id", "Requested model [gpt-4o] not found", http.StatusBadRequest},
		{"parenthesised_id", "The model (claude-3-5) is not found", http.StatusBadRequest},
		{"at_suffix_version", "The model gemini-2.5-pro@1 was disabled", http.StatusBadRequest},
		{"bedrock_arn_inner_model_word", "The model arn:aws:bedrock:us-east-1:123456789012:provisioned-model/my-team-copy is not found", http.StatusNotFound},
		{"long_id_over_60_bytes", "The model gpt-4o-2024-08-06-via-amazon-bedrock-us-east-1-account-123456789012-snapshot-42 is not found", http.StatusNotFound},
		{"plural_phrase_no_such_models_available", "No such models available in this region", http.StatusBadRequest},
		{"singular_no_such_model", "No such model available in this region", http.StatusBadRequest},
	}
	for _, tc := range positives {
		t.Run("cool_"+tc.name, func(t *testing.T) {
			err := types.WithOpenAIError(types.OpenAIError{Message: tc.message, Type: "invalid_request_error"}, tc.status)
			decision := ClassifyChannelHealthFailure(nil, nil, err)
			require.Equal(t, ChannelHealthFailureClassModelUnavailable, decision.Class, tc.message)
		})
	}

	negatives := []struct {
		name    string
		message string
		status  int
	}{
		{"model_name_is_a_parameter", "Invalid request: no such model_name parameter", http.StatusBadRequest},
		{"multiline_body_period_then_new_sentence", "Invalid model specified.\nPlease consult the docs.\nError: not found", http.StatusInternalServerError},
		{"newline_separated_clause_lines", "The model is supported\nvalidation error\nfield 'x' not found", http.StatusBadRequest},
		{"two_sentences_period_space", "The model is fine. Resource not found.", http.StatusBadRequest},
	}
	for _, tc := range negatives {
		t.Run("keep_"+tc.name, func(t *testing.T) {
			err := types.WithOpenAIError(types.OpenAIError{Message: tc.message, Type: "invalid_request_error"}, tc.status)
			decision := ClassifyChannelHealthFailure(nil, nil, err)
			require.NotEqual(t, ChannelHealthFailureClassModelUnavailable, decision.Class, tc.message)
			require.False(t, decision.Immediate, tc.message)
		})
	}
}
