package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestGenerateTextOtherInfoOmitsInvalidFirstResponseLatency(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)

	startTime := time.Unix(1_700_000_000, 0)
	relayInfo := &relaycommon.RelayInfo{
		StartTime:   startTime,
		ChannelMeta: &relaycommon.ChannelMeta{},
	}

	other := GenerateTextOtherInfo(ctx, relayInfo, 1, 1, 1, 0, 0, -1, -1)
	_, exists := other["frt"]
	require.False(t, exists)
}

func TestGenerateTextOtherInfoIncludesValidFirstResponseLatency(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)

	startTime := time.Unix(1_700_000_000, 0)
	relayInfo := &relaycommon.RelayInfo{
		StartTime:         startTime,
		FirstResponseTime: startTime.Add(1500 * time.Millisecond),
		ChannelMeta:       &relaycommon.ChannelMeta{},
	}

	other := GenerateTextOtherInfo(ctx, relayInfo, 1, 1, 1, 0, 0, -1, -1)
	require.Equal(t, 1500.0, other["frt"])
}

func TestGenerateTextOtherInfoIncludesUpstreamTiming(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)

	base := time.Unix(1_700_000_000, 0)
	relayInfo := &relaycommon.RelayInfo{
		ChannelMeta:           &relaycommon.ChannelMeta{},
		UpstreamRequestStart:  base,
		UpstreamHeaderTime:    base.Add(120 * time.Millisecond),
		UpstreamFirstByteTime: base.Add(250 * time.Millisecond),
		UpstreamEndTime:       base.Add(900 * time.Millisecond),
	}

	other := GenerateTextOtherInfo(ctx, relayInfo, 1, 1, 1, 0, 0, -1, -1)
	require.Equal(t, 120.0, other["upstream_header_ms"])
	require.Equal(t, 250.0, other["upstream_ttfb_ms"])
	require.Equal(t, 900.0, other["upstream_total_ms"])
}

func TestGenerateTextOtherInfoIncludesUpstreamRateLimitRetryState(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousLimit := operation_setting.GetUpstreamRateLimitRetryLimit()
	operation_setting.SetUpstreamRateLimitRetryLimit(1)
	t.Cleanup(func() {
		operation_setting.SetUpstreamRateLimitRetryLimit(previousLimit)
	})

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	ObserveUpstreamRateLimitRetry(ctx, 206)
	StartUpstreamRateLimitRetryFollowup(ctx)

	other := GenerateTextOtherInfo(ctx, &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{}}, 1, 1, 1, 0, 0, -1, -1)
	adminInfo, ok := other["admin_info"].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, 1, adminInfo["upstream_rate_limit_retry_limit"])
	require.Equal(t, 1, adminInfo["upstream_rate_limit_retry_used"])
	require.Equal(t, true, adminInfo["upstream_rate_limit_retry_terminal"])
	require.Equal(t, 206, adminInfo["upstream_rate_limit_trigger_channel_id"])
}

func TestGenerateTextOtherInfoIncludesUpstreamRequestPath(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest("POST", "/v1/messages", nil)

	other := GenerateTextOtherInfo(ctx, &relaycommon.RelayInfo{
		ChannelMeta:         &relaycommon.ChannelMeta{},
		UpstreamRequestPath: "/v1/chat/completions",
	}, 1, 1, 1, 0, 0, -1, -1)

	require.Equal(t, "/v1/messages", other["request_path"])
	require.Equal(t, "/v1/chat/completions", other["upstream_request_path"])
}

func TestAppendStreamStatusCategorizesClientGoneAsCanceled(t *testing.T) {
	ss := relaycommon.NewStreamStatus()
	ss.SetEndReason(relaycommon.StreamEndReasonClientGone, context.Canceled)

	other := make(map[string]interface{})
	appendStreamStatus(&relaycommon.RelayInfo{
		IsStream:     true,
		StreamStatus: ss,
	}, other)

	streamInfo, ok := other["stream_status"].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, "canceled", streamInfo["status"])
	require.Equal(t, "client_gone", streamInfo["end_reason"])
	require.Equal(t, context.Canceled.Error(), streamInfo["end_error"])
}

func TestAppendStreamStatusKeepsSoftErroredClientGoneAsError(t *testing.T) {
	ss := relaycommon.NewStreamStatus()
	ss.RecordError("upstream warning")
	ss.SetEndReason(relaycommon.StreamEndReasonClientGone, context.Canceled)

	other := make(map[string]interface{})
	appendStreamStatus(&relaycommon.RelayInfo{
		IsStream:     true,
		StreamStatus: ss,
	}, other)

	streamInfo, ok := other["stream_status"].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, "error", streamInfo["status"])
	require.Equal(t, "client_gone", streamInfo["end_reason"])
	require.Equal(t, 1, streamInfo["error_count"])
}

func TestAppendStreamStatusKeepsBenignClientGoneAsCanceled(t *testing.T) {
	ss := relaycommon.NewStreamStatus()
	ss.RecordError("request context done: context canceled")
	ss.SetEndReason(relaycommon.StreamEndReasonClientGone, context.Canceled)

	other := make(map[string]interface{})
	appendStreamStatus(&relaycommon.RelayInfo{
		IsStream:     true,
		StreamStatus: ss,
	}, other)

	streamInfo, ok := other["stream_status"].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, "canceled", streamInfo["status"])
	require.Equal(t, "client_gone", streamInfo["end_reason"])
	require.Equal(t, 1, streamInfo["error_count"])
}

func TestAppendStreamStatusMarksInterruptedAfterChunksAsPartial(t *testing.T) {
	ss := relaycommon.NewStreamStatus()
	ss.SetEndReason(relaycommon.StreamEndReasonUpstreamInterrupted, io.ErrUnexpectedEOF)

	other := make(map[string]interface{})
	appendStreamStatus(&relaycommon.RelayInfo{
		IsStream:              true,
		ReceivedResponseCount: 3,
		StreamStatus:          ss,
	}, other)

	streamInfo, ok := other["stream_status"].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, "partial", streamInfo["status"])
	require.Equal(t, "upstream_transport_interrupted", streamInfo["end_reason"])
	require.Equal(t, io.ErrUnexpectedEOF.Error(), streamInfo["end_error"])
}

