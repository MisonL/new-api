package controller

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"

	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// terminalErrorUpstream 为单次用例固定返回一个错误响应，并记录被调用次数。
// 每个渠道一条，选择结果通过响应里的哨兵字符串归属到具体尝试。
type terminalErrorUpstream struct {
	server *httptest.Server
	mu     sync.Mutex
	calls  int
}

func newTerminalErrorUpstream(t *testing.T, status int, message string, retryAfter string) *terminalErrorUpstream {
	t.Helper()
	upstream := &terminalErrorUpstream{}
	body := fmt.Sprintf(`{"error":{"message":%q,"type":"invalid_request_error"}}`, message)
	upstream.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		upstream.mu.Lock()
		upstream.calls++
		upstream.mu.Unlock()
		if retryAfter != "" {
			w.Header().Set("Retry-After", retryAfter)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(upstream.server.Close)
	return upstream
}

func (u *terminalErrorUpstream) callCount() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.calls
}

const terminalErrorRequestBody = `{"model":"` + toolRepairProbeModel + `","messages":[{"role":"user","content":"hi"}]}`

// withTerminalErrorRetrySettings 固定重试预算、错误日志与可重试状态码区间，
// 让多尝试场景不依赖其它用例遗留的全局状态。
func withTerminalErrorRetrySettings(t *testing.T, retryTimes int) {
	t.Helper()
	previousRetryTimes := common.RetryTimes
	previousErrorLogEnabled := constant.ErrorLogEnabled
	previousRanges := operation_setting.AutomaticRetryStatusCodeRanges()
	common.RetryTimes = retryTimes
	constant.ErrorLogEnabled = true
	operation_setting.SetAutomaticRetryStatusCodeRanges([]operation_setting.StatusCodeRange{
		{Start: 100, End: 199},
		{Start: 300, End: 599},
	})
	t.Cleanup(func() {
		common.RetryTimes = previousRetryTimes
		constant.ErrorLogEnabled = previousErrorLogEnabled
		operation_setting.SetAutomaticRetryStatusCodeRanges(previousRanges)
	})
}

func createTerminalErrorChannel(t *testing.T, harness *toolRepairHarness, id int, channelPriority int64, baseURL string) *model.Channel {
	t.Helper()
	priority := channelPriority
	weight := uint(1)
	autoBan := 0
	channel := &model.Channel{
		Id:       id,
		Name:     fmt.Sprintf("terminal-error-%d", id),
		Key:      fmt.Sprintf("terminal-error-key-%d", id),
		Type:     constant.ChannelTypeOpenAI,
		Status:   common.ChannelStatusEnabled,
		Group:    "default",
		Models:   toolRepairProbeModel,
		BaseURL:  &baseURL,
		Priority: &priority,
		Weight:   &weight,
		AutoBan:  &autoBan,
	}
	require.NoError(t, harness.db.Create(channel).Error)
	require.NoError(t, harness.db.Create(&model.Ability{
		Group:     "default",
		Model:     toolRepairProbeModel,
		ChannelId: channel.Id,
		Enabled:   true,
		Priority:  channel.Priority,
		Weight:    *channel.Weight,
	}).Error)
	return channel
}

func errorLogRows(t *testing.T, harness *toolRepairHarness) []model.Log {
	t.Helper()
	var rows []model.Log
	require.NoError(t, harness.db.Where("type = ?", model.LogTypeError).Order("id ASC").Find(&rows).Error)
	return rows
}

// 首个尝试返回上游请求体拒绝 400、重试后的尝试返回 500 时，客户端必须收到
// 解释"请求为什么坏了"的 400，而不是最后一次的 500。
func TestRelayTerminalErrorPrefersBodyRejection400OverLater5xx(t *testing.T) {
	harness := newToolRepairHarness(t)
	withTerminalErrorRetrySettings(t, 1)

	rejecting := newTerminalErrorUpstream(t, http.StatusBadRequest, "orphan-tool-history-sentinel", "")
	tempFailure := newTerminalErrorUpstream(t, http.StatusInternalServerError, "transient-5xx-sentinel", "")
	initial := createTerminalErrorChannel(t, harness, 4620, 10, rejecting.server.URL)
	createTerminalErrorChannel(t, harness, 4621, 5, tempFailure.server.URL)

	recorder, _ := harness.run(t, initial, types.RelayFormatOpenAI, "/v1/chat/completions", terminalErrorRequestBody)

	require.Equal(t, http.StatusBadRequest, recorder.Code)
	require.Contains(t, recorder.Body.String(), "orphan-tool-history-sentinel")
	require.NotContains(t, recorder.Body.String(), "transient-5xx-sentinel")
	require.Equal(t, 1, rejecting.callCount())
	require.Equal(t, 1, tempFailure.callCount(), "必须发生一次换渠道重试")

	rows := errorLogRows(t, harness)
	require.Len(t, rows, 2, "每次尝试仍各写一条错误日志")
	require.Contains(t, rows[0].Content, "orphan-tool-history-sentinel")
	require.Contains(t, rows[1].Content, "transient-5xx-sentinel")
}

