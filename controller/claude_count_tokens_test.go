package controller

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestCountClaudeTokensReturnsInputTokensWhenGlobalCountDisabled(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousCountToken := constant.CountToken
	constant.CountToken = false
	t.Cleanup(func() {
		constant.CountToken = previousCountToken
	})

	body := `{"model":"deepseek-v4-flash","max_tokens":1,"messages":[{"role":"user","content":"hello world"}]}`
	c, recorder := newClaudeCountTokensTestContext(body)

	CountClaudeTokens(c)

	require.Equal(t, http.StatusOK, recorder.Code)
	var response claudeCountTokensResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.Greater(t, response.InputTokens, 0)
	var raw map[string]any
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &raw))
	require.Len(t, raw, 1)
	require.Contains(t, raw, "input_tokens")
}

func TestCountClaudeTokensRejectsTokenModelLimitMismatch(t *testing.T) {
	gin.SetMode(gin.TestMode)
	body := `{"model":"deepseek-v4-flash","max_tokens":1,"messages":[{"role":"user","content":"hello world"}]}`
	c, recorder := newClaudeCountTokensTestContext(body)
	common.SetContextKey(c, constant.ContextKeyTokenModelLimitEnabled, true)
	common.SetContextKey(c, constant.ContextKeyTokenModelLimit, map[string]bool{
		"gpt-4o": true,
	})

	CountClaudeTokens(c)

	require.Equal(t, http.StatusForbidden, recorder.Code)
	require.Contains(t, recorder.Body.String(), "not allowed")
}

func TestCountClaudeTokensAllowsMatchingTokenModelLimit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	body := `{"model":"deepseek-v4-flash","max_tokens":1,"messages":[{"role":"user","content":"hello world"}]}`
	c, recorder := newClaudeCountTokensTestContext(body)
	common.SetContextKey(c, constant.ContextKeyTokenModelLimitEnabled, true)
	common.SetContextKey(c, constant.ContextKeyTokenModelLimit, map[string]bool{
		"deepseek-v4-flash": true,
	})

	CountClaudeTokens(c)

	require.Equal(t, http.StatusOK, recorder.Code)
	response := decodeClaudeCountTokensResponse(t, recorder)
	require.Greater(t, response.InputTokens, 0)
}

func TestCountClaudeTokensAcceptsRequestWithoutMaxTokens(t *testing.T) {
	gin.SetMode(gin.TestMode)
	body := `{"model":"deepseek-v4-flash","messages":[{"role":"user","content":"hello world"}]}`
	c, recorder := newClaudeCountTokensTestContext(body)

	CountClaudeTokens(c)

	require.Equal(t, http.StatusOK, recorder.Code)
	response := decodeClaudeCountTokensResponse(t, recorder)
	require.Greater(t, response.InputTokens, 0)
}

func TestCountClaudeTokensCountsToolDefinitionsFromJSON(t *testing.T) {
	gin.SetMode(gin.TestMode)
	baseBody := `{"model":"deepseek-v4-flash","messages":[{"role":"user","content":"hello world"}]}`
	toolBody := `{"model":"deepseek-v4-flash","messages":[{"role":"user","content":"hello world"}],"tools":[{"name":"lookup_order","description":"Find an order by id","input_schema":{"type":"object","properties":{"order_id":{"type":"string","description":"Order id"}},"required":["order_id"]}}]}`

	baseCtx, baseRecorder := newClaudeCountTokensTestContext(baseBody)
	CountClaudeTokens(baseCtx)
	require.Equal(t, http.StatusOK, baseRecorder.Code)
	baseResponse := decodeClaudeCountTokensResponse(t, baseRecorder)

	toolCtx, toolRecorder := newClaudeCountTokensTestContext(toolBody)
	CountClaudeTokens(toolCtx)
	require.Equal(t, http.StatusOK, toolRecorder.Code)
	toolResponse := decodeClaudeCountTokensResponse(t, toolRecorder)

	require.Greater(t, toolResponse.InputTokens, baseResponse.InputTokens)
}