func TestAppendStreamStatusKeepsInterruptedAfterChunksWithErrorsAsError(t *testing.T) {
	ss := relaycommon.NewStreamStatus()
	ss.RecordError("upstream reported an error")
	ss.SetEndReason(relaycommon.StreamEndReasonUpstreamInterrupted, io.ErrUnexpectedEOF)

	other := make(map[string]interface{})
	appendStreamStatus(&relaycommon.RelayInfo{
		IsStream:              true,
		ReceivedResponseCount: 3,
		StreamStatus:          ss,
	}, other)

	streamInfo, ok := other["stream_status"].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, "error", streamInfo["status"])
	require.Equal(t, "upstream_transport_interrupted", streamInfo["end_reason"])
	require.Equal(t, 1, streamInfo["error_count"])
}

func TestAppendStreamStatusKeepsInterruptedBeforeChunksAsError(t *testing.T) {
	ss := relaycommon.NewStreamStatus()
	ss.SetEndReason(relaycommon.StreamEndReasonUpstreamInterrupted, io.ErrUnexpectedEOF)

	other := make(map[string]interface{})
	appendStreamStatus(&relaycommon.RelayInfo{
		IsStream:     true,
		StreamStatus: ss,
	}, other)

	streamInfo, ok := other["stream_status"].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, "error", streamInfo["status"])
	require.Equal(t, "upstream_transport_interrupted", streamInfo["end_reason"])
}

func TestSanitizeStreamErrorForLogRedactsSensitiveValuesAndControls(t *testing.T) {
	input := "upstream response\x00 authorization: Bearer super-secret-token cookie=session=secret; encrypted_content=opaque-reasoning https://api.example.com/v1/responses"
	got := sanitizeStreamErrorForLog(input)

	require.NotContains(t, got, "super-secret-token")
	require.NotContains(t, got, "session=secret")
	require.NotContains(t, got, "opaque-reasoning")
	require.NotContains(t, got, "api.example.com")
	require.NotContains(t, got, "\x00")
	require.LessOrEqual(t, len(got), streamErrorLogContentLimit)
	require.True(t, utf8.ValidString(got))
}

func TestSanitizeStreamErrorForLogPreservesFollowingDiagnosticFields(t *testing.T) {
	got := sanitizeStreamErrorForLog("token=secret-value upstream_status=502 route=/v1/responses")

	require.NotContains(t, got, "secret-value")
	require.Contains(t, got, "upstream_status=502")
	require.Contains(t, got, "route=/v1/responses")
}

func TestSanitizeStreamErrorForLogBoundsLongUTF8Text(t *testing.T) {
	got := sanitizeStreamErrorForLog(strings.Repeat("界", streamErrorLogContentLimit))

	require.LessOrEqual(t, len(got), streamErrorLogContentLimit)
	require.True(t, utf8.ValidString(got))
	require.Contains(t, got, "[truncated]")
}

func TestAppendStreamStatusSanitizesEndAndSoftErrors(t *testing.T) {
	ss := relaycommon.NewStreamStatus()
	ss.RecordError("Authorization: Bearer soft-secret\x01")
	ss.SetEndReason(relaycommon.StreamEndReasonUpstreamInterrupted, errors.New("Cookie: session=private; "+strings.Repeat("x", streamErrorLogContentLimit+20)))

	other := make(map[string]interface{})
	appendStreamStatus(&relaycommon.RelayInfo{
		IsStream:     true,
		StreamStatus: ss,
	}, other)

	streamInfo, ok := other["stream_status"].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, "upstream_transport_interrupted", streamInfo["end_reason"])
	require.NotContains(t, streamInfo["end_error"], "session=private")
	messages, ok := streamInfo["errors"].([]string)
	require.True(t, ok)
	require.Len(t, messages, 1)
	require.NotContains(t, messages[0], "soft-secret")
	require.NotContains(t, messages[0], "\x01")
}

func TestGenerateTextOtherInfoIncludesRequestHeaderPolicyAudit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
	common.SetContextKey(ctx, constant.ContextKeyChannelHeaderPolicyAudit, RuntimeHeaderPolicyAudit{
		HeaderPolicyMode:        "merge",
		AppliedHeaderKeys:       []string{"User-Agent", "X-Test"},
		AppliedHeaders:          []AppliedHeaderAuditEntry{{Key: "User-Agent", Value: dto.BuiltinCodexCLIUserAgent}, {Key: "X-Test", Value: "test-value"}},
		HeaderProfileID:         "codex-cli",
		HeaderProfileMode:       "fixed",
		HeaderProfileApplied:    true,
		UserAgentApplied:        true,
		SelectedUserAgent:       dto.BuiltinCodexCLIUserAgent,
		AppliedUserAgent:        dto.BuiltinCodexCLIUserAgent,
		UserAgentStrategyMode:   "round_robin",
		UserAgentStrategyScope:  "tag:new.xem8k5.top",
		OverrideStaticUserAgent: true,
	})

	other := GenerateTextOtherInfo(ctx, &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{}}, 1, 1, 1, 0, 0, -1, -1)
	info, ok := other["request_header_policy"].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, "merge", info["mode"])
	require.Equal(t, "codex-cli", info["header_profile_id"])
	require.Equal(t, "fixed", info["header_profile_mode"])
	require.Equal(t, true, info["header_profile_applied"])
	require.Equal(t, "round_robin", info["ua_strategy_mode"])
	require.Equal(t, "tag:new.xem8k5.top", info["ua_strategy_scope"])
	require.Equal(t, dto.BuiltinCodexCLIUserAgent, info["selected_user_agent"])
	require.Equal(t, dto.BuiltinCodexCLIUserAgent, info["applied_user_agent"])
	require.Equal(t, true, info["override_static_user_agent"])
	require.Equal(t, true, info["user_agent_applied"])
	require.Equal(t, []string{"User-Agent", "X-Test"}, info["applied_header_keys"])
	require.Equal(t, []AppliedHeaderAuditEntry{{Key: "User-Agent", Value: dto.BuiltinCodexCLIUserAgent}, {Key: "X-Test", Value: AppliedHeaderAuditRedactedValue}}, info["applied_headers"])
}

