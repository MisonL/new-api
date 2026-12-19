package channel

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

type doerFunc func(*http.Request) (*http.Response, error)

func (f doerFunc) Do(req *http.Request) (*http.Response, error) {
	return f(req)
}

func init() {
	gin.SetMode(gin.TestMode)
}

func TestRecordUpstreamRequestPathStoresPathOnly(t *testing.T) {
	info := &relaycommon.RelayInfo{}

	recordUpstreamRequestPath(info, "https://example.com/v1/chat/completions?api-version=2024-10-01")

	require.Equal(t, "/v1/chat/completions", info.UpstreamRequestPath)
}

func TestRecordUpstreamRequestPathFallsBackToPathFromMalformedURL(t *testing.T) {
	info := &relaycommon.RelayInfo{}

	recordUpstreamRequestPath(info, "https://api.example.com/%zz/v1/chat?key=secret")

	require.Equal(t, "/%zz/v1/chat", info.UpstreamRequestPath)
}

func TestApplyUpstreamContentLengthUsesTrackedBodySize(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "https://upstream.example/v1/responses", nil)
	req.ContentLength = 0
	info := &relaycommon.RelayInfo{UpstreamRequestBodySize: 12345}

	applyUpstreamContentLength(req, info)

	require.Equal(t, int64(12345), req.ContentLength)

	req.ContentLength = 99
	applyUpstreamContentLength(req, info)
	require.Equal(t, int64(99), req.ContentLength)
}

func TestDoWssRequestPreservesRateLimitHandshakeAndConsumesFollowup(t *testing.T) {
	previousLimit := operation_setting.GetUpstreamRateLimitRetryLimit()
	operation_setting.SetUpstreamRateLimitRetryLimit(1)
	t.Cleanup(func() {
		operation_setting.SetUpstreamRateLimitRetryLimit(previousLimit)
	})

	var calls atomic.Int32
	var upstreamUserAgent string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		upstreamUserAgent = r.Header.Get("User-Agent")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer upstream.Close()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/v1/realtime", nil)
	service.ObserveUpstreamRateLimitRetry(ctx, 206)
	_, err := DoWssRequest(
		&testWssAdaptor{url: "ws" + strings.TrimPrefix(upstream.URL, "http")},
		ctx,
		&relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{}},
		nil,
	)

	var upstreamErr *types.NewAPIError
	require.ErrorAs(t, err, &upstreamErr)
	require.Equal(t, types.ErrorTypeOpenAIError, upstreamErr.GetErrorType())
	require.Equal(t, http.StatusTooManyRequests, upstreamErr.StatusCode)
	state, ok := service.GetUpstreamRateLimitRetryState(ctx)
	require.True(t, ok)
	require.Equal(t, 1, state.Used)
	require.True(t, state.Terminal)

	_, err = DoWssRequest(
		&testWssAdaptor{url: "ws" + strings.TrimPrefix(upstream.URL, "http")},
		ctx,
		&relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{}},
		nil,
	)
	require.ErrorAs(t, err, &upstreamErr)
	require.Equal(t, http.StatusTooManyRequests, upstreamErr.StatusCode)
	require.Equal(t, service.DefaultUserAgent, upstreamUserAgent)
	require.Equal(t, int32(1), calls.Load())
}

func setupApiRequestHeaderRuntimeTestDB(t *testing.T, tables ...interface{}) *gorm.DB {
	t.Helper()

	previousUsingSQLite := common.UsingSQLite
	previousUsingMySQL := common.UsingMySQL
	previousUsingPostgreSQL := common.UsingPostgreSQL
	previousRedisEnabled := common.RedisEnabled
	previousDB := model.DB
	previousLogDB := model.LOG_DB
	previousOptionMap := common.OptionMap

	common.UsingSQLite = true
	common.UsingMySQL = false
	common.UsingPostgreSQL = false
	common.RedisEnabled = false
	common.OptionMap = map[string]string{
		"RequestHeaderPolicyDefaultMode":              "prefer_channel",
		"RequestHeaderPolicyAuxiliaryRequestsEnabled": "true",
	}

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: gormlogger.New(log.New(io.Discard, "", 0), gormlogger.Config{
			LogLevel:                  gormlogger.Warn,
			IgnoreRecordNotFoundError: true,
			Colorful:                  false,
		}),
	})
	require.NoError(t, err)

	model.DB = db
	model.LOG_DB = db
	require.NoError(t, db.AutoMigrate(tables...))

	t.Cleanup(func() {
		common.UsingSQLite = previousUsingSQLite
		common.UsingMySQL = previousUsingMySQL
		common.UsingPostgreSQL = previousUsingPostgreSQL
		common.RedisEnabled = previousRedisEnabled
		common.OptionMap = previousOptionMap
		model.DB = previousDB
		model.LOG_DB = previousLogDB

		sqlDB, err := db.DB()
		if err == nil {
			_ = sqlDB.Close()
		}
	})

	return db
}

func TestProcessHeaderOverride_ChannelTestSkipsPassthroughRules(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	ctx.Request.Header.Set("X-Trace-Id", "trace-123")

	info := &relaycommon.RelayInfo{
		IsChannelTest: true,
		ChannelMeta: &relaycommon.ChannelMeta{
			HeadersOverride: map[string]any{
				"*": "",
			},
		},
	}

	headers, err := processHeaderOverride(info, ctx)
	require.NoError(t, err)
	require.Empty(t, headers)
}

func TestProcessHeaderOverride_ChannelTestSkipsClientHeaderPlaceholder(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	ctx.Request.Header.Set("X-Trace-Id", "trace-123")

	info := &relaycommon.RelayInfo{
		IsChannelTest: true,
		ChannelMeta: &relaycommon.ChannelMeta{
			HeadersOverride: map[string]any{
				"X-Upstream-Trace": "{client_header:X-Trace-Id}",
			},
		},
	}

	headers, err := processHeaderOverride(info, ctx)
	require.NoError(t, err)
	_, ok := headers["x-upstream-trace"]
	require.False(t, ok)
}

func TestProcessHeaderOverride_NonTestKeepsClientHeaderPlaceholder(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	ctx.Request.Header.Set("X-Trace-Id", "trace-123")

	info := &relaycommon.RelayInfo{
		IsChannelTest: false,
		ChannelMeta: &relaycommon.ChannelMeta{
			HeadersOverride: map[string]any{
				"X-Upstream-Trace": "{client_header:X-Trace-Id}",
			},
		},
	}

	headers, err := processHeaderOverride(info, ctx)
	require.NoError(t, err)
	require.Equal(t, "trace-123", headers["x-upstream-trace"])
}

func TestProcessHeaderOverride_RegexPassthroughMatchesHeaderNamesCaseInsensitively(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	ctx.Request.Header.Set("X-Client-Request-Id", "request-123")
	ctx.Request.Header.Set("Thread-Id", "thread-123")

	info := &relaycommon.RelayInfo{
		IsChannelTest: false,
		ChannelMeta: &relaycommon.ChannelMeta{
			HeadersOverride: map[string]any{
				"re:^x-client-request-id$": "",
			},
		},
	}

	headers, err := processHeaderOverride(info, ctx)
	require.NoError(t, err)
	require.Equal(t, "request-123", headers["x-client-request-id"])
	_, exists := headers["thread-id"]
	require.False(t, exists)
}