// 两个尝试都是 400 时，保留第一次出现的上游原文。
func TestRelayTerminalErrorKeepsFirstBodyRejection(t *testing.T) {
	harness := newToolRepairHarness(t)
	withTerminalErrorRetrySettings(t, 1)

	first := newTerminalErrorUpstream(t, http.StatusBadRequest, "first-400-sentinel", "")
	second := newTerminalErrorUpstream(t, http.StatusBadRequest, "second-400-sentinel", "")
	initial := createTerminalErrorChannel(t, harness, 4622, 10, first.server.URL)
	createTerminalErrorChannel(t, harness, 4623, 5, second.server.URL)

	recorder, _ := harness.run(t, initial, types.RelayFormatOpenAI, "/v1/chat/completions", terminalErrorRequestBody)

	require.Equal(t, http.StatusBadRequest, recorder.Code)
	require.Contains(t, recorder.Body.String(), "first-400-sentinel")
	require.NotContains(t, recorder.Body.String(), "second-400-sentinel")
}

// 400 与带 Retry-After 的 429 同时出现时，无论先后都选 400：请求体确定性
// 不合法，回 429 等于给了一个假的行动指引。
func TestRelayTerminalErrorPrefersBodyRejection400OverRetryAfter429(t *testing.T) {
	cases := []struct {
		name        string
		initialCode int
		retryCode   int
	}{
		{name: "429 then 400", initialCode: http.StatusTooManyRequests, retryCode: http.StatusBadRequest},
		{name: "400 then 429", initialCode: http.StatusBadRequest, retryCode: http.StatusTooManyRequests},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			harness := newToolRepairHarness(t)
			withTerminalErrorRetrySettings(t, 1)

			initialUpstream := newTerminalErrorUpstream(t, tc.initialCode, "initial-sentinel", "5")
			retryUpstream := newTerminalErrorUpstream(t, tc.retryCode, "retry-sentinel", "5")
			initial := createTerminalErrorChannel(t, harness, 4624, 10, initialUpstream.server.URL)
			createTerminalErrorChannel(t, harness, 4625, 5, retryUpstream.server.URL)

			recorder, _ := harness.run(t, initial, types.RelayFormatOpenAI, "/v1/chat/completions", terminalErrorRequestBody)

			require.Equal(t, http.StatusBadRequest, recorder.Code)
			require.NotContains(t, recorder.Body.String(), "too many requests")
		})
	}
}

// 没有 400 时，带 Retry-After 的 429 胜过后面的 5xx：它至少告诉客户端等多久再来。
func TestRelayTerminalErrorKeepsRetryAfter429OverLater5xx(t *testing.T) {
	harness := newToolRepairHarness(t)
	withTerminalErrorRetrySettings(t, 1)

	limited := newTerminalErrorUpstream(t, http.StatusTooManyRequests, "rate-limited-sentinel", "7")
	tempFailure := newTerminalErrorUpstream(t, http.StatusInternalServerError, "transient-5xx-sentinel", "")
	initial := createTerminalErrorChannel(t, harness, 4626, 10, limited.server.URL)
	createTerminalErrorChannel(t, harness, 4627, 5, tempFailure.server.URL)

	recorder, _ := harness.run(t, initial, types.RelayFormatOpenAI, "/v1/chat/completions", terminalErrorRequestBody)

	require.Equal(t, http.StatusTooManyRequests, recorder.Code)
	require.Contains(t, recorder.Body.String(), "rate-limited-sentinel")
	require.NotContains(t, recorder.Body.String(), "transient-5xx-sentinel")
	require.Equal(t, 1, tempFailure.callCount())
}

// 没有 4xx 可归因时保持现状：返回最后一次尝试的错误。
func TestRelayTerminalErrorKeepsLastAttemptWithout4xx(t *testing.T) {
	harness := newToolRepairHarness(t)
	withTerminalErrorRetrySettings(t, 1)

	first := newTerminalErrorUpstream(t, http.StatusInternalServerError, "first-5xx-sentinel", "")
	second := newTerminalErrorUpstream(t, http.StatusServiceUnavailable, "second-5xx-sentinel", "")
	initial := createTerminalErrorChannel(t, harness, 4628, 10, first.server.URL)
	createTerminalErrorChannel(t, harness, 4629, 5, second.server.URL)

	recorder, _ := harness.run(t, initial, types.RelayFormatOpenAI, "/v1/chat/completions", terminalErrorRequestBody)

	require.Equal(t, http.StatusServiceUnavailable, recorder.Code)
	require.Contains(t, recorder.Body.String(), "second-5xx-sentinel")
	require.Equal(t, 1, second.callCount())
}