func TestCollectRuntimeHeaderAuditEntriesRedactsNonVisibleHeaderValues(t *testing.T) {
	entries := collectRuntimeHeaderAuditEntries(map[string]any{
		"Api-Key":               "azure-secret",
		"Originator":            "codex-tui",
		"X-Codex-Turn-Metadata": `{"session_id":"session-123","workspaces":{"/repo":{"associated_remote_urls":{"origin":"https://example.com/repo.git"}}}}`,
		"X-Codex-Window-Id":     "window-123",
		"X-Test":                "test-value",
		"X-Upstream-Auth":       "Bearer copied-secret",
	})

	require.ElementsMatch(t, []AppliedHeaderAuditEntry{
		{Key: "Api-Key", Value: AppliedHeaderAuditRedactedValue},
		{Key: "Originator", Value: "codex-tui"},
		{Key: "X-Codex-Turn-Metadata", Value: AppliedHeaderAuditRedactedValue},
		{Key: "X-Codex-Window-Id", Value: "window-123"},
		{Key: "X-Test", Value: AppliedHeaderAuditRedactedValue},
		{Key: "X-Upstream-Auth", Value: AppliedHeaderAuditRedactedValue},
	}, entries)
}

func TestAppendRequestHeaderPolicyInfoSanitizesRawAuditValues(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
	common.SetContextKey(ctx, constant.ContextKeyChannelHeaderPolicyAudit, RuntimeHeaderPolicyAudit{
		HeaderPolicyMode:  "merge",
		AppliedHeaderKeys: []string{"Originator", "X-Upstream-Auth"},
		AppliedHeaders: []AppliedHeaderAuditEntry{
			{Key: "Originator", Value: "codex-tui"},
			{Key: "X-Upstream-Auth", Value: "Bearer copied-secret"},
		},
	})

	other := map[string]interface{}{}
	AppendRequestHeaderPolicyInfo(ctx, other)

	info, ok := other["request_header_policy"].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, []AppliedHeaderAuditEntry{
		{Key: "Originator", Value: "codex-tui"},
		{Key: "X-Upstream-Auth", Value: AppliedHeaderAuditRedactedValue},
	}, info["applied_headers"])
}

func TestGenerateTextOtherInfoKeepsSelectedAndAppliedUserAgentSeparate(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
	common.SetContextKey(ctx, constant.ContextKeyChannelHeaderPolicyAudit, RuntimeHeaderPolicyAudit{
		HeaderPolicyMode:  "merge",
		SelectedUserAgent: "selected-ua",
		AppliedUserAgent:  "applied-ua",
		UserAgentApplied:  true,
	})

	other := GenerateTextOtherInfo(ctx, &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{}}, 1, 1, 1, 0, 0, -1, -1)
	info, ok := other["request_header_policy"].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, "selected-ua", info["selected_user_agent"])
	require.Equal(t, "applied-ua", info["applied_user_agent"])
}

func TestAppendRequestHeaderPolicyInfoIncludesCodexDynamicHeaderAudit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	common.SetContextKey(ctx, constant.ContextKeyChannelHeaderPolicyAudit, RuntimeHeaderPolicyAudit{
		HeaderPolicyMode:          "prefer_channel",
		CodexDynamicHeadersStatus: "absent",
	})

	other := map[string]interface{}{}
	AppendRequestHeaderPolicyInfo(ctx, other)

	info, ok := other["request_header_policy"].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, "absent", info["codex_dynamic_headers_status"])
	_, exists := info["codex_dynamic_header_keys"]
	require.False(t, exists)
}

func TestGenerateTextOtherInfoIncludesResponsesProfileAndPreviousIDAction(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	common.SetContextKey(ctx, constant.ContextKeyResponsesPreviousIDAction, "rejected_by_upstream_profile")

	other := GenerateTextOtherInfo(ctx, &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelOtherSettings: dto.ChannelOtherSettings{
				ResponsesUpstreamProfile: dto.ResponsesUpstreamProfileSub2APIHTTP,
			},
		},
	}, 1, 1, 1, 0, 0, -1, -1)

	require.Equal(t, "sub2api_http", other["responses_upstream_profile"])
	require.Equal(t, "rejected_by_upstream_profile", other["responses_previous_id_action"])
}

func TestGenerateTextOtherInfoIncludesResponsesChatCompatMarkers(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	common.SetContextKey(ctx, constant.ContextKeyResponsesChatCompatIgnoredEncryptedInclude, true)
	common.SetContextKey(ctx, constant.ContextKeyResponsesChatCompatReasoningSummaryMapped, true)

	other := GenerateTextOtherInfo(ctx, &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{},
	}, 1, 1, 1, 0, 0, -1, -1)

	require.Equal(t, true, other["responses_chat_compat_ignored_encrypted_include"])
	require.Equal(t, true, other["responses_chat_compat_reasoning_summary_mapped"])
}

func TestGenerateTextOtherInfoIncludesMissingLocalSyntheticStateAction(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	common.SetContextKey(ctx, constant.ContextKeyResponsesCompactVisibleOnlyFallbackAttempted, true)
	common.SetContextKey(ctx, constant.ContextKeyResponsesPreviousIDAction, "stale_local_synthetic_state_visible_only")
	common.SetContextKey(ctx, constant.ContextKeyResponsesCompactStateLookup, "miss")
	common.SetContextKey(ctx, constant.ContextKeyResponsesCompactStateScopeResult, "not_found")
	common.SetContextKey(ctx, constant.ContextKeyResponsesCompactMarkerKind, "synthetic_summary")
	common.SetContextKey(ctx, constant.ContextKeyResponsesCompactRouteDecision, "visible_only_fallback")
	common.SetContextKey(ctx, constant.ContextKeyResponsesCompactFallbackReason, "state_not_found_visible_input")

	other := GenerateTextOtherInfo(ctx, &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: constant.ChannelTypeOpenAI,
			ChannelOtherSettings: dto.ChannelOtherSettings{
				ResponsesUpstreamProfile: dto.ResponsesUpstreamProfileOfficialOpenAI,
			},
		},
	}, 1, 1, 1, 0, 0, -1, -1)

	require.Equal(t, "official_openai", other["responses_upstream_profile"])
	require.Equal(t, "stale_local_synthetic_state_visible_only", other["responses_previous_id_action"])
	require.Equal(t, true, other["responses_compact_visible_only_fallback"])
	require.Equal(t, "miss", other["responses_compact_state_lookup"])
	require.Equal(t, "not_found", other["responses_compact_state_scope_result"])
	require.Equal(t, "synthetic_summary", other["responses_compact_marker_kind"])
	require.Equal(t, "visible_only_fallback", other["responses_compact_route_decision"])
	require.Equal(t, "state_not_found_visible_input", other["responses_compact_fallback_reason"])
	require.NotContains(t, other, "responses_compact_state_restored")
	require.NotContains(t, other, "responses_compact_model_changed")
	require.NotContains(t, other, "responses_compact_state_hash")
	snapshot, ok := other["channel_capability_snapshot"].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, "explicit_settings", snapshot["source"])
	require.Equal(t, "official_openai", snapshot["profile"])
	require.Equal(t, "auto", snapshot["compact_mode_setting"])
	require.Equal(t, "native", snapshot["compact_mode_effective"])
	require.Equal(t, true, snapshot["supports_responses"])
	require.Equal(t, true, snapshot["supports_responses_compact"])
	require.Equal(t, true, snapshot["supports_chat"])
	require.Equal(t, true, snapshot["supports_rest_previous_response_id"])
	require.Equal(t, true, snapshot["supports_compaction_item_passthrough"])
	require.Equal(t, true, snapshot["supports_function_tools"])
	require.Equal(t, true, snapshot["supports_custom_tools"])
	require.Equal(t, true, snapshot["supports_namespace_tools"])
	require.Equal(t, true, snapshot["supports_tool_search"])
}