func TestProcessHeaderOverride_RegexPassthroughMatchesLowercaseInputWithUppercasePattern(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	ctx.Request.Header.Set("x-client-request-id", "request-456")

	info := &relaycommon.RelayInfo{
		IsChannelTest: false,
		ChannelMeta: &relaycommon.ChannelMeta{
			HeadersOverride: map[string]any{
				"re:^X-CLIENT-REQUEST-ID$": "",
			},
		},
	}

	headers, err := processHeaderOverride(info, ctx)
	require.NoError(t, err)
	require.Equal(t, "request-456", headers["x-client-request-id"])
}

func TestProcessHeaderOverride_RuntimeOverrideIsFinalHeaderMap(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	info := &relaycommon.RelayInfo{
		IsChannelTest:             false,
		UseRuntimeHeadersOverride: true,
		RuntimeHeadersOverride: map[string]any{
			"x-static":  "runtime-value",
			"x-runtime": "runtime-only",
		},
		ChannelMeta: &relaycommon.ChannelMeta{
			HeadersOverride: map[string]any{
				"X-Static": "legacy-value",
				"X-Legacy": "legacy-only",
			},
		},
	}

	headers, err := processHeaderOverride(info, ctx)
	require.NoError(t, err)
	require.Equal(t, "runtime-value", headers["x-static"])
	require.Equal(t, "runtime-only", headers["x-runtime"])
	_, exists := headers["x-legacy"]
	require.False(t, exists)
}

func TestProcessHeaderOverride_AppliesBuiltinHeaderProfile(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	ctx.Request.Header.Set("X-Codex-Turn-Metadata", "turn-metadata")
	common.SetContextKey(ctx, constant.ContextKeyChannelHeaderPolicyAudit, service.RuntimeHeaderPolicyAudit{
		HeaderPolicyMode: "prefer_channel",
	})

	info := &relaycommon.RelayInfo{
		RequestHeaders:              map[string]string{"X-Codex-Turn-Metadata": "turn-metadata"},
		RuntimeHeadersOverride:      map[string]interface{}{"x-codex-turn-metadata": "turn-metadata"},
		RuntimePassedRequestHeaders: map[string]string{"x-codex-turn-metadata": "turn-metadata"},
		UseRuntimeHeadersOverride:   true,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelOtherSettings: dto.ChannelOtherSettings{
				HeaderProfileStrategy: &dto.HeaderProfileStrategy{
					Enabled:            true,
					Mode:               dto.HeaderProfileModeFixed,
					SelectedProfileIDs: []string{"codex-cli"},
				},
			},
		},
	}

	headers, err := processHeaderOverride(info, ctx)
	require.NoError(t, err)
	require.Equal(t, dto.BuiltinCodexCLIUserAgent, headers["user-agent"])
	require.Equal(t, dto.BuiltinCodexCLIOriginator, headers["originator"])
	require.NotContains(t, headers, "x-codex-compatibility")
	upstreamRequest := httptest.NewRequest(http.MethodPost, "https://example.test/v1/chat/completions", nil)
	applyHeaderOverrideToRequest(upstreamRequest, headers)
	require.Empty(t, upstreamRequest.Header.Get("X-Codex-Compatibility"))

	audit, ok := common.GetContextKeyType[service.RuntimeHeaderPolicyAudit](ctx, constant.ContextKeyChannelHeaderPolicyAudit)
	require.True(t, ok)
	require.Equal(t, codexDynamicHeadersStatusPassed, audit.CodexDynamicHeadersStatus)
	require.Equal(t, []string{"x-codex-turn-metadata"}, audit.CodexDynamicHeaderKeys)
	require.Equal(t, "prefer_channel", audit.HeaderPolicyMode)
	require.Equal(t, dto.BuiltinCodexCLIUserAgent, audit.AppliedUserAgent)
	require.ElementsMatch(t, []string{"user-agent", "originator", "x-codex-turn-metadata"}, audit.AppliedHeaderKeys)
	require.ElementsMatch(t, []service.AppliedHeaderAuditEntry{
		{Key: "originator", Value: dto.BuiltinCodexCLIOriginator},
		{Key: "user-agent", Value: dto.BuiltinCodexCLIUserAgent},
		{Key: "x-codex-turn-metadata", Value: service.AppliedHeaderAuditRedactedValue},
	}, audit.AppliedHeaders)
}

func TestProcessHeaderOverride_CodexProfileAllowsRequestWithoutDynamicHeaders(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)

	info := &relaycommon.RelayInfo{
		RequestHeaders: map[string]string{
			"Originator": "codex-tui",
		},
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelOtherSettings: dto.ChannelOtherSettings{
				HeaderProfileStrategy: &dto.HeaderProfileStrategy{
					Enabled:            true,
					Mode:               dto.HeaderProfileModeFixed,
					SelectedProfileIDs: []string{"codex-cli"},
				},
			},
		},
	}

	headers, err := processHeaderOverride(info, ctx)
	require.NoError(t, err)
	require.Equal(t, dto.BuiltinCodexCLIUserAgent, headers["user-agent"])
	require.Equal(t, dto.BuiltinCodexCLIOriginator, headers["originator"])

	audit, ok := common.GetContextKeyType[service.RuntimeHeaderPolicyAudit](ctx, constant.ContextKeyChannelHeaderPolicyAudit)
	require.True(t, ok)
	require.Equal(t, codexDynamicHeadersStatusAbsent, audit.CodexDynamicHeadersStatus)
	require.Empty(t, audit.CodexDynamicHeaderKeys)
}

func TestCollectCodexDynamicHTTPHeadersHandlesNonCanonicalNames(t *testing.T) {
	headers := http.Header{
		"x-codex-turn-metadata": []string{"turn-metadata"},
	}

	require.Equal(t, map[string]string{
		"x-codex-turn-metadata": "turn-metadata",
	}, collectCodexDynamicHTTPHeaders(headers))
}

// auto 档不再因为"客户端的动态头没有被转发"而拒绝请求：缺覆盖不是错误，
// 反伪造检查只管出站值是不是客户端原值（spec §5.3、§5.9）。
// passthrough 档仍然要求完整性，见 api_request_codex_headers_test.go。
func TestProcessHeaderOverride_CodexProfileAllowsUnpassedDynamicHeaderInAutoMode(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	ctx.Request.Header.Set("X-Codex-Turn-Metadata", "turn-metadata")

	info := &relaycommon.RelayInfo{
		RequestHeaders: map[string]string{
			"X-Codex-Turn-Metadata": "turn-metadata",
		},
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelOtherSettings: dto.ChannelOtherSettings{
				HeaderProfileStrategy: &dto.HeaderProfileStrategy{
					Enabled:            true,
					Mode:               dto.HeaderProfileModeFixed,
					SelectedProfileIDs: []string{"codex-cli"},
				},
			},
		},
	}

	headers, err := processHeaderOverride(info, ctx)
	require.NoError(t, err)
	require.NotNil(t, headers)

	audit, ok := common.GetContextKeyType[service.RuntimeHeaderPolicyAudit](ctx, constant.ContextKeyChannelHeaderPolicyAudit)
	require.True(t, ok)
	require.Equal(t, codexDynamicHeadersStatusPassed, audit.CodexDynamicHeadersStatus)
	require.Equal(t, []string{"x-codex-turn-metadata"}, audit.CodexDynamicHeaderKeys)
}