func TestCountClaudeTokensCountsSystemAndContentBlocks(t *testing.T) {
	gin.SetMode(gin.TestMode)
	baseBody := `{"model":"deepseek-v4-flash","messages":[{"role":"user","content":"hello world"}]}`
	richBody := `{"model":"deepseek-v4-flash","system":[{"type":"text","text":"You answer with order status only."}],"messages":[{"role":"user","content":[{"type":"text","text":"hello world"},{"type":"tool_result","tool_use_id":"toolu_1","content":"order shipped"}]}]}`

	baseCtx, baseRecorder := newClaudeCountTokensTestContext(baseBody)
	CountClaudeTokens(baseCtx)
	require.Equal(t, http.StatusOK, baseRecorder.Code)
	baseResponse := decodeClaudeCountTokensResponse(t, baseRecorder)

	richCtx, richRecorder := newClaudeCountTokensTestContext(richBody)
	CountClaudeTokens(richCtx)
	require.Equal(t, http.StatusOK, richRecorder.Code)
	richResponse := decodeClaudeCountTokensResponse(t, richRecorder)

	require.Greater(t, richResponse.InputTokens, baseResponse.InputTokens)
}

func TestCountClaudeTokensCountsThinkingBlocks(t *testing.T) {
	gin.SetMode(gin.TestMode)
	baseBody := `{"model":"deepseek-v4-flash","messages":[{"role":"assistant","content":[{"type":"text","text":"short"}]}]}`
	thinkingBody := `{"model":"deepseek-v4-flash","messages":[{"role":"assistant","content":[{"type":"text","text":"short"},{"type":"thinking","thinking":"expanded private reasoning for token counting","signature":"sig-thinking"},{"type":"redacted_thinking","data":"opaque-redacted-thinking-data","signature":"sig-redacted"}]}]}`

	baseCtx, baseRecorder := newClaudeCountTokensTestContext(baseBody)
	CountClaudeTokens(baseCtx)
	require.Equal(t, http.StatusOK, baseRecorder.Code)
	baseResponse := decodeClaudeCountTokensResponse(t, baseRecorder)

	thinkingCtx, thinkingRecorder := newClaudeCountTokensTestContext(thinkingBody)
	CountClaudeTokens(thinkingCtx)
	require.Equal(t, http.StatusOK, thinkingRecorder.Code)
	thinkingResponse := decodeClaudeCountTokensResponse(t, thinkingRecorder)

	require.Greater(t, thinkingResponse.InputTokens, baseResponse.InputTokens)
}

func TestCountClaudeTokensRejectsMissingTokenModelLimit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	body := `{"model":"deepseek-v4-flash","messages":[{"role":"user","content":"hello world"}]}`
	c, recorder := newClaudeCountTokensTestContext(body)
	common.SetContextKey(c, constant.ContextKeyTokenModelLimitEnabled, true)

	CountClaudeTokens(c)

	requireClaudeErrorResponse(t, recorder, http.StatusForbidden)
	require.Contains(t, recorder.Body.String(), "token has no model access")
}

func TestCountClaudeTokensRejectsInvalidTokenModelLimitContext(t *testing.T) {
	gin.SetMode(gin.TestMode)
	body := `{"model":"deepseek-v4-flash","messages":[{"role":"user","content":"hello world"}]}`
	c, recorder := newClaudeCountTokensTestContext(body)
	common.SetContextKey(c, constant.ContextKeyTokenModelLimitEnabled, true)
	common.SetContextKey(c, constant.ContextKeyTokenModelLimit, "bad context value")

	CountClaudeTokens(c)

	requireClaudeErrorResponse(t, recorder, http.StatusForbidden)
	require.Contains(t, recorder.Body.String(), "configuration is invalid")
}

func TestCountClaudeTokensRejectsInvalidJSON(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, recorder := newClaudeCountTokensTestContext(`{"model":`)

	CountClaudeTokens(c)

	requireClaudeErrorResponse(t, recorder, http.StatusBadRequest)
}

func TestCountClaudeTokensRejectsMissingModel(t *testing.T) {
	gin.SetMode(gin.TestMode)
	body := `{"messages":[{"role":"user","content":"hello world"}]}`
	c, recorder := newClaudeCountTokensTestContext(body)

	CountClaudeTokens(c)

	requireClaudeErrorResponse(t, recorder, http.StatusBadRequest)
	require.Contains(t, recorder.Body.String(), "field model is required")
}

func TestWriteClaudeCountTokensErrorKeepsRequestTooLargeStatus(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousMaxRequestBodyMB := constant.MaxRequestBodyMB
	constant.MaxRequestBodyMB = 1
	t.Cleanup(func() {
		constant.MaxRequestBodyMB = previousMaxRequestBodyMB
	})
	c, recorder := newClaudeCountTokensTestContext(strings.Repeat("x", 1<<20+1))

	CountClaudeTokens(c)

	requireClaudeErrorResponse(t, recorder, http.StatusRequestEntityTooLarge)
	require.Contains(t, recorder.Body.String(), "request body too large")
}