func TestGenerateTextOtherInfoIncludesNativeOpaqueRecordedState(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest("POST", "/v1/responses/compact", nil)
	common.SetContextKey(ctx, constant.ContextKeyResponsesCompactStateLookup, "recorded")
	common.SetContextKey(ctx, constant.ContextKeyResponsesCompactStateScopeResult, "strict")
	common.SetContextKey(ctx, constant.ContextKeyResponsesCompactMarkerKind, "native_opaque")
	common.SetContextKey(ctx, constant.ContextKeyResponsesCompactRouteDecision, "native_opaque_recorded")
	common.SetContextKey(ctx, constant.ContextKeyResponsesCompactStateHash, "opaque-hash-for-log")
	common.SetContextKey(ctx, constant.ContextKeyResponsesCompactionOutput, true)

	other := GenerateTextOtherInfo(ctx, &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: constant.ChannelTypeOpenAI,
			ChannelOtherSettings: dto.ChannelOtherSettings{
				ResponsesUpstreamProfile: dto.ResponsesUpstreamProfileOfficialOpenAI,
			},
		},
	}, 1, 1, 1, 0, 0, -1, -1)

	require.Equal(t, "official_openai", other["responses_upstream_profile"])
	require.Equal(t, "recorded", other["responses_compact_state_lookup"])
	require.Equal(t, "strict", other["responses_compact_state_scope_result"])
	require.Equal(t, "native_opaque", other["responses_compact_marker_kind"])
	require.Equal(t, "native_opaque_recorded", other["responses_compact_route_decision"])
	require.Equal(t, "opaque-hash-for-log", other["responses_compact_state_hash"])
	require.Equal(t, "remote_v2", other["responses_compact_mode"])
	require.Equal(t, "/v1/responses/compact", other["responses_compact_upstream_path"])
}

func TestGenerateTextOtherInfoIncludesResponsesCompactChannelSkip(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	common.SetContextKey(ctx, constant.ContextKeyResponsesCompactChannelSkip, "channel_skipped_unsupported_compaction")

	other := GenerateTextOtherInfo(ctx, &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: constant.ChannelTypeOpenAI,
			ChannelOtherSettings: dto.ChannelOtherSettings{
				ResponsesUpstreamProfile: dto.ResponsesUpstreamProfileSub2APIHTTP,
			},
		},
	}, 1, 1, 1, 0, 0, -1, -1)

	require.Equal(t, "channel_skipped_unsupported_compaction", other["responses_compact_channel_skip"])
}

func TestGenerateTextOtherInfoIncludesResponsesRoutingChannelSkips(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	expected := []dto.ResponsesRoutingChannelSkip{
		{ChannelID: 2, Reason: "unsupported_custom_tools"},
		{ChannelID: 168, Reason: "unsupported_namespace_tools"},
	}
	common.SetContextKey(ctx, constant.ContextKeyResponsesRoutingChannelSkips, expected)

	other := GenerateTextOtherInfo(ctx, &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeOpenAI},
	}, 1, 1, 1, 0, 0, -1, -1)

	require.Equal(t, expected, other["responses_routing_channel_skips"])
}

func TestGenerateTextOtherInfoIncludesEncryptedReasoningReplayDecision(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	ctx.Set("responses_encrypted_reasoning_replay_action", "forwarded_native_unverified")
	ctx.Set("responses_encrypted_reasoning_replay_capability", "unknown")

	other := GenerateTextOtherInfo(ctx, &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeOpenAI},
	}, 1, 1, 1, 0, 0, -1, -1)

	require.Equal(t, "forwarded_native_unverified", other["responses_encrypted_reasoning_replay_action"])
	require.Equal(t, "unknown", other["responses_encrypted_reasoning_replay_capability"])
}

func TestResponsesChannelCapabilitySnapshotTreatsSub2APIHTTPAsNoRESTPreviousID(t *testing.T) {
	snapshot := ResponsesChannelCapabilitySnapshot(&relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: constant.ChannelTypeOpenAI,
		},
	}, dto.ChannelOtherSettings{
		ResponsesCompactMode:     dto.ResponsesCompactModeAuto,
		ResponsesUpstreamProfile: dto.ResponsesUpstreamProfileSub2APIHTTP,
	})

	require.Equal(t, "sub2api_http", snapshot["profile"])
	require.Equal(t, "auto", snapshot["compact_mode_setting"])
	require.Equal(t, "native", snapshot["compact_mode_effective"])
	require.Equal(t, true, snapshot["supports_responses"])
	require.Equal(t, false, snapshot["supports_responses_compact"])
	require.Equal(t, false, snapshot["supports_rest_previous_response_id"])
	require.Equal(t, false, snapshot["supports_compaction_item_passthrough"])
	require.Equal(t, true, snapshot["supports_function_tools"])
	require.Equal(t, false, snapshot["supports_custom_tools"])
	require.Equal(t, false, snapshot["supports_namespace_tools"])
	require.Equal(t, false, snapshot["supports_tool_search"])
	require.Equal(t, "unsupported", snapshot["reasoning_context_capability"])
	require.Equal(t, false, snapshot["supports_reasoning_context"])
	require.Equal(t, "unsupported", snapshot["encrypted_reasoning_replay_capability"])
	require.Equal(t, false, snapshot["supports_encrypted_reasoning_replay"])
	require.Equal(t, true, snapshot["strips_responses_reasoning_context"])
	require.Equal(t, true, snapshot["strips_responses_encrypted_reasoning"])
}