func TestProcessHeaderOverride_CodexProfileRejectsOverriddenDynamicHeader(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	ctx.Request.Header.Set("X-Codex-Turn-Metadata", "turn-metadata")

	info := &relaycommon.RelayInfo{
		RequestHeaders: map[string]string{
			"X-Codex-Turn-Metadata": "turn-metadata",
		},
		RuntimeHeadersOverride: map[string]interface{}{
			"x-codex-turn-metadata": "stale-metadata",
		},
		RuntimePassedRequestHeaders: map[string]string{
			"x-codex-turn-metadata": "turn-metadata",
		},
		UseRuntimeHeadersOverride: true,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelOtherSettings: dto.ChannelOtherSettings{
				HeaderProfileStrategy: &dto.HeaderProfileStrategy{
					Enabled:            true,
					Mode:               dto.HeaderProfileModeFixed,
					SelectedProfileIDs: []string{"codex-cli"},
				},
			},
		},
	}

	headers, err := processHeaderOverride(info, ctx)
	require.Error(t, err)
	require.Nil(t, headers)
	require.Contains(t, err.Error(), "x-codex-turn-metadata")

	audit, ok := common.GetContextKeyType[service.RuntimeHeaderPolicyAudit](ctx, constant.ContextKeyChannelHeaderPolicyAudit)
	require.True(t, ok)
	require.Equal(t, codexDynamicHeadersStatusRejected, audit.CodexDynamicHeadersStatus)
}

func TestProcessHeaderOverride_CodexProfileRejectsStaticDynamicHeader(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	ctx.Request.Header.Set("X-Codex-Turn-Metadata", "turn-metadata")

	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			HeadersOverride: map[string]any{
				"X-Codex-Turn-Metadata": "static-metadata",
			},
			ChannelOtherSettings: dto.ChannelOtherSettings{
				HeaderProfileStrategy: &dto.HeaderProfileStrategy{
					Enabled:            true,
					Mode:               dto.HeaderProfileModeFixed,
					SelectedProfileIDs: []string{"codex-cli"},
				},
			},
		},
	}

	headers, err := processHeaderOverride(info, ctx)
	require.Error(t, err)
	require.Nil(t, headers)
	require.Contains(t, err.Error(), "x-codex-turn-metadata")

	audit, ok := common.GetContextKeyType[service.RuntimeHeaderPolicyAudit](ctx, constant.ContextKeyChannelHeaderPolicyAudit)
	require.True(t, ok)
	require.Equal(t, codexDynamicHeadersStatusRejected, audit.CodexDynamicHeadersStatus)
	require.Equal(t, []string{"x-codex-turn-metadata"}, audit.CodexDynamicHeaderKeys)
}

func TestProcessHeaderOverride_CodexProfileRejectsStaticNonXCodexDynamicHeader(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	ctx.Request.Header.Set("Session-Id", "session-live")

	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelOtherSettings: dto.ChannelOtherSettings{
				HeaderProfileStrategy: &dto.HeaderProfileStrategy{
					Enabled:            true,
					Mode:               dto.HeaderProfileModeFixed,
					SelectedProfileIDs: []string{"codex-cli"},
					Profiles: []dto.HeaderProfile{
						{ID: "codex-cli", Headers: map[string]string{"Session-Id": "static-session"}},
					},
				},
			},
		},
	}

	headers, err := processHeaderOverride(info, ctx)
	require.Error(t, err)
	require.Nil(t, headers)
	require.Contains(t, err.Error(), "session-id")

	audit, ok := common.GetContextKeyType[service.RuntimeHeaderPolicyAudit](ctx, constant.ContextKeyChannelHeaderPolicyAudit)
	require.True(t, ok)
	require.Equal(t, codexDynamicHeadersStatusRejected, audit.CodexDynamicHeadersStatus)
	require.Equal(t, []string{"session-id"}, audit.CodexDynamicHeaderKeys)
}

func TestProcessHeaderOverride_CodexProfileRejectsStaleRequestHeaderSnapshot(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	ctx.Request.Header.Set("X-Codex-Turn-Metadata", "live-metadata")

	info := &relaycommon.RelayInfo{
		RequestHeaders: map[string]string{"X-Codex-Turn-Metadata": "stale-metadata"},
		RuntimeHeadersOverride: map[string]interface{}{
			"x-codex-turn-metadata": "live-metadata",
		},
		RuntimePassedRequestHeaders: map[string]string{
			"x-codex-turn-metadata": "stale-metadata",
		},
		UseRuntimeHeadersOverride: true,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelOtherSettings: dto.ChannelOtherSettings{
				HeaderProfileStrategy: &dto.HeaderProfileStrategy{
					Enabled:            true,
					Mode:               dto.HeaderProfileModeFixed,
					SelectedProfileIDs: []string{"codex-cli"},
				},
			},
		},
	}

	headers, err := processHeaderOverride(info, ctx)
	require.Error(t, err)
	require.Nil(t, headers)
	require.Contains(t, err.Error(), "x-codex-turn-metadata")
}

func TestProcessHeaderOverride_LegacyOverrideCreatesAuditWhenMissing(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			HeadersOverride: map[string]any{
				"User-Agent":      "LegacyUA/1.0",
				"Originator":      "codex-tui",
				"X-Legacy":        "legacy-only",
				"Api-Key":         "azure-secret",
				"Cookie":          "sid=session-secret; path=/",
				"X-Upstream-Auth": "Bearer copied-secret",
			},
		},
	}

	headers, err := processHeaderOverride(info, ctx)
	require.NoError(t, err)
	require.Equal(t, "LegacyUA/1.0", headers["user-agent"])
	require.Equal(t, "codex-tui", headers["originator"])
	require.Equal(t, "legacy-only", headers["x-legacy"])
	require.Equal(t, "azure-secret", headers["api-key"])
	require.Equal(t, "sid=session-secret; path=/", headers["cookie"])
	require.Equal(t, "Bearer copied-secret", headers["x-upstream-auth"])

	audit, ok := common.GetContextKeyType[service.RuntimeHeaderPolicyAudit](ctx, constant.ContextKeyChannelHeaderPolicyAudit)
	require.True(t, ok)
	require.Equal(t, "LegacyUA/1.0", audit.AppliedUserAgent)
	require.ElementsMatch(t, []string{"api-key", "cookie", "originator", "user-agent", "x-legacy", "x-upstream-auth"}, audit.AppliedHeaderKeys)
	require.ElementsMatch(t, []service.AppliedHeaderAuditEntry{
		{Key: "api-key", Value: "[redacted]"},
		{Key: "cookie", Value: "[redacted]"},
		{Key: "originator", Value: "codex-tui"},
		{Key: "user-agent", Value: "LegacyUA/1.0"},
		{Key: "x-legacy", Value: "[redacted]"},
		{Key: "x-upstream-auth", Value: "[redacted]"},
	}, audit.AppliedHeaders)
}