// 单次失败（不重试）保持既有行为。
func TestRelayTerminalErrorSingleAttemptUnchanged(t *testing.T) {
	harness := newToolRepairHarness(t)
	withTerminalErrorRetrySettings(t, 0)

	only := newTerminalErrorUpstream(t, http.StatusBadRequest, "single-400-sentinel", "")
	initial := createTerminalErrorChannel(t, harness, 4630, 10, only.server.URL)

	recorder, _ := harness.run(t, initial, types.RelayFormatOpenAI, "/v1/chat/completions", terminalErrorRequestBody)

	require.Equal(t, http.StatusBadRequest, recorder.Code)
	require.Contains(t, recorder.Body.String(), "single-400-sentinel")
	require.Equal(t, 1, only.callCount())
	require.Len(t, errorLogRows(t, harness), 1)
}

// 400 的错误日志必须保留上游原始 message，选择过程不篡改各尝试自己的日志。
func TestRelayTerminalErrorAttemptLogsKeepOriginalUpstreamText(t *testing.T) {
	harness := newToolRepairHarness(t)
	withTerminalErrorRetrySettings(t, 1)

	rejecting := newTerminalErrorUpstream(t, http.StatusBadRequest, "insufficient tool messages following tool_calls message", "")
	tempFailure := newTerminalErrorUpstream(t, http.StatusInternalServerError, "upstream internal failure", "")
	initial := createTerminalErrorChannel(t, harness, 4631, 10, rejecting.server.URL)
	createTerminalErrorChannel(t, harness, 4632, 5, tempFailure.server.URL)

	recorder, _ := harness.run(t, initial, types.RelayFormatOpenAI, "/v1/chat/completions", terminalErrorRequestBody)
	require.Equal(t, http.StatusBadRequest, recorder.Code)

	rows := errorLogRows(t, harness)
	require.Len(t, rows, 2)
	firstOther := logOtherMap(t, rows[0])
	secondOther := logOtherMap(t, rows[1])
	require.Contains(t, rows[0].Content, "insufficient tool messages following tool_calls message")
	require.EqualValues(t, http.StatusBadRequest, firstOther["status_code"])
	require.Equal(t, "upstream_4xx", firstOther["error_category"])
	require.Equal(t, "upstream_5xx", secondOther["error_category"])
}

// ----- 选择函数的单元测试：不经过真实上游，直接构造尝试清单 -----

func newTerminalErrorSelectContext() *gin.Context {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	return c
}

func upstreamAttemptError(t *testing.T, status int, message string) *types.NewAPIError {
	t.Helper()
	err := types.NewOpenAIError(errors.New(message), types.ErrorCodeBadResponseStatusCode, status)
	require.Equal(t, status, err.StatusCode)
	return err
}

// 无 Retry-After 的 429 属于"其余 4xx"，仍然胜过后面的 5xx。
func TestPickTerminalRelayErrorTreatsBare429AsOther4xx(t *testing.T) {
	c := newTerminalErrorSelectContext()
	limited := upstreamAttemptError(t, http.StatusTooManyRequests, "bare-429-sentinel")
	transient := upstreamAttemptError(t, http.StatusInternalServerError, "later-5xx-sentinel")
	recordRelayErrorAttempt(c, nil, 101, limited)
	recordRelayErrorAttempt(c, nil, 102, transient)

	require.Same(t, limited, pickTerminalRelayError(c, transient))
}

// 全是 5xx 时保持现状：最后一次尝试。
func TestPickTerminalRelayErrorKeepsLastForAll5xx(t *testing.T) {
	c := newTerminalErrorSelectContext()
	first := upstreamAttemptError(t, http.StatusInternalServerError, "first-5xx")
	second := upstreamAttemptError(t, http.StatusBadGateway, "second-5xx")
	recordRelayErrorAttempt(c, nil, 101, first)
	recordRelayErrorAttempt(c, nil, 102, second)

	require.Same(t, second, pickTerminalRelayError(c, second))
}