func TestResponsesChannelCapabilitySnapshotIncludesStreamOptionsIncludeUsageCapability(t *testing.T) {
	unsupported := false
	snapshot := ResponsesChannelCapabilitySnapshot(&relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: constant.ChannelTypeOpenAI,
		},
	}, dto.ChannelOtherSettings{
		ResponsesCapabilityRegistry: &dto.ResponsesChannelCapabilityRegistry{
			SupportsStreamOptionsIncludeUsage: &unsupported,
		},
	})

	require.Equal(t, false, snapshot["supports_stream_options_include_usage"])
}

func TestGenerateTextOtherInfoIncludesStreamOptionsIncludeUsageRecoveryMarkers(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	common.SetContextKey(ctx, constant.ContextKeyResponsesStreamOptionsIncludeUsageRetry, true)
	common.SetContextKey(ctx, constant.ContextKeyResponsesStreamOptionsIncludeUsageRetryChannelID, 72)
	common.SetContextKey(ctx, constant.ContextKeyResponsesStreamOptionsCapabilityStripped, true)
	common.SetContextKey(ctx, constant.ContextKeyResponsesStreamOptionsCapabilityStrippedChannelID, 72)

	other := GenerateTextOtherInfo(ctx, &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{ChannelId: 72},
	}, 1, 1, 1, 0, 0, -1, -1)

	require.Equal(t, true, other["responses_stream_options_include_usage_retry"])
	require.Equal(t, true, other["responses_stream_options_include_usage_capability_stripped"])
}

func TestGenerateTextOtherInfoOmitsStreamOptionsRecoveryMarkersFromAnotherChannel(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	common.SetContextKey(ctx, constant.ContextKeyResponsesStreamOptionsIncludeUsageRetry, true)
	common.SetContextKey(ctx, constant.ContextKeyResponsesStreamOptionsIncludeUsageRetryChannelID, 72)
	common.SetContextKey(ctx, constant.ContextKeyResponsesStreamOptionsCapabilityStripped, true)
	common.SetContextKey(ctx, constant.ContextKeyResponsesStreamOptionsCapabilityStrippedChannelID, 72)

	other := GenerateTextOtherInfo(ctx, &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{ChannelId: 73},
	}, 1, 1, 1, 0, 0, -1, -1)

	_, retried := other["responses_stream_options_include_usage_retry"]
	_, stripped := other["responses_stream_options_include_usage_capability_stripped"]
	require.False(t, retried)
	require.False(t, stripped)
}

func TestGenerateTextOtherInfoIncludesResponsesReasoningContextAction(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	common.SetContextKey(ctx, constant.ContextKeyResponsesReasoningContextAction, "forwarded_unverified_capability")

	other := GenerateTextOtherInfo(ctx, &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeOpenAI},
	}, 1, 1, 1, 0, 0, -1, -1)

	require.Equal(t, "forwarded_unverified_capability", other["responses_reasoning_context_action"])
}

func TestGenerateTextOtherInfoIncludesEncryptedContextRetryBlockedAfterEvent(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	common.SetContextKey(ctx, constant.ContextKeyResponsesEncryptedContextRetryBlockedAfterEvent, dto.ResponsesOutputTypeItemAdded)

	other := GenerateTextOtherInfo(ctx, &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeOpenAI},
	}, 1, 1, 1, 0, 0, -1, -1)

	require.Equal(t, dto.ResponsesOutputTypeItemAdded, other["responses_encrypted_context_retry_blocked_after_event"])
}

func TestGenerateTextOtherInfoIncludesChannelHealthRoutingAudit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	common.SetContextKey(ctx, constant.ContextKeyChannelHealthRoutingState, &channelHealthRoutingState{
		RedisUnavailable: true,
		Events: []dto.ChannelHealthRoutingEvent{
			{Group: "coding", ModelName: "gpt-5.6-sol", ChannelID: 206, Action: string(ChannelHealthSelectionCooldown), StatusCode: http.StatusBadGateway, ErrorCode: string(types.ErrorCodeBadResponseStatusCode)},
			{Group: "coding", ModelName: "gpt-5.6-sol", ChannelID: 207, Action: "half_open_recovered"},
		},
	})

	other := GenerateTextOtherInfo(ctx, &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeOpenAI},
	}, 1, 1, 1, 0, 0, -1, -1)

	adminInfo, ok := other["admin_info"].(map[string]interface{})
	require.True(t, ok)
	healthInfo, ok := adminInfo["channel_health"].(dto.ChannelHealthRoutingInfo)
	require.True(t, ok)
	require.True(t, healthInfo.RedisUnavailable)
	require.Equal(t, []dto.ChannelHealthRoutingEvent{
		{Group: "coding", ModelName: "gpt-5.6-sol", ChannelID: 206, Action: string(ChannelHealthSelectionCooldown), StatusCode: http.StatusBadGateway, ErrorCode: string(types.ErrorCodeBadResponseStatusCode)},
		{Group: "coding", ModelName: "gpt-5.6-sol", ChannelID: 207, Action: "half_open_recovered"},
	}, healthInfo.Events)
}

func TestResponsesChannelCapabilitySnapshotMarksSafeDefaultSource(t *testing.T) {
	snapshot := ResponsesChannelCapabilitySnapshot(&relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: constant.ChannelTypeOpenAI,
		},
	}, dto.ChannelOtherSettings{})

	require.Equal(t, "safe_default", snapshot["source"])
	require.Empty(t, snapshot["profile"])
	require.Equal(t, true, snapshot["supports_compaction_item_passthrough"])
	require.NotContains(t, snapshot, "supports_custom_tools")
	require.Equal(t, "unknown", snapshot["reasoning_context_capability"])
	require.Equal(t, false, snapshot["strips_responses_reasoning_context"])
	require.NotContains(t, snapshot, "supports_reasoning_context")
}