func TestProcessHeaderOverride_AppliesUserHeaderProfileAndLegacyOverrideWins(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			HeadersOverride: map[string]any{"X-Custom": "from-legacy"},
			ChannelOtherSettings: dto.ChannelOtherSettings{
				HeaderProfileStrategy: &dto.HeaderProfileStrategy{
					Enabled:            true,
					Mode:               dto.HeaderProfileModeFixed,
					SelectedProfileIDs: []string{"hp_custom"},
					Profiles: []dto.HeaderProfile{
						{
							ID:      "hp_custom",
							Name:    "Custom",
							Scope:   dto.HeaderProfileScopeUser,
							Headers: map[string]string{"User-Agent": "CustomUA/1.0", "X-Custom": "from-profile"},
						},
					},
				},
			},
		},
	}

	headers, err := processHeaderOverride(info, ctx)
	require.NoError(t, err)
	require.Equal(t, "CustomUA/1.0", headers["user-agent"])
	require.Equal(t, "from-legacy", headers["x-custom"])
}

func TestMergeDefaultUserAgentAuditRecordsHTTP2DefaultWhenUnset(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	common.SetContextKey(ctx, constant.ContextKeyChannelHeaderPolicyAudit, service.RuntimeHeaderPolicyAudit{
		HeaderPolicyMode: "prefer_channel",
	})

	req := httptest.NewRequest(http.MethodPost, "https://example.test/v1/responses", nil)
	resp := &http.Response{ProtoMajor: 2}
	mergeDefaultUserAgentAudit(ctx, req, resp)

	audit, ok := common.GetContextKeyType[service.RuntimeHeaderPolicyAudit](ctx, constant.ContextKeyChannelHeaderPolicyAudit)
	require.True(t, ok)
	require.Equal(t, service.DefaultUserAgent, audit.AppliedUserAgent)
	require.False(t, audit.UserAgentApplied)
	require.Empty(t, audit.AppliedHeaderKeys)
}

func TestMergeDefaultUserAgentAuditRecordsHTTP1DefaultWhenUnset(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	common.SetContextKey(ctx, constant.ContextKeyChannelHeaderPolicyAudit, service.RuntimeHeaderPolicyAudit{
		HeaderPolicyMode: "prefer_channel",
	})

	req := httptest.NewRequest(http.MethodPost, "https://example.test/v1/responses", nil)
	resp := &http.Response{ProtoMajor: 1, ProtoMinor: 1}
	mergeDefaultUserAgentAudit(ctx, req, resp)

	audit, ok := common.GetContextKeyType[service.RuntimeHeaderPolicyAudit](ctx, constant.ContextKeyChannelHeaderPolicyAudit)
	require.True(t, ok)
	require.Equal(t, service.DefaultUserAgent, audit.AppliedUserAgent)
}

func TestApplyDefaultUserAgentPreservesExplicitHeader(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "https://example.test/v1/responses", nil)
	req.Header.Set("User-Agent", "Custom/1.0")

	service.ApplyDefaultUserAgent(req)

	require.Equal(t, "Custom/1.0", req.Header.Get("User-Agent"))
}

func TestApplyDefaultUserAgentPreservesExplicitEmptyHeader(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "https://example.test/v1/responses", nil)
	req.Header["user-agent"] = []string{""}

	service.ApplyDefaultUserAgent(req)

	require.Empty(t, req.Header.Get("User-Agent"))
}

func TestApplyDefaultUserAgentUsesGenericDefault(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "https://example.test/v1/responses", nil)

	service.ApplyDefaultUserAgent(req)

	require.Equal(t, service.DefaultUserAgent, req.Header.Get("User-Agent"))
	require.Contains(t, service.DefaultUserAgent, "Mozilla/5.0 (")
	require.Contains(t, service.DefaultUserAgent, "Macintosh; Intel Mac OS X 10_15_7")
	require.Contains(t, service.DefaultUserAgent, "Chrome/")
	require.NotContains(t, service.DefaultUserAgent, "Go-http-client")
	require.NotContains(t, service.DefaultUserAgent, "new-api")
}

func TestDoRequestSendsGenericDefaultUserAgent(t *testing.T) {
	var upstreamUserAgent string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamUserAgent = r.Header.Get("User-Agent")
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()
	service.InitHttpClient()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	req, err := http.NewRequest(http.MethodPost, upstream.URL, http.NoBody)
	require.NoError(t, err)

	resp, err := doRequest(ctx, req, &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{}})
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.Equal(t, service.DefaultUserAgent, upstreamUserAgent)
	require.NoError(t, resp.Body.Close())
}

func TestMergeDefaultUserAgentAuditSkipsExplicitEmptyUserAgent(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	common.SetContextKey(ctx, constant.ContextKeyChannelHeaderPolicyAudit, service.RuntimeHeaderPolicyAudit{
		HeaderPolicyMode: "prefer_channel",
	})

	req := httptest.NewRequest(http.MethodPost, "https://example.test/v1/responses", nil)
	req.Header["User-Agent"] = []string{""}
	resp := &http.Response{ProtoMajor: 2}
	mergeDefaultUserAgentAudit(ctx, req, resp)

	audit, ok := common.GetContextKeyType[service.RuntimeHeaderPolicyAudit](ctx, constant.ContextKeyChannelHeaderPolicyAudit)
	require.True(t, ok)
	require.Empty(t, audit.AppliedUserAgent)
}

func TestMergeDefaultUserAgentAuditDoesNotOverrideExplicitUserAgent(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	common.SetContextKey(ctx, constant.ContextKeyChannelHeaderPolicyAudit, service.RuntimeHeaderPolicyAudit{
		HeaderPolicyMode: "prefer_channel",
		AppliedUserAgent: "CustomUA/1.0",
	})

	req := httptest.NewRequest(http.MethodPost, "https://example.test/v1/responses", nil)
	req.Header.Set("User-Agent", "CustomUA/1.0")
	resp := &http.Response{ProtoMajor: 2}
	mergeDefaultUserAgentAudit(ctx, req, resp)

	audit, ok := common.GetContextKeyType[service.RuntimeHeaderPolicyAudit](ctx, constant.ContextKeyChannelHeaderPolicyAudit)
	require.True(t, ok)
	require.Equal(t, "CustomUA/1.0", audit.AppliedUserAgent)
}