// usage 已按上游 usage 结算后提前 break 的路径保持不变：错误归属与结算的
// 那次尝试一致，不做重排。
func TestPickTerminalRelayErrorStaysPutAfterUsageSettled(t *testing.T) {
	c := newTerminalErrorSelectContext()
	earlier := upstreamAttemptError(t, http.StatusBadRequest, "earlier-400")
	settled := upstreamAttemptError(t, http.StatusInternalServerError, "settled-attempt-5xx")
	recordRelayErrorAttempt(c, nil, 101, earlier)
	recordRelayErrorAttempt(c, nil, 102, settled)
	common.SetContextKey(c, constant.ContextKeyUsageSettledBeforeRelayError, true)

	require.Same(t, settled, pickTerminalRelayError(c, settled))
}

// 已向下游写出内容后的错误路径保持不变：客户端拿到的仍是写出那次尝试的错误。
func TestPickTerminalRelayErrorStaysPutAfterDownstreamWrite(t *testing.T) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	_, writeErr := c.Writer.Write([]byte("data: partial\n\n"))
	require.NoError(t, writeErr)

	earlier := upstreamAttemptError(t, http.StatusBadRequest, "earlier-400")
	written := upstreamAttemptError(t, http.StatusBadGateway, "written-attempt")
	recordRelayErrorAttempt(c, nil, 101, earlier)
	recordRelayErrorAttempt(c, nil, 102, written)

	require.Same(t, written, pickTerminalRelayError(c, written))
}

// 违规扣费在退款 defer 里按"最后一次尝试"的错误完成并把错误规范化为
// violation_fee.*：客户端拿到的必须还是那条解释了扣费的错误，不能被更早
// 渠道的 400 顶掉。
func TestPickTerminalRelayErrorKeepsViolationFeeError(t *testing.T) {
	c := newTerminalErrorSelectContext()
	earlier := upstreamAttemptError(t, http.StatusBadRequest, "earlier-400")
	feeErr := types.WithOpenAIError(types.OpenAIError{
		Message: "content violated: Failed check: SAFETY_CHECK_TYPE",
		Type:    "invalid_request_error",
		Code:    service.ViolationFeeCodePrefix + "grok_csam",
	}, http.StatusBadRequest)
	recordRelayErrorAttempt(c, nil, 101, earlier)
	recordRelayErrorAttempt(c, nil, 102, feeErr)

	require.True(t, service.IsViolationFeeCode(feeErr.GetErrorCode()))
	require.Same(t, feeErr, pickTerminalRelayError(c, feeErr))
}

// 混合批次：纯 model_not_found 批次保留规则只覆盖"全部尝试都是同一确定性
// 答案"的情形。混入其它失败时走四级排序，首个 body 拒绝 400 胜出。
func TestPickTerminalRelayErrorMixedModelNotFoundFallsToTierOrder(t *testing.T) {
	c := newTerminalErrorSelectContext()
	bodyRejection := upstreamAttemptError(t, http.StatusBadRequest, "invalid body upstream rejection")
	modelNotFound := types.WithOpenAIError(types.OpenAIError{
		Message: "Model gpt-5.6-sol not found",
		Type:    "invalid_request_error",
		Code:    string(types.ErrorCodeModelNotFound),
	}, http.StatusNotFound)
	require.True(t, isDeterministicModelNotFoundError(modelNotFound))
	recordRelayErrorAttempt(c, nil, 101, bodyRejection)
	recordRelayErrorAttempt(c, nil, 102, modelNotFound)

	// otherFailures>0，保留规则不命中；404 属于"其余 4xx"，但 tier-1 的 400
	// 排在其前，因此仍回第一个 body 拒绝 400。
	require.Same(t, bodyRejection, pickTerminalRelayError(c, modelNotFound))
}

// 纯 model_not_found 批次仍走保留规则，返回最后一次的 model_not_found，
// 不会被 tier-1 的"首个 400"改写。
func TestPickTerminalRelayErrorPreservesPureModelNotFoundBatch(t *testing.T) {
	c := newTerminalErrorSelectContext()
	firstNotFound := types.WithOpenAIError(types.OpenAIError{
		Message: "Model gpt-5.6-sol not found",
		Type:    "invalid_request_error",
		Code:    string(types.ErrorCodeModelNotFound),
	}, http.StatusBadRequest)
	lastNotFound := types.WithOpenAIError(types.OpenAIError{
		Message: "unknown model gpt-5.6-sol",
		Type:    "invalid_request_error",
		Code:    string(types.ErrorCodeModelNotFound),
	}, http.StatusNotFound)
	recordRelayErrorAttempt(c, nil, 101, firstNotFound)
	recordRelayErrorAttempt(c, nil, 102, lastNotFound)

	require.Same(t, lastNotFound, pickTerminalRelayError(c, lastNotFound))
	require.Same(t, lastNotFound, terminalRelayErrorAfterChannelExhaustion(c, lastNotFound))
}