func TestResponsesChannelCapabilitySnapshotKeepsObservationOutOfPublicSnapshot(t *testing.T) {
	observedAt := time.Date(2026, 6, 17, 10, 0, 0, 0, time.UTC).Unix()
	snapshot := ResponsesChannelCapabilitySnapshot(&relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: constant.ChannelTypeOpenAI,
		},
	}, dto.ChannelOtherSettings{
		ResponsesCapabilityRegistry: &dto.ResponsesChannelCapabilityRegistry{
			Observed: &dto.ResponsesCapabilityObservation{
				ObservedAt: observedAt,
				StatusCode: 413,
				ErrorCode:  string("upstream_request_too_large"),
				Reason:     "payload too large",
			},
		},
	})

	require.Equal(t, "observed_calls", snapshot["source"])
	require.NotContains(t, snapshot, "observed")
	require.NotContains(t, snapshot, "probe")
}

func TestGenerateTextOtherInfoPutsCapabilityObservationInAdminInfo(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest("POST", "/v1/responses", nil)

	observedAt := time.Date(2026, 6, 17, 10, 0, 0, 0, time.UTC).Unix()
	other := GenerateTextOtherInfo(ctx, &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: constant.ChannelTypeOpenAI,
			ChannelOtherSettings: dto.ChannelOtherSettings{
				ResponsesCapabilityRegistry: &dto.ResponsesChannelCapabilityRegistry{
					Observed: &dto.ResponsesCapabilityObservation{
						ObservedAt: observedAt,
						StatusCode: 413,
						ErrorCode:  string("upstream_request_too_large"),
						Reason:     "payload too large",
					},
				},
			},
		},
	}, 1, 1, 1, 0, 0, -1, -1)

	snapshot, ok := other["channel_capability_snapshot"].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, "observed_calls", snapshot["source"])
	require.NotContains(t, snapshot, "observed")
	adminInfo, ok := other["admin_info"].(map[string]interface{})
	require.True(t, ok)
	observed, ok := adminInfo["responses_channel_capability_observed"].(*dto.ResponsesCapabilityObservation)
	require.True(t, ok)
	require.Equal(t, 413, observed.StatusCode)
	require.Equal(t, observedAt, observed.ObservedAt)
}

func TestGenerateTextOtherInfoPutsObservedToolCapabilitiesInAdminInfo(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest("POST", "/v1/responses", nil)

	observedAt := time.Date(2026, 7, 16, 9, 3, 15, 0, time.UTC).Unix()
	other := GenerateTextOtherInfo(ctx, &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: constant.ChannelTypeOpenAI,
			ChannelOtherSettings: dto.ChannelOtherSettings{
				ResponsesCapabilityRegistry: &dto.ResponsesChannelCapabilityRegistry{
					ObservedTools: &dto.ResponsesToolCapabilityObservation{
						ObservedAt:     observedAt,
						CustomToolCall: true,
					},
				},
			},
		},
	}, 1, 1, 1, 0, 0, -1, -1)

	adminInfo, ok := other["admin_info"].(map[string]interface{})
	require.True(t, ok)
	observed, ok := adminInfo["responses_channel_tool_capability_observed"].(*dto.ResponsesToolCapabilityObservation)
	require.True(t, ok)
	require.Equal(t, observedAt, observed.ObservedAt)
	require.True(t, observed.CustomToolCall)
}

func TestResponsesChannelCapabilitySnapshotTreatsProxyProfileAsSyntheticOnly(t *testing.T) {
	snapshot := ResponsesChannelCapabilitySnapshot(&relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: constant.ChannelTypeOpenAI,
		},
	}, dto.ChannelOtherSettings{
		ResponsesCompactMode:     dto.ResponsesCompactModeAuto,
		ResponsesUpstreamProfile: dto.ResponsesUpstreamProfileGenericProxy,
	})

	require.Equal(t, "generic_proxy", snapshot["profile"])
	require.Equal(t, "auto", snapshot["compact_mode_setting"])
	require.Equal(t, "synthetic_summary", snapshot["compact_mode_effective"])
	require.Equal(t, true, snapshot["supports_responses"])
	require.Equal(t, false, snapshot["supports_responses_compact"])
	require.Equal(t, true, snapshot["supports_chat"])
	require.Equal(t, false, snapshot["supports_rest_previous_response_id"])
	require.Equal(t, false, snapshot["supports_compaction_item_passthrough"])
	require.Equal(t, false, snapshot["supports_namespace_tools"])
}