func TestMergeDefaultUserAgentAuditPreservesExistingDifferentAuditUserAgent(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	common.SetContextKey(ctx, constant.ContextKeyChannelHeaderPolicyAudit, service.RuntimeHeaderPolicyAudit{
		HeaderPolicyMode: "prefer_channel",
		AppliedUserAgent: "ProfileUA/1.0",
	})

	req := httptest.NewRequest(http.MethodPost, "https://example.test/v1/responses", nil)
	req.Header.Set("User-Agent", "ClientUA/2.0")
	resp := &http.Response{ProtoMajor: 2}
	mergeDefaultUserAgentAudit(ctx, req, resp)

	audit, ok := common.GetContextKeyType[service.RuntimeHeaderPolicyAudit](ctx, constant.ContextKeyChannelHeaderPolicyAudit)
	require.True(t, ok)
	require.Equal(t, "ProfileUA/1.0", audit.AppliedUserAgent)
}

func TestProcessHeaderOverride_HeaderProfileRoundRobinAdvancesRuntimeState(t *testing.T) {
	db := setupApiRequestHeaderRuntimeTestDB(t, &model.RequestHeaderStrategyState{})

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelId: 29,
			ChannelOtherSettings: dto.ChannelOtherSettings{
				HeaderProfileStrategy: &dto.HeaderProfileStrategy{
					Enabled:            true,
					Mode:               dto.HeaderProfileModeRoundRobin,
					SelectedProfileIDs: []string{"hp_a", "hp_b"},
					Profiles: []dto.HeaderProfile{
						{ID: "hp_a", Headers: map[string]string{"User-Agent": "A/1.0"}},
						{ID: "hp_b", Headers: map[string]string{"User-Agent": "B/1.0"}},
					},
				},
			},
		},
	}

	headers, err := processHeaderOverride(info, ctx)
	require.NoError(t, err)
	require.Equal(t, "A/1.0", headers["user-agent"])

	// A second retry attempt is a new request-scoped selection. Reusing the
	// same attempt must intentionally replay the first profile rather than
	// advancing it during preflight and outbound header construction.
	info.RetryIndex = 1
	headers, err = processHeaderOverride(info, ctx)
	require.NoError(t, err)
	require.Equal(t, "B/1.0", headers["user-agent"])

	state := model.RequestHeaderStrategyState{}
	require.NoError(t, db.First(&state, "scope_type = ?", "channel_header_profile").Error)
	require.Equal(t, int64(2), state.RoundRobinCursor)
	require.Equal(t, int64(2), state.Version)
}

func TestDoTaskApiRequestAppliesHeaderOverride(t *testing.T) {
	// service.InitHttpClient mutates process-wide HTTP client state, keep this test serial.
	var upstreamHeaders http.Header
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHeaders = r.Header.Clone()
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	service.InitHttpClient()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/videos/generations", nil)
	ctx.Request.Header.Set("X-Codex-Turn-Metadata", "turn-metadata")
	info := &relaycommon.RelayInfo{
		RequestHeaders: map[string]string{"X-Codex-Turn-Metadata": "turn-metadata"},
		RuntimeHeadersOverride: map[string]interface{}{
			"authorization":         "Bearer override",
			"x-codex-turn-metadata": "turn-metadata",
			"x-static":              "yes",
		},
		RuntimePassedRequestHeaders: map[string]string{"x-codex-turn-metadata": "turn-metadata"},
		UseRuntimeHeadersOverride:   true,
		ChannelMeta: &relaycommon.ChannelMeta{
			ApiKey: "sk-test",
			HeadersOverride: map[string]any{
				"Authorization": "Bearer override",
				"X-Static":      "yes",
			},
			ChannelOtherSettings: dto.ChannelOtherSettings{
				HeaderProfileStrategy: &dto.HeaderProfileStrategy{
					Enabled:            true,
					Mode:               dto.HeaderProfileModeFixed,
					SelectedProfileIDs: []string{"codex-cli"},
				},
			},
		},
	}

	resp, err := DoTaskApiRequest(&testTaskAdaptor{url: server.URL}, ctx, info, http.NoBody)
	require.NoError(t, err)
	require.NotNil(t, resp)
	defer resp.Body.Close()

	require.Equal(t, dto.BuiltinCodexCLIUserAgent, upstreamHeaders.Get("User-Agent"))
	require.Equal(t, dto.BuiltinCodexCLIOriginator, upstreamHeaders.Get("Originator"))
	require.Equal(t, "yes", upstreamHeaders.Get("X-Static"))
	require.Equal(t, "Bearer override", upstreamHeaders.Get("Authorization"))
}

func TestDoTaskApiRequestLetsSignedAdaptorApplyOverrideBeforeSigning(t *testing.T) {
	// service.InitHttpClient mutates process-wide HTTP client state, keep this test serial.
	var upstreamHeaders http.Header
	var upstreamHost string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHeaders = r.Header.Clone()
		upstreamHost = r.Host
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	service.InitHttpClient()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/videos/generations", nil)
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ApiKey: "ak|sk",
			HeadersOverride: map[string]any{
				"Content-Type": "application/vnd.signed+json",
				"Host":         "signed.example.test",
			},
		},
	}

	resp, err := DoTaskApiRequest(&signedHeaderTaskAdaptor{
		testTaskAdaptor: testTaskAdaptor{url: server.URL},
	}, ctx, info, http.NoBody)
	require.NoError(t, err)
	require.NotNil(t, resp)
	defer resp.Body.Close()

	require.Equal(t, "application/vnd.signed+json", upstreamHeaders.Get("Content-Type"))
	require.Equal(t, "signed.example.test", upstreamHost)
	require.Equal(t, "signed:application/vnd.signed+json:signed.example.test", upstreamHeaders.Get("Authorization"))
}

func TestDoTaskApiRequestReusesPlannedTaskSubmitURL(t *testing.T) {
	service.InitHttpClient()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/planned/v2/tasks", r.URL.Path)
		w.WriteHeader(http.StatusCreated)
	}))
	defer server.Close()

	// Use a small wrapper whose URL builder records calls. The request-scoped
	// plan must make the transport skip this builder entirely.
	adaptor := &plannedURLTaskAdaptor{
		testTaskAdaptor: testTaskAdaptor{url: server.URL + "/unexpected"},
		buildCalls:      &calls,
	}
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
	info := &relaycommon.RelayInfo{
		TaskRelayInfo: &relaycommon.TaskRelayInfo{SubmitRequestURL: server.URL + "/planned/v2/tasks?api-version=2026-01"},
		ChannelMeta:   &relaycommon.ChannelMeta{},
	}

	resp, err := DoTaskApiRequest(adaptor, ctx, info, http.NoBody)
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, int32(0), calls.Load())
}

type testTaskAdaptor struct {
	url string
}

type plannedURLTaskAdaptor struct {
	testTaskAdaptor
	buildCalls *atomic.Int32
}

func (a *plannedURLTaskAdaptor) BuildRequestURL(info *relaycommon.RelayInfo) (string, error) {
	if a.buildCalls != nil {
		a.buildCalls.Add(1)
	}
	return a.testTaskAdaptor.BuildRequestURL(info)
}

func (a *testTaskAdaptor) Init(_ *relaycommon.RelayInfo) {}

func (a *testTaskAdaptor) ValidateRequestAndSetAction(_ *gin.Context, _ *relaycommon.RelayInfo) *dto.TaskError {
	return nil
}