func decodeClaudeCountTokensResponse(t *testing.T, recorder *httptest.ResponseRecorder) claudeCountTokensResponse {
	t.Helper()
	var response claudeCountTokensResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	return response
}

func requireClaudeErrorResponse(t *testing.T, recorder *httptest.ResponseRecorder, statusCode int) {
	t.Helper()
	require.Equal(t, statusCode, recorder.Code)
	var raw map[string]any
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &raw))
	require.Equal(t, "error", raw["type"])
	errorBody, ok := raw["error"].(map[string]any)
	require.True(t, ok)
	require.NotEmpty(t, errorBody["type"])
	require.NotEmpty(t, errorBody["message"])
}

func newClaudeCountTokensTestContext(body string) (*gin.Context, *httptest.ResponseRecorder) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages/count_tokens?beta=true", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	return c, recorder
}

// /v1/messages/count_tokens 的路由组没有 Distribute()，handler 直接调
// GetAndValidateClaudeRequest：NUL 清洗必须在该函数里同样生效，否则这条 Claude
// JSON 入口对 raw NUL 仍会 400。
func TestCountClaudeTokensSanitizesNULText(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousCountToken := constant.CountToken
	constant.CountToken = false
	t.Cleanup(func() { constant.CountToken = previousCountToken })

	rawBody := `{"model":"deepseek-v4-flash","max_tokens":1,"messages":[{"role":"user","content":"hello ` + "\x00" + ` world"}]}`
	escapeBody := `{"model":"deepseek-v4-flash","max_tokens":1,"messages":[{"role":"user","content":"hello \u0000 world"}]}`
	for _, body := range []string{rawBody, escapeBody} {
		c, recorder := newClaudeCountTokensTestContext(body)
		CountClaudeTokens(c)
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		require.True(t, common.JSONRequestBodyWasSanitized(c), "count_tokens 入口必须经过 NUL 清洗")
		response := decodeClaudeCountTokensResponse(t, recorder)
		require.Greater(t, response.InputTokens, 0)
	}
}

type failingCountTokensStorage struct {
	err error
}

func (f *failingCountTokensStorage) Read([]byte) (int, error)       { return 0, f.err }
func (f *failingCountTokensStorage) Seek(int64, int) (int64, error) { return 0, f.err }
func (f *failingCountTokensStorage) Close() error                   { return nil }
func (f *failingCountTokensStorage) Bytes() ([]byte, error)         { return nil, f.err }
func (f *failingCountTokensStorage) Size() int64                    { return 8 }
func (f *failingCountTokensStorage) IsDisk() bool                   { return true }

// count_tokens 不经 Distribute，body 缓存故障同样要按 507 归类并且不回显缓存路径，
// 否则服务端故障被计入客户端 400、还把内部绝对路径写进响应。
func TestCountClaudeTokensMapsBodyStorageFailureTo507(t *testing.T) {
	gin.SetMode(gin.TestMode)
	body := `{"model":"deepseek-v4-flash","max_tokens":1,"messages":[{"role":"user","content":"hello"}]}`
	c, recorder := newClaudeCountTokensTestContext(body)
	internalPath := "/var/lib/new-api/cache/body/body-9.tmp"
	c.Set(common.KeyBodyStorage, &failingCountTokensStorage{
		err: errors.New("open " + internalPath + ": no space left on device"),
	})

	CountClaudeTokens(c)

	require.Equal(t, http.StatusInsufficientStorage, recorder.Code, recorder.Body.String())
	// 断言固定文案，而不是只断言「整条内部路径没出现」：MaskSensitiveInfo 会把
	// body-9 之类的片段掩成 ***，只查完整路径时回显原文的回归照样能过。
	require.Contains(t, recorder.Body.String(), "request body storage is unavailable",
		"507 必须回固定文案，实际：%s", recorder.Body.String())
	require.NotContains(t, recorder.Body.String(), internalPath, "内部路径不得回显给客户端")
	require.NotContains(t, recorder.Body.String(), "/var/lib/", "内部目录前缀不得回显给客户端")
	require.NotContains(t, recorder.Body.String(), "no space left on device", "底层错误原文不得回显给客户端")
}