func TestResponsesChannelCapabilitySnapshotProfileMatrix(t *testing.T) {
	testCases := []struct {
		name                                  string
		profile                               dto.ResponsesUpstreamProfile
		wantCompactMode                       string
		wantSupportsResponsesCompact          bool
		wantSupportsRESTPreviousResponseID    bool
		wantSupportsCompactionItemPassthrough bool
		wantSupportsCustomTools               *bool
		wantSupportsNamespaceTools            bool
		wantStripsEncryptedReasoning          bool
		wantReasoningContextCapability        string
	}{
		{
			name:                                  "official newapi",
			profile:                               dto.ResponsesUpstreamProfileOfficialNewAPI,
			wantCompactMode:                       "native",
			wantSupportsResponsesCompact:          true,
			wantSupportsRESTPreviousResponseID:    true,
			wantSupportsCompactionItemPassthrough: true,
			wantSupportsCustomTools:               common.GetPointer(true),
			wantSupportsNamespaceTools:            true,
			wantStripsEncryptedReasoning:          false,
			wantReasoningContextCapability:        "supported",
		},
		{
			name:                                  "sub2api http",
			profile:                               dto.ResponsesUpstreamProfileSub2APIHTTP,
			wantCompactMode:                       "native",
			wantSupportsResponsesCompact:          false,
			wantSupportsRESTPreviousResponseID:    false,
			wantSupportsCompactionItemPassthrough: false,
			wantSupportsCustomTools:               common.GetPointer(false),
			wantSupportsNamespaceTools:            false,
			wantStripsEncryptedReasoning:          true,
			wantReasoningContextCapability:        "unsupported",
		},
		{
			name:                                  "sub2api websocket v2",
			profile:                               dto.ResponsesUpstreamProfileSub2APIWSV2,
			wantCompactMode:                       "native",
			wantSupportsResponsesCompact:          true,
			wantSupportsRESTPreviousResponseID:    true,
			wantSupportsCompactionItemPassthrough: true,
			wantSupportsCustomTools:               common.GetPointer(true),
			wantSupportsNamespaceTools:            true,
			wantStripsEncryptedReasoning:          false,
			wantReasoningContextCapability:        "supported",
		},
		{
			name:                                  "generic openai",
			profile:                               dto.ResponsesUpstreamProfileGenericOpenAI,
			wantCompactMode:                       "native",
			wantSupportsResponsesCompact:          true,
			wantSupportsRESTPreviousResponseID:    false,
			wantSupportsCompactionItemPassthrough: false,
			wantSupportsCustomTools:               common.GetPointer(true),
			wantSupportsNamespaceTools:            false,
			wantStripsEncryptedReasoning:          false,
			wantReasoningContextCapability:        "unknown",
		},
		{
			name:                                  "generic proxy",
			profile:                               dto.ResponsesUpstreamProfileGenericProxy,
			wantCompactMode:                       "synthetic_summary",
			wantSupportsResponsesCompact:          false,
			wantSupportsRESTPreviousResponseID:    false,
			wantSupportsCompactionItemPassthrough: false,
			wantSupportsCustomTools:               common.GetPointer(false),
			wantSupportsNamespaceTools:            false,
			wantStripsEncryptedReasoning:          true,
			wantReasoningContextCapability:        "unsupported",
		},
		{
			name:                                  "chat only proxy",
			profile:                               dto.ResponsesUpstreamProfileChatOnlyProxy,
			wantCompactMode:                       "synthetic_summary",
			wantSupportsResponsesCompact:          false,
			wantSupportsRESTPreviousResponseID:    false,
			wantSupportsCompactionItemPassthrough: false,
			wantSupportsCustomTools:               common.GetPointer(false),
			wantSupportsNamespaceTools:            false,
			wantStripsEncryptedReasoning:          true,
			wantReasoningContextCapability:        "unsupported",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			snapshot := ResponsesChannelCapabilitySnapshot(&relaycommon.RelayInfo{
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelType: constant.ChannelTypeOpenAI,
				},
			}, dto.ChannelOtherSettings{
				ResponsesCompactMode:     dto.ResponsesCompactModeAuto,
				ResponsesUpstreamProfile: tc.profile,
			})

			require.Equal(t, string(tc.profile), snapshot["profile"])
			require.Equal(t, tc.wantCompactMode, snapshot["compact_mode_effective"])
			require.Equal(t, true, snapshot["supports_responses"])
			require.Equal(t, tc.wantSupportsResponsesCompact, snapshot["supports_responses_compact"])
			require.Equal(t, tc.wantSupportsRESTPreviousResponseID, snapshot["supports_rest_previous_response_id"])
			require.Equal(t, tc.wantSupportsCompactionItemPassthrough, snapshot["supports_compaction_item_passthrough"])
			require.Equal(t, true, snapshot["supports_function_tools"])
			if tc.wantSupportsCustomTools == nil {
				require.NotContains(t, snapshot, "supports_custom_tools")
			} else {
				require.Equal(t, *tc.wantSupportsCustomTools, snapshot["supports_custom_tools"])
			}
			require.Equal(t, tc.wantSupportsNamespaceTools, snapshot["supports_namespace_tools"])
			require.Equal(t, tc.wantStripsEncryptedReasoning, snapshot["strips_responses_encrypted_reasoning"])
			require.Equal(t, tc.wantReasoningContextCapability, snapshot["reasoning_context_capability"])
			require.Equal(t, tc.wantReasoningContextCapability == "unsupported", snapshot["strips_responses_reasoning_context"])
			if tc.wantReasoningContextCapability == "unknown" {
				require.NotContains(t, snapshot, "supports_reasoning_context")
			} else {
				require.Equal(t, tc.wantReasoningContextCapability == "supported", snapshot["supports_reasoning_context"])
			}
		})
	}
}

func TestGenerateTextOtherInfoMarksCodexLocalCompactionFromHeader(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	ctx.Request.Header.Set("x-codex-turn-metadata", `{
		"request_kind":"compaction",
		"compaction":{
			"trigger":"auto",
			"reason":"context_limit",
			"implementation":"responses",
			"phase":"background",
			"strategy":"local"
		}
	}`)

	other := GenerateTextOtherInfo(ctx, &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{},
	}, 1, 1, 1, 0, 0, -1, -1)

	require.Equal(t, "codex", other["responses_compact_client"])
	require.Equal(t, "responses", other["responses_compact_client_implementation"])
	require.Equal(t, "codex_local", other["responses_compact_mode"])
	require.Equal(t, "/v1/responses", other["responses_compact_upstream_path"])
	require.Equal(t, "auto", other["responses_compact_trigger"])
	require.Equal(t, "context_limit", other["responses_compact_reason"])
	require.Equal(t, "background", other["responses_compact_phase"])
	require.Equal(t, "local", other["responses_compact_strategy"])
}

func TestGenerateTextOtherInfoMarksCodexLocalCompaction413Recovery(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	ctx.Request.Header.Set("x-codex-turn-metadata", `{"request_kind":"compaction","compaction":{"implementation":"responses"}}`)
	common.SetContextKey(ctx, constant.ContextKeyResponsesCodexLocalCompaction413Recovery, true)
	common.SetContextKey(ctx, constant.ContextKeyResponsesCodexLocalCompaction413RecoveryFailed, true)
	common.SetContextKey(ctx, constant.ContextKeyResponsesCodexLocalCompactionBodyReductionSource, "upstream_413")
	common.SetContextKey(ctx, constant.ContextKeyResponsesCodexLocalCompactionOriginalBodyBytes, int64(34603607))
	common.SetContextKey(ctx, constant.ContextKeyResponsesCodexLocalCompactionReducedBodyBytes, int64(1292))

	other := GenerateTextOtherInfo(ctx, &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{},
	}, 1, 1, 1, 0, 0, -1, -1)

	require.Equal(t, true, other["responses_codex_local_compaction_413_recovery"])
	require.Equal(t, true, other["responses_codex_local_compaction_413_recovery_failed"])
	require.Equal(t, "upstream_413", other["responses_codex_local_compaction_body_reduction_source"])
	require.Equal(t, int64(34603607), other["responses_codex_local_compaction_original_body_bytes"])
	require.Equal(t, int64(1292), other["responses_codex_local_compaction_reduced_body_bytes"])
}