func (a *testTaskAdaptor) EstimateBilling(_ *gin.Context, _ *relaycommon.RelayInfo) map[string]float64 {
	return nil
}

func (a *testTaskAdaptor) AdjustBillingOnSubmit(_ *relaycommon.RelayInfo, _ []byte) map[string]float64 {
	return nil
}

func (a *testTaskAdaptor) AdjustBillingOnComplete(_ *model.Task, _ *relaycommon.TaskInfo) int {
	return 0
}

func (a *testTaskAdaptor) BuildRequestURL(_ *relaycommon.RelayInfo) (string, error) {
	return a.url, nil
}

func (a *testTaskAdaptor) BuildRequestHeader(_ *gin.Context, req *http.Request, _ *relaycommon.RelayInfo) error {
	req.Header.Set("Authorization", "Bearer original")
	return nil
}

func (a *testTaskAdaptor) BuildRequestBody(_ *gin.Context, _ *relaycommon.RelayInfo) (io.Reader, error) {
	return http.NoBody, nil
}

func (a *testTaskAdaptor) DoRequest(_ *gin.Context, _ *relaycommon.RelayInfo, _ io.Reader) (*http.Response, error) {
	return nil, fmt.Errorf("DoRequest should not be called in this test")
}

func (a *testTaskAdaptor) DoResponse(_ *gin.Context, _ *http.Response, _ *relaycommon.RelayInfo) (string, []byte, *dto.TaskError) {
	return "", nil, nil
}

func (a *testTaskAdaptor) GetModelList() []string {
	return nil
}

func (a *testTaskAdaptor) GetChannelName() string {
	return "test"
}

func (a *testTaskAdaptor) FetchTask(_ string, _ string, _ map[string]any, _ string, _ ...http.Header) (*http.Response, error) {
	return nil, nil
}

func (a *testTaskAdaptor) FetchTaskWithContext(context.Context, string, string, map[string]any, string, ...http.Header) (*http.Response, error) {
	return nil, nil
}

func (a *testTaskAdaptor) ParseTaskResult(_ []byte, _ string, _ ...http.Header) (*relaycommon.TaskInfo, error) {
	return nil, nil
}

type signedHeaderTaskAdaptor struct {
	testTaskAdaptor
}

type testWssAdaptor struct {
	url string
}

func (a *testWssAdaptor) Init(_ *relaycommon.RelayInfo) {}

func (a *testWssAdaptor) GetRequestURL(_ *relaycommon.RelayInfo) (string, error) {
	return a.url, nil
}

func (a *testWssAdaptor) SetupRequestHeader(_ *gin.Context, _ *http.Header, _ *relaycommon.RelayInfo) error {
	return nil
}

func (a *testWssAdaptor) ConvertOpenAIRequest(_ *gin.Context, _ *relaycommon.RelayInfo, _ *dto.GeneralOpenAIRequest) (any, error) {
	return nil, nil
}

func (a *testWssAdaptor) ConvertRerankRequest(_ *gin.Context, _ int, _ dto.RerankRequest) (any, error) {
	return nil, nil
}

func (a *testWssAdaptor) ConvertEmbeddingRequest(_ *gin.Context, _ *relaycommon.RelayInfo, _ dto.EmbeddingRequest) (any, error) {
	return nil, nil
}

func (a *testWssAdaptor) ConvertAudioRequest(_ *gin.Context, _ *relaycommon.RelayInfo, _ dto.AudioRequest) (io.Reader, error) {
	return nil, nil
}

func (a *testWssAdaptor) ConvertImageRequest(_ *gin.Context, _ *relaycommon.RelayInfo, _ dto.ImageRequest) (any, error) {
	return nil, nil
}

func (a *testWssAdaptor) ConvertOpenAIResponsesRequest(_ *gin.Context, _ *relaycommon.RelayInfo, _ dto.OpenAIResponsesRequest) (any, error) {
	return nil, nil
}

func (a *testWssAdaptor) DoRequest(_ *gin.Context, _ *relaycommon.RelayInfo, _ io.Reader) (any, error) {
	return nil, nil
}

func (a *testWssAdaptor) DoResponse(_ *gin.Context, _ *http.Response, _ *relaycommon.RelayInfo) (any, *types.NewAPIError) {
	return nil, nil
}

func (a *testWssAdaptor) GetModelList() []string {
	return nil
}

func (a *testWssAdaptor) GetChannelName() string {
	return "test-wss"
}

func (a *testWssAdaptor) ConvertClaudeRequest(_ *gin.Context, _ *relaycommon.RelayInfo, _ *dto.ClaudeRequest) (any, error) {
	return nil, nil
}

func (a *testWssAdaptor) ConvertGeminiRequest(_ *gin.Context, _ *relaycommon.RelayInfo, _ *dto.GeminiChatRequest) (any, error) {
	return nil, nil
}

func (a *signedHeaderTaskAdaptor) BuildRequestURL(_ *relaycommon.RelayInfo) (string, error) {
	return a.url, nil
}

func (a *signedHeaderTaskAdaptor) BuildRequestHeaderWithRuntimeHeaderOverride(_ *gin.Context, req *http.Request, _ *relaycommon.RelayInfo, headerOverride map[string]string) error {
	req.Header.Set("Content-Type", "application/json")
	applyHeaderOverrideToRequest(req, headerOverride)
	req.Header.Set("Authorization", "signed:"+req.Header.Get("Content-Type")+":"+req.Host)
	return nil
}

func TestProcessHeaderOverride_HeaderProfileMissingFails(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelOtherSettings: dto.ChannelOtherSettings{
				HeaderProfileStrategy: &dto.HeaderProfileStrategy{
					Enabled:            true,
					Mode:               dto.HeaderProfileModeFixed,
					SelectedProfileIDs: []string{"missing"},
				},
			},
		},
	}

	headers, err := processHeaderOverride(info, ctx)
	require.Error(t, err)
	require.Nil(t, headers)
}

func TestProcessHeaderOverride_PassthroughSkipsAcceptEncoding(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	ctx.Request.Header.Set("X-Trace-Id", "trace-123")
	ctx.Request.Header.Set("Accept-Encoding", "gzip")

	info := &relaycommon.RelayInfo{
		IsChannelTest: false,
		ChannelMeta: &relaycommon.ChannelMeta{
			HeadersOverride: map[string]any{
				"*": "",
			},
		},
	}

	headers, err := processHeaderOverride(info, ctx)
	require.NoError(t, err)
	require.Equal(t, "trace-123", headers["x-trace-id"])

	_, hasAcceptEncoding := headers["accept-encoding"]
	require.False(t, hasAcceptEncoding)
}

func TestProcessHeaderOverride_PassHeadersTemplateSetsRuntimeHeaders(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	ctx.Request.Header.Set("Originator", "Codex CLI")
	ctx.Request.Header.Set("Session_id", "sess-123")
	ctx.Request.Header.Set("X-Codex-Window-Id", "window-abc")
	ctx.Request.Header.Set("X-Client-Request-Id", "request-def")

	info := &relaycommon.RelayInfo{
		IsChannelTest: false,
		RequestHeaders: map[string]string{
			"Originator":          "Codex CLI",
			"Session_id":          "sess-123",
			"X-Codex-Window-Id":   "window-abc",
			"X-Client-Request-Id": "request-def",
		},
		ChannelMeta: &relaycommon.ChannelMeta{
			ParamOverride: map[string]any{
				"operations": []any{
					map[string]any{
						"mode":  "pass_headers",
						"value": []any{"Originator", "Session_id", "X-Codex-Beta-Features", "X-Codex-Window-Id", "X-Client-Request-Id"},
					},
				},
			},
			HeadersOverride: map[string]any{
				"X-Static": "legacy-value",
			},
		},
	}

	_, err := relaycommon.ApplyParamOverrideWithRelayInfo([]byte(`{"model":"gpt-4.1"}`), info)
	require.NoError(t, err)
	require.True(t, info.UseRuntimeHeadersOverride)
	require.Equal(t, "Codex CLI", info.RuntimeHeadersOverride["originator"])
	require.Equal(t, "sess-123", info.RuntimeHeadersOverride["session_id"])
	require.Equal(t, "window-abc", info.RuntimeHeadersOverride["x-codex-window-id"])
	require.Equal(t, "request-def", info.RuntimeHeadersOverride["x-client-request-id"])
	_, exists := info.RuntimeHeadersOverride["x-codex-beta-features"]
	require.False(t, exists)
	require.Equal(t, "legacy-value", info.RuntimeHeadersOverride["x-static"])

	headers, err := processHeaderOverride(info, ctx)
	require.NoError(t, err)
	require.Equal(t, "Codex CLI", headers["originator"])
	require.Equal(t, "sess-123", headers["session_id"])
	require.Equal(t, "window-abc", headers["x-codex-window-id"])
	require.Equal(t, "request-def", headers["x-client-request-id"])
	_, exists = headers["x-codex-beta-features"]
	require.False(t, exists)

	upstreamReq := httptest.NewRequest(http.MethodPost, "https://example.com/v1/responses", nil)
	applyHeaderOverrideToRequest(upstreamReq, headers)
	require.Equal(t, "Codex CLI", upstreamReq.Header.Get("Originator"))
	require.Equal(t, "sess-123", upstreamReq.Header.Get("Session_id"))
	require.Equal(t, "window-abc", upstreamReq.Header.Get("X-Codex-Window-Id"))
	require.Equal(t, "request-def", upstreamReq.Header.Get("X-Client-Request-Id"))
	require.Empty(t, upstreamReq.Header.Get("X-Codex-Beta-Features"))
}

func TestProcessHeaderOverride_CodexProfileAllowsDerivedSessionHeader(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	ctx.Request.Header.Set("X-Client-Request-Id", "request-123")

	info := &relaycommon.RelayInfo{
		RequestHeaders: map[string]string{
			"X-Client-Request-Id": "request-123",
		},
		ChannelMeta: &relaycommon.ChannelMeta{
			ParamOverride: map[string]any{
				"operations": []any{
					map[string]any{
						"mode":  "pass_headers",
						"value": []any{"X-Client-Request-Id"},
					},
					map[string]any{
						"mode": "copy_header",
						"from": "X-Client-Request-Id",
						"to":   "Session_id",
					},
				},
			},
			ChannelOtherSettings: dto.ChannelOtherSettings{
				HeaderProfileStrategy: &dto.HeaderProfileStrategy{
					Enabled:            true,
					Mode:               dto.HeaderProfileModeFixed,
					SelectedProfileIDs: []string{"codex-cli"},
				},
			},
		},
	}

	_, err := relaycommon.ApplyParamOverrideWithRelayInfo([]byte(`{"model":"gpt-5.6"}`), info)
	require.NoError(t, err)
	require.Equal(t, "request-123", info.RuntimePassedRequestHeaders["session_id"])

	headers, err := processHeaderOverride(info, ctx)
	require.NoError(t, err)
	require.Equal(t, "request-123", headers["session_id"])
}

func TestDoRequestRecordsUpstreamTimingOnBodyRead(t *testing.T) {
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/v1/chat/completions", nil)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(common.RequestIdKey, "upstream-req-123")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("hello"))
	}))
	defer upstream.Close()

	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{},
	}
	req, err := http.NewRequest(http.MethodGet, upstream.URL, nil)
	require.NoError(t, err)

	resp, err := doRequest(ctx, req, info)
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.Equal(t, "upstream-req-123", ctx.GetString(common.UpstreamRequestIdKey))

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, "hello", string(body))
	require.NoError(t, resp.Body.Close())

	headerMs, ok := info.UpstreamHeaderLatencyMs()
	require.True(t, ok)
	require.GreaterOrEqual(t, headerMs, int64(0))

	ttfbMs, ok := info.UpstreamFirstByteLatencyMs()
	require.True(t, ok)
	require.GreaterOrEqual(t, ttfbMs, int64(0))

	totalMs, ok := info.UpstreamTotalLatencyMs()
	require.True(t, ok)
	require.GreaterOrEqual(t, totalMs, int64(0))
	require.LessOrEqual(t, headerMs, ttfbMs)
	require.LessOrEqual(t, ttfbMs, totalMs)
}

func TestDoRequestCapturesStandardProviderRequestId(t *testing.T) {
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/v1/chat/completions", nil)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Request-Id", "provider-req-456")
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer upstream.Close()

	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{}}
	req, err := http.NewRequest(http.MethodGet, upstream.URL, nil)
	require.NoError(t, err)

	resp, err := doRequest(ctx, req, info)
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	require.Equal(t, "provider-req-456", ctx.GetString(common.UpstreamRequestIdKey))
	require.NoError(t, resp.Body.Close())
}

func TestDoRequestRecordsUpstreamEndOnCloseWithoutRead(t *testing.T) {
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/v1/chat/completions", nil)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("hello"))
	}))
	defer upstream.Close()

	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{},
	}
	req, err := http.NewRequest(http.MethodGet, upstream.URL, nil)
	require.NoError(t, err)

	resp, err := doRequest(ctx, req, info)
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.NoError(t, resp.Body.Close())

	_, ok := info.UpstreamFirstByteLatencyMs()
	require.False(t, ok)

	totalMs, ok := info.UpstreamTotalLatencyMs()
	require.True(t, ok)
	require.GreaterOrEqual(t, totalMs, int64(0))
}