func TestGenerateTextOtherInfoMarksCodexLocalCompactionPreemptiveBodyReduction(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	ctx.Request.Header.Set("x-codex-turn-metadata", `{"request_kind":"compaction","compaction":{"implementation":"responses"}}`)
	common.SetContextKey(ctx, constant.ContextKeyResponsesCodexLocalCompactionBodyReductionSource, "preemptive_size")

	other := GenerateTextOtherInfo(ctx, &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{},
	}, 1, 1, 1, 0, 0, -1, -1)

	require.Equal(t, "preemptive_size", other["responses_codex_local_compaction_body_reduction_source"])
	require.NotContains(t, other, "responses_codex_local_compaction_413_recovery")
}

func TestGenerateTextOtherInfoIncludesSanitizedCodexGatewayActions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	ctx.Request.Header.Set("x-codex-turn-metadata", `{"request_kind":"compaction","compaction":{"implementation":"responses"}}`)
	common.SetContextKey(ctx, constant.ContextKeyResponsesCodexLocalCompactionIngressReduced, true)
	common.SetContextKey(ctx, constant.ContextKeyResponsesCodexLocalCompactionBodyReductionSource, "ingress_preemptive_size")
	common.SetContextKey(ctx, constant.ContextKeyResponsesCodexLocalCompactionIngressOriginalBodyBytes, int64(34603607))
	common.SetContextKey(ctx, constant.ContextKeyResponsesCodexLocalCompactionIngressReducedBodyBytes, int64(1292))
	common.SetContextKey(ctx, constant.ContextKeyResponsesCodexLocalCompactionIngressInputItems, 4)
	common.SetContextKey(ctx, constant.ContextKeyResponsesInputItemIDNormalizationRemovedCount, 2)

	other := GenerateTextOtherInfo(ctx, &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{},
	}, 1, 1, 1, 0, 0, -1, -1)

	require.Equal(t, true, other["responses_codex_local_compaction_ingress_reduced"])
	require.Equal(t, "ingress_preemptive_size", other["responses_codex_local_compaction_body_reduction_source"])
	require.Equal(t, int64(34603607), other["responses_codex_local_compaction_ingress_original_body_bytes"])
	require.Equal(t, int64(1292), other["responses_codex_local_compaction_ingress_reduced_body_bytes"])
	require.Equal(t, 4, other["responses_codex_local_compaction_ingress_input_items"])
	require.Equal(t, 2, other["responses_input_item_id_normalization_removed_count"])
}

func TestIsCodexLocalResponsesCompactionAcceptsCaseInsensitiveMetadata(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	ctx.Request.Header.Set("x-codex-turn-metadata", `{"request_kind":"COMPACTION","compaction":{"implementation":"RESPONSES"}}`)

	require.True(t, IsCodexLocalResponsesCompaction(ctx))
}

func TestGenerateTextOtherInfoMarksCodexRemoteV2CompactionFromHeader(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	ctx.Request.Header.Set("x-codex-turn-metadata", `{
		"request_kind":"compaction",
		"compaction":{
			"trigger":"manual",
			"implementation":"responses_compaction_v2"
		}
	}`)

	other := GenerateTextOtherInfo(ctx, &relaycommon.RelayInfo{
		Request: &dto.OpenAIResponsesRequest{
			Model: "gpt-5.5",
			Input: common.RawMessage(`[
				{"type":"message","role":"user","content":[{"type":"input_text","text":"compact"}]},
				{"type":"compaction_trigger"}
			]`),
		},
		ChannelMeta: &relaycommon.ChannelMeta{},
	}, 1, 1, 1, 0, 0, -1, -1)

	require.Equal(t, "codex", other["responses_compact_client"])
	require.Equal(t, "responses_compaction_v2", other["responses_compact_client_implementation"])
	require.Equal(t, "remote_v2", other["responses_compact_mode"])
	require.Equal(t, "/v1/responses", other["responses_compact_upstream_path"])
	require.Equal(t, "manual", other["responses_compact_trigger"])
}

func TestGenerateTextOtherInfoMarksRemoteV2SyntheticFallback(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	common.SetContextKey(ctx, constant.ContextKeyResponsesRemoteCompactSyntheticFallback, true)
	common.SetContextKey(ctx, constant.ContextKeyResponsesRemoteCompactFirstDataTimeout, true)
	common.SetContextKey(ctx, constant.ContextKeyResponsesCompactRouteDecision, "remote_v2_synthetic_recovery")

	other := GenerateTextOtherInfo(ctx, &relaycommon.RelayInfo{
		Request: &dto.OpenAIResponsesRequest{
			Model: "gpt-5.6-sol",
			Input: common.RawMessage(`[
				{"type":"message","role":"user","content":[{"type":"input_text","text":"compact"}]},
				{"type":"compaction_trigger"}
			]`),
		},
		ChannelMeta: &relaycommon.ChannelMeta{},
	}, 1, 1, 1, 0, 0, -1, -1)

	require.Equal(t, true, other["responses_remote_compact_synthetic_fallback"])
	require.Equal(t, true, other["responses_remote_compact_first_data_timeout"])
	require.Equal(t, "remote_v2_synthetic_recovery", other["responses_compact_route_decision"])
	require.Equal(t, "remote_v2", other["responses_compact_mode"])
}

func TestGenerateTextOtherInfoMarksRemoteV2CompactionFromTriggerWithoutHeader(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest("POST", "/v1/responses", nil)

	other := GenerateTextOtherInfo(ctx, &relaycommon.RelayInfo{
		Request: &dto.OpenAIResponsesRequest{
			Model: "gpt-5.5",
			Input: common.RawMessage(`[
				{"type":"message","role":"user","content":[{"type":"input_text","text":"compact"}]},
				{"type":"compaction_trigger"}
			]`),
		},
		ChannelMeta: &relaycommon.ChannelMeta{},
	}, 1, 1, 1, 0, 0, -1, -1)

	require.Equal(t, "remote_v2", other["responses_compact_mode"])
	require.Equal(t, "/v1/responses", other["responses_compact_upstream_path"])
}