func TestDoApiRequestNormalizesOpaqueResponsesReplayTransportHeaders(t *testing.T) {
	// service.InitHttpClient mutates process-wide HTTP client state, keep this test serial.
	service.InitHttpClient()

	rawBody := []byte(`{
  "future_before": {"model":"nested-ignored"},
  "model": "client-gpt-5.6-sol",
  "input": [{"type":"reasoning","encrypted_content":{"ciphertext":"opaque"}}],
  "future_after": {"model":"also-ignored"}
}`)
	location, err := common.LocateTopLevelJSONString(bytes.NewReader(rawBody), "model")
	require.NoError(t, err)
	requestBody, err := common.NewTopLevelJSONStringReplacementReader(
		bytes.NewReader(rawBody),
		int64(len(rawBody)),
		location,
		"upstream-gpt-5.6-sol-with-a-longer-name",
	)
	require.NoError(t, err)
	wantBody := bytes.Replace(
		rawBody,
		[]byte(`"client-gpt-5.6-sol"`),
		[]byte(`"upstream-gpt-5.6-sol-with-a-longer-name"`),
		1,
	)

	type upstreamRequest struct {
		body             []byte
		readErr          error
		contentLength    int64
		contentEncoding  string
		transferEncoding []string
	}
	seen := make(chan upstreamRequest, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, readErr := io.ReadAll(r.Body)
		seen <- upstreamRequest{
			body:             body,
			readErr:          readErr,
			contentLength:    r.ContentLength,
			contentEncoding:  r.Header.Get("Content-Encoding"),
			transferEncoding: append([]string(nil), r.TransferEncoding...),
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer upstream.Close()

	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	ctx.Request.Header.Set("Content-Type", "application/json")
	common.SetResponsesRequestMetadata(ctx, common.ResponsesRequestMetadata{HasOpaqueEncryptedContent: true})
	info := &relaycommon.RelayInfo{
		UpstreamRequestBodySize: int64(len(wantBody)),
		UpstreamRequestGetBody: func() (io.ReadCloser, error) {
			replay, err := common.NewTopLevelJSONStringReplacementReader(
				bytes.NewReader(rawBody),
				int64(len(rawBody)),
				location,
				"upstream-gpt-5.6-sol-with-a-longer-name",
			)
			if err != nil {
				return nil, err
			}
			return io.NopCloser(replay), nil
		},
		ChannelMeta: &relaycommon.ChannelMeta{
			HeadersOverride: map[string]interface{}{
				"Content-Encoding": "gzip",
				"Content-Length":   "1",
			},
		},
	}

	resp, err := DoApiRequest(&testWssAdaptor{url: upstream.URL}, ctx, info, requestBody)
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.NoError(t, resp.Body.Close())

	got := <-seen
	require.NoError(t, got.readErr)
	require.Equal(t, wantBody, got.body)
	require.Equal(t, int64(len(wantBody)), got.contentLength)
	require.Empty(t, got.contentEncoding)
	require.Empty(t, got.transferEncoding)
}

func TestDoRequestRecordsUpstreamEndOnTransportError(t *testing.T) {
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/v1/chat/completions", nil)

	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{},
	}
	req, err := http.NewRequest(http.MethodGet, "http://127.0.0.1:1", nil)
	require.NoError(t, err)

	resp, err := doRequestWithClient(ctx, req, info, doerFunc(func(req *http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("transport failure")
	}))
	require.Error(t, err)
	require.Nil(t, resp)

	headerMs, ok := info.UpstreamHeaderLatencyMs()
	require.False(t, ok)
	require.Zero(t, headerMs)

	ttfbMs, ok := info.UpstreamFirstByteLatencyMs()
	require.False(t, ok)
	require.Zero(t, ttfbMs)

	totalMs, ok := info.UpstreamTotalLatencyMs()
	require.True(t, ok)
	require.GreaterOrEqual(t, totalMs, int64(0))
}

func TestDoRequestWithClientConsumesRateLimitFollowupAtTransportBoundary(t *testing.T) {
	previousLimit := operation_setting.GetUpstreamRateLimitRetryLimit()
	operation_setting.SetUpstreamRateLimitRetryLimit(1)
	t.Cleanup(func() {
		operation_setting.SetUpstreamRateLimitRetryLimit(previousLimit)
	})

	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	service.ObserveUpstreamRateLimitRetry(ctx, 206)

	state, ok := service.GetUpstreamRateLimitRetryState(ctx)
	require.True(t, ok)
	require.Zero(t, state.Used)

	req, err := http.NewRequest(http.MethodPost, "https://example.test/v1/responses", nil)
	require.NoError(t, err)
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{}}
	resp, err := doRequestWithClient(ctx, req, info, doerFunc(func(*http.Request) (*http.Response, error) {
		require.Equal(t, 1, state.Used)
		require.True(t, state.Terminal)
		return &http.Response{
			StatusCode: http.StatusBadGateway,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader("upstream failure")),
		}, nil
	}))
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.NoError(t, resp.Body.Close())
}

func TestDoRequestWithClientRejectsRateLimitFollowupAfterBudgetExhausted(t *testing.T) {
	previousLimit := operation_setting.GetUpstreamRateLimitRetryLimit()
	operation_setting.SetUpstreamRateLimitRetryLimit(1)
	t.Cleanup(func() {
		operation_setting.SetUpstreamRateLimitRetryLimit(previousLimit)
	})

	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	service.ObserveUpstreamRateLimitRetry(ctx, 206)
	require.True(t, service.StartUpstreamRateLimitRetryFollowup(ctx))

	req, err := http.NewRequest(http.MethodPost, "https://example.test/v1/responses", nil)
	require.NoError(t, err)
	var calls atomic.Int32
	resp, err := doRequestWithClient(ctx, req, &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{}}, doerFunc(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return nil, nil
	}))

	var retryErr *types.NewAPIError
	require.ErrorAs(t, err, &retryErr)
	require.Nil(t, resp)
	require.Equal(t, http.StatusTooManyRequests, retryErr.StatusCode)
	require.True(t, types.IsSkipRetryError(retryErr))
	require.Zero(t, calls.Load())
}

func TestWrapUpstreamTimingBodyHandlesNilResponseBody(t *testing.T) {
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{},
	}
	info.SetUpstreamRequestStartTime()
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     make(http.Header),
		Body:       nil,
	}

	wrapUpstreamTimingBody(resp, info)

	require.Nil(t, resp.Body)
	totalMs, ok := info.UpstreamTotalLatencyMs()
	require.True(t, ok)
	require.GreaterOrEqual(t, totalMs, int64(0))
}

func TestDoRequestRecordsEndTimeForNilResponse(t *testing.T) {
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{},
	}
	req, err := http.NewRequest(http.MethodGet, "http://example.test", nil)
	require.NoError(t, err)

	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodGet, "/v1/chat/completions", nil)

	resp, err := doRequestWithClient(ctx, req, info, doerFunc(func(req *http.Request) (*http.Response, error) {
		return nil, nil
	}))
	var apiErr *types.NewAPIError
	require.ErrorAs(t, err, &apiErr)
	require.Equal(t, types.ErrorCodeUpstreamTransportInterrupted, apiErr.GetErrorCode())
	require.Equal(t, http.StatusBadGateway, apiErr.StatusCode)
	require.Nil(t, resp)

	headerMs, ok := info.UpstreamHeaderLatencyMs()
	require.False(t, ok)
	require.Zero(t, headerMs)

	ttfbMs, ok := info.UpstreamFirstByteLatencyMs()
	require.False(t, ok)
	require.Zero(t, ttfbMs)

	totalMs, ok := info.UpstreamTotalLatencyMs()
	require.True(t, ok)
	require.GreaterOrEqual(t, totalMs, int64(0))
}
