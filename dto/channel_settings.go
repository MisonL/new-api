package dto

import (
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/constant"
)

type ChannelSettings struct {
	ForceFormat            bool   `json:"force_format,omitempty"`
	ThinkingToContent      bool   `json:"thinking_to_content,omitempty"`
	Proxy                  string `json:"proxy"`
	PassThroughBodyEnabled bool   `json:"pass_through_body_enabled,omitempty"`
	// RepairToolHistory drops tool references an upstream cannot accept
	// (tool_calls without an adjacent tool reply, and replies without a call).
	// Defaults to false; stored on the singular channel setting column.
	RepairToolHistory    bool   `json:"repair_tool_history,omitempty"`
	SystemPrompt         string `json:"system_prompt,omitempty"`
	SystemPromptOverride bool   `json:"system_prompt_override,omitempty"`
}

type VertexKeyType string

const (
	VertexKeyTypeJSON   VertexKeyType = "json"
	VertexKeyTypeAPIKey VertexKeyType = "api_key"
)

type AwsKeyType string

const (
	AwsKeyTypeAKSK   AwsKeyType = "ak_sk" // 默认
	AwsKeyTypeApiKey AwsKeyType = "api_key"
)

type ResponsesCompactMode string

const (
	// Auto mode tries native compact first and temporarily falls back to synthetic summaries after native compatibility failures.
	// Legacy convert mode keeps its compatible /v1/responses behavior via synthetic summaries.
	ResponsesCompactModeAuto      ResponsesCompactMode = "auto"
	ResponsesCompactModeNative    ResponsesCompactMode = "native"
	ResponsesCompactModeSynthetic ResponsesCompactMode = "synthetic_summary"
	ResponsesCompactModeDisabled  ResponsesCompactMode = "disabled"
)

type ResponsesUpstreamProfile string

const (
	ResponsesUpstreamProfileOfficialOpenAI    ResponsesUpstreamProfile = "official_openai"
	ResponsesUpstreamProfileOfficialNewAPI    ResponsesUpstreamProfile = "official_newapi"
	ResponsesUpstreamProfileSameClusterNewAPI ResponsesUpstreamProfile = "same_cluster_newapi"
	ResponsesUpstreamProfileTrustedNewAPI     ResponsesUpstreamProfile = "trusted_newapi"
	ResponsesUpstreamProfileSub2APIHTTP       ResponsesUpstreamProfile = "sub2api_http"
	ResponsesUpstreamProfileSub2APIWSV2       ResponsesUpstreamProfile = "sub2api_wsv2"
	ResponsesUpstreamProfileGenericOpenAI     ResponsesUpstreamProfile = "generic_openai"
	ResponsesUpstreamProfileGenericProxy      ResponsesUpstreamProfile = "generic_proxy"
	ResponsesUpstreamProfileChatOnlyProxy     ResponsesUpstreamProfile = "chat_only_proxy"
)

type ResponsesReasoningContextCapability string

const (
	ResponsesReasoningContextCapabilityUnknown     ResponsesReasoningContextCapability = "unknown"
	ResponsesReasoningContextCapabilitySupported   ResponsesReasoningContextCapability = "supported"
	ResponsesReasoningContextCapabilityUnsupported ResponsesReasoningContextCapability = "unsupported"
)

type ResponsesEncryptedReasoningReplayCapability string

const (
	ResponsesEncryptedReasoningReplayCapabilityUnknown     ResponsesEncryptedReasoningReplayCapability = "unknown"
	ResponsesEncryptedReasoningReplayCapabilitySupported   ResponsesEncryptedReasoningReplayCapability = "supported"
	ResponsesEncryptedReasoningReplayCapabilityUnsupported ResponsesEncryptedReasoningReplayCapability = "unsupported"
)

const DefaultResponsesCompactSyntheticFallbackModel = "gpt-5.4"

type ResponsesCapabilityObservation struct {
	ObservedAt int64  `json:"observed_at,omitempty"`
	StatusCode int    `json:"status_code,omitempty"`
	ErrorCode  string `json:"error_code,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

type ResponsesToolCapabilityState string

const (
	ResponsesToolCapabilityUnknown     ResponsesToolCapabilityState = "unknown"
	ResponsesToolCapabilitySupported   ResponsesToolCapabilityState = "supported"
	ResponsesToolCapabilityUnsupported ResponsesToolCapabilityState = "unsupported"
)

const (
	ResponsesToolCapabilityObservationSourceNative  = "native"
	ResponsesToolCapabilityObservationSourceBridged = "bridged"
	ResponsesToolCapabilityObservationTTLSeconds    = int64(24 * 60 * 60)
)

type ResponsesToolCapabilityObservation struct {
	ObservedAt        int64  `json:"observed_at,omitempty"`
	ExpiresAt         int64  `json:"expires_at,omitempty"`
	Source            string `json:"source,omitempty"`
	Model             string `json:"model,omitempty"`
	Profile           string `json:"profile,omitempty"`
	Transport         string `json:"transport,omitempty"`
	CustomToolCall    bool   `json:"custom_tool_call,omitempty"`
	NamespaceToolCall bool   `json:"namespace_tool_call,omitempty"`
	ToolSearchCall    bool   `json:"tool_search_call,omitempty"`
}

// ResponsesRoutingChannelSkip records a channel rejected before an upstream
// request because it cannot safely handle the Responses request shape.
type ResponsesRoutingChannelSkip struct {
	ChannelID int    `json:"channel_id"`
	Reason    string `json:"reason"`
}

func (o ResponsesToolCapabilityObservation) HasEvidence() bool {
	return o.CustomToolCall || o.NamespaceToolCall || o.ToolSearchCall
}

func (o ResponsesToolCapabilityObservation) IsNative() bool {
	return strings.TrimSpace(o.Source) == "" || strings.EqualFold(strings.TrimSpace(o.Source), ResponsesToolCapabilityObservationSourceNative)
}

func (o ResponsesToolCapabilityObservation) IsFresh(now time.Time) bool {
	// Unit tests and legacy records may use synthetic Unix timestamps. They do
	// not carry a meaningful wall-clock expiry and remain valid until replaced
	// by a real observation.
	if o.ObservedAt > 0 && o.ObservedAt < 1_000_000_000 {
		return true
	}
	if o.ExpiresAt <= 0 {
		return true
	}
	return now.UTC().Unix() < o.ExpiresAt
}

// ResponsesEncryptedReplayObservation records routing-relevant evidence about
// whether a channel's upstream chain accepts opaque encrypted reasoning replay.
// A single failure can be caused by a revoked credential or a model mapping
// quirk on a multi-key channel, so a rejected conclusion needs several
// independent failures before it participates in routing. The failures must
// also come from different callers: a rejected conclusion excludes the channel
// for every user, so one authenticated caller sending tampered encrypted items
// must not be able to flip it alone.
type ResponsesEncryptedReplayObservation struct {
	Status        string `json:"status,omitempty"` // accepted | rejected
	Source        string `json:"source,omitempty"` // observed_calls | probe
	ObservedAt    int64  `json:"observed_at,omitempty"`
	ExpiresAt     int64  `json:"expires_at,omitempty"`
	EvidenceCount int    `json:"evidence_count,omitempty"`
	// EvidenceUsers lists the distinct API users whose requests produced the
	// rejection evidence, in first-seen order. The list is bounded because
	// routing only needs to tell one caller from several.
	EvidenceUsers []int  `json:"evidence_users,omitempty"`
	Model         string `json:"model,omitempty"`
	Reason        string `json:"reason,omitempty"`
}

const (
	ResponsesEncryptedReplayObservationStatusAccepted     = "accepted"
	ResponsesEncryptedReplayObservationStatusRejected     = "rejected"
	ResponsesEncryptedReplayObservationSourceObservedCall = "observed_calls"

	// ResponsesEncryptedReplayRejectedTTLSeconds bounds how long a rejected
	// conclusion may influence routing. Opaque replay requests never retry
	// across channels, so a stale rejection silently removes capacity; the
	// conclusion has to expire even without fresh evidence.
	ResponsesEncryptedReplayRejectedTTLSeconds int64 = 24 * 60 * 60

	// ResponsesEncryptedReplayRejectedEvidenceThreshold is the number of
	// independent rejection events required before the observation affects the
	// resolved capability.
	ResponsesEncryptedReplayRejectedEvidenceThreshold = 2

	// ResponsesEncryptedReplayRejectedDistinctUserThreshold is the number of
	// distinct API users the rejection evidence must come from before the
	// observation affects the resolved capability. Single-caller deployments
	// keep seeing the injected evidence in the admin capability panel and can
	// still flip the manual override.
	ResponsesEncryptedReplayRejectedDistinctUserThreshold = 2

	// ResponsesEncryptedReplayObservationEvidenceUserCap bounds the stored
	// caller list.
	ResponsesEncryptedReplayObservationEvidenceUserCap = 8

	// ResponsesEncryptedReplayAcceptedRefreshSeconds throttles accepted
	// observation writes. Accepted evidence is diagnostic only and never
	// changes routing, so coarse refresh granularity is enough.
	ResponsesEncryptedReplayAcceptedRefreshSeconds int64 = 60 * 60
)

// IsFresh reports whether the observation may still influence routing.
func (o *ResponsesEncryptedReplayObservation) IsFresh(now time.Time) bool {
	if o == nil {
		return false
	}
	// Unit tests and legacy records may use synthetic Unix timestamps. They do
	// not carry a meaningful wall-clock expiry and remain valid until replaced
	// by a real observation.
	if o.ObservedAt > 0 && o.ObservedAt < 1_000_000_000 {
		return true
	}
	if o.ExpiresAt <= 0 {
		return false
	}
	return now.UTC().Unix() < o.ExpiresAt
}

// EvidenceUserCount returns the number of distinct callers in the evidence
// list. Stored lists are deduplicated on write; the count dedupes defensively
// so hand-edited or legacy JSON cannot satisfy the distinct-caller gate with
// repeated ids.
func (o *ResponsesEncryptedReplayObservation) EvidenceUserCount() int {
	if o == nil || len(o.EvidenceUsers) == 0 {
		return 0
	}
	seen := make(map[int]struct{}, len(o.EvidenceUsers))
	for _, userID := range o.EvidenceUsers {
		if userID > 0 {
			seen[userID] = struct{}{}
		}
	}
	return len(seen)
}

// MergeEvidenceUser appends userID to the evidence caller list unless it is
// already present or the list is full.
func (o *ResponsesEncryptedReplayObservation) MergeEvidenceUser(userID int) {
	if o == nil || userID <= 0 {
		return
	}
	for _, existing := range o.EvidenceUsers {
		if existing == userID {
			return
		}
	}
	if len(o.EvidenceUsers) >= ResponsesEncryptedReplayObservationEvidenceUserCap {
		return
	}
	o.EvidenceUsers = append(o.EvidenceUsers, userID)
}

// Rejects reports whether the observation holds enough rejection evidence from
// enough distinct callers to count as an explicit routing rejection.
func (o *ResponsesEncryptedReplayObservation) Rejects() bool {
	return o != nil &&
		o.Status == ResponsesEncryptedReplayObservationStatusRejected &&
		o.EvidenceCount >= ResponsesEncryptedReplayRejectedEvidenceThreshold &&
		o.EvidenceUserCount() >= ResponsesEncryptedReplayRejectedDistinctUserThreshold
}

type ResponsesChannelCapabilityRegistry struct {
	Source                            string                               `json:"source,omitempty"`
	Observed                          *ResponsesCapabilityObservation      `json:"observed,omitempty"`
	Probe                             *ResponsesCapabilityObservation      `json:"probe,omitempty"`
	ObservedTools                     *ResponsesToolCapabilityObservation  `json:"observed_tools,omitempty"`
	SupportsResponses                 *bool                                `json:"supports_responses,omitempty"`
	SupportsResponsesCompact          *bool                                `json:"supports_responses_compact,omitempty"`
	SupportsChat                      *bool                                `json:"supports_chat,omitempty"`
	SupportsRestPreviousResponseID    *bool                                `json:"supports_rest_previous_response_id,omitempty"`
	SupportsCompactionItemPassthrough *bool                                `json:"supports_compaction_item_passthrough,omitempty"`
	SupportsFunctionTools             *bool                                `json:"supports_function_tools,omitempty"`
	SupportsCustomTools               *bool                                `json:"supports_custom_tools,omitempty"`
	SupportsNamespaceTools            *bool                                `json:"supports_namespace_tools,omitempty"`
	SupportsToolSearch                *bool                                `json:"supports_tool_search,omitempty"`
	SupportsNamespaceToolsSource      string                               `json:"supports_namespace_tools_source,omitempty"`
	SupportsToolSearchSource          string                               `json:"supports_tool_search_source,omitempty"`
	SupportsReasoningContext          *bool                                `json:"supports_reasoning_context,omitempty"`
	SupportsEncryptedReasoningReplay  *bool                                `json:"supports_encrypted_reasoning_replay,omitempty"`
	EncryptedReplay                   *ResponsesEncryptedReplayObservation `json:"encrypted_replay,omitempty"`
	SupportsStreamOptionsIncludeUsage *bool                                `json:"supports_stream_options_include_usage,omitempty"`
}

type ResponsesChannelCapabilitySnapshot struct {
	Source                             string
	Profile                            ResponsesUpstreamProfile
	CompactModeSetting                 ResponsesCompactMode
	CompactModeEffective               ResponsesCompactMode
	SupportsResponses                  bool
	SupportsResponsesCompact           bool
	SupportsChat                       bool
	SupportsRestPreviousResponseID     bool
	SupportsCompactionItemPassthrough  bool
	SupportsFunctionTools              *bool
	SupportsCustomTools                *bool
	SupportsNamespaceTools             bool
	SupportsToolSearch                 bool
	NamespaceToolsCapability           ResponsesToolCapabilityState
	ToolSearchCapability               ResponsesToolCapabilityState
	ReasoningContextCapability         ResponsesReasoningContextCapability
	SupportsReasoningContext           *bool
	EncryptedReasoningReplayCapability ResponsesEncryptedReasoningReplayCapability
	EncryptedReasoningReplaySource     string
	SupportsEncryptedReasoningReplay   *bool
	EncryptedReplayObservation         *ResponsesEncryptedReplayObservation
	SupportsStreamOptionsIncludeUsage  *bool
	StripsResponsesEncryptedReasoning  bool
	StripsResponsesReasoningContext    bool
	Observed                           *ResponsesCapabilityObservation
	Probe                              *ResponsesCapabilityObservation
	ObservedTools                      *ResponsesToolCapabilityObservation
}

const (
	DefaultResponsesCompactAutoFallbackRetryIntervalHours   = 3
	MinResponsesCompactAutoFallbackRetryIntervalHours       = 1
	MaxResponsesCompactAutoFallbackRetryIntervalHours       = 168
	DefaultResponsesRemoteCompactionFirstDataTimeoutSeconds = 0
	MinResponsesRemoteCompactionFirstDataTimeoutSeconds     = 1
	MaxResponsesRemoteCompactionFirstDataTimeoutSeconds     = 300
)

type ChannelOtherSettings struct {
	AzureResponsesVersion                                string                              `json:"azure_responses_version,omitempty"`
	RequestBodyLimit                                     *ChannelRequestBodyLimit            `json:"request_body_limit,omitempty"`
	ResponsesCompactMode                                 ResponsesCompactMode                `json:"responses_compact_mode,omitempty"`
	ResponsesCompactAutoFallbackDate                     int                                 `json:"responses_compact_auto_fallback_date,omitempty"`
	ResponsesCompactAutoFallbackAt                       int64                               `json:"responses_compact_auto_fallback_at,omitempty"`
	ResponsesCompactAutoFallbackReason                   string                              `json:"responses_compact_auto_fallback_reason,omitempty"`
	ResponsesCompactAutoFallbackRetryIntervalHours       int                                 `json:"responses_compact_auto_fallback_retry_interval_hours,omitempty"`
	ResponsesCompactContextFallback                      *bool                               `json:"responses_compact_context_fallback,omitempty"`
	ResponsesCompactSummaryModelFallback                 *bool                               `json:"responses_compact_summary_model_fallback,omitempty"`
	ResponsesCompactSummaryFallbackModels                []string                            `json:"responses_compact_summary_fallback_models,omitempty"`
	ResponsesRemoteCompactionFirstDataTimeoutSeconds     int                                 `json:"responses_remote_compaction_first_data_timeout_seconds,omitempty"`
	PreferForResponsesCompactionWhenNamespaceUnsupported *bool                               `json:"prefer_for_responses_compaction_when_namespace_unsupported,omitempty"`
	ResponsesUpstreamProfile                             ResponsesUpstreamProfile            `json:"responses_upstream_profile,omitempty"`
	ResponsesCapabilityRegistry                          *ResponsesChannelCapabilityRegistry `json:"responses_capability_registry,omitempty"`
	VertexKeyType                                        VertexKeyType                       `json:"vertex_key_type,omitempty"` // "json" or "api_key"
	OpenRouterEnterprise                                 *bool                               `json:"openrouter_enterprise,omitempty"`
	ClaudeBetaQuery                                      bool                                `json:"claude_beta_query,omitempty"`         // Claude 渠道是否强制追加 ?beta=true
	AllowServiceTier                                     bool                                `json:"allow_service_tier,omitempty"`        // 是否允许 service_tier 透传（默认过滤以避免额外计费）
	AllowInferenceGeo                                    bool                                `json:"allow_inference_geo,omitempty"`       // 是否允许 inference_geo 透传（仅 Claude，默认过滤以满足数据驻留合规
	AllowSpeed                                           bool                                `json:"allow_speed,omitempty"`               // 是否允许 speed 透传（仅 Claude，默认过滤以避免意外切换推理速度模式）
	AllowSafetyIdentifier                                bool                                `json:"allow_safety_identifier,omitempty"`   // 是否允许 safety_identifier 透传（默认过滤以保护用户隐私）
	DisableStore                                         bool                                `json:"disable_store,omitempty"`             // 是否禁用 store 透传（默认允许透传，禁用后可能导致 Codex 无法使用）
	AllowIncludeObfuscation                              bool                                `json:"allow_include_obfuscation,omitempty"` // 是否允许 stream_options.include_obfuscation 透传（默认过滤以避免关闭流混淆保护）
	StripCodexEncryptedContext                           bool                                `json:"strip_codex_encrypted_context,omitempty"`
	AllowMissingCodexDynamicRequestHeaders               *bool                               `json:"allow_missing_codex_dynamic_request_headers,omitempty"` // 是否允许该渠道在缺少 Codex 动态请求头时仍被选中（默认不允许）
	RequireCodexDynamicHeaderIdentity                    *bool                               `json:"require_codex_dynamic_header_identity,omitempty"`       // 是否要求请求必须携带 x-codex-* 身份头（默认不要求，允许任意 agent 接入）
	CodexFoldedSSEEnabled                                bool                                `json:"codex_folded_sse_enabled,omitempty"`                    // 是否启用 Codex SSE 截断续写折叠（默认关闭）
	AwsKeyType                                           AwsKeyType                          `json:"aws_key_type,omitempty"`
	HeaderPolicyMode                                     HeaderPolicyMode                    `json:"header_policy_mode,omitempty"`
	AuxiliaryRequestHeaderPolicyEnabled                  *bool                               `json:"auxiliary_request_header_policy_enabled,omitempty"`
	OverrideHeaderUserAgent                              bool                                `json:"override_header_user_agent,omitempty"`
	UserAgentStrategy                                    *UserAgentStrategy                  `json:"ua_strategy,omitempty"`
	UpstreamModelUpdateCheckEnabled                      bool                                `json:"upstream_model_update_check_enabled,omitempty"`        // 是否检测上游模型更新
	UpstreamModelUpdateAutoSyncEnabled                   bool                                `json:"upstream_model_update_auto_sync_enabled,omitempty"`    // 是否自动同步上游模型更新
	UpstreamModelUpdateLastCheckTime                     int64                               `json:"upstream_model_update_last_check_time,omitempty"`      // 上次检测时间
	UpstreamModelUpdateLastDetectedModels                []string                            `json:"upstream_model_update_last_detected_models,omitempty"` // 上次检测到的可加入模型
	UpstreamModelUpdateLastRemovedModels                 []string                            `json:"upstream_model_update_last_removed_models,omitempty"`  // 上次检测到的可删除模型
	UpstreamModelUpdateIgnoredModels                     []string                            `json:"upstream_model_update_ignored_models,omitempty"`       // 手动忽略的模型
	HeaderProfileStrategy                                *HeaderProfileStrategy              `json:"header_profile_strategy,omitempty"`
	// MaxPromptTokens bounds the estimated prompt size this channel may serve.
	// Requests whose estimate exceeds the limit skip the channel during routing
	// without spending the retry budget, so a channel that under-counts or
	// rejects long contexts cannot fail the request. Zero disables the guard.
	// The guard relies on the global CountToken switch (default on): when token
	// counting is disabled, or the relay mode produces no estimate, the estimate
	// is zero and the guard never rejects. Only the realtime format produces no
	// estimate. Audio transcription and translation do produce one, sized from
	// the clip length at about 1000 tokens per minute (service/token_counter.go),
	// so a small limit here also skips long recordings — that is the guard
	// working, not a hole in it. Values above MaxPromptTokensGuardCeiling are
	// rejected on save.
	MaxPromptTokens int `json:"max_prompt_tokens,omitempty"`
	// ClaudeUsageCacheScope declares which Anthropic cache token groups an
	// upstream already folds into usage.input_tokens while still reporting
	// them separately, violating the spec definition that input_tokens
	// excludes both. Claude response handlers deduct exactly the declared
	// groups before client usage conversion, billing and logging, so the
	// cached portion is not counted twice. Empty (default) keeps
	// spec-abiding upstreams byte-identical; declaring a group the upstream
	// did not fold would undercount genuinely new input, so set it only
	// after observing the double-reported shape. Channel save rejects
	// unknown values; a stale row with one disables the dedupe and is
	// reported per request instead of silently guessing a scope.
	ClaudeUsageCacheScope string `json:"claude_usage_cache_scope,omitempty"`
}

// ClaudeUsageCacheScopeKey is the settings JSON key for
// ChannelOtherSettings.ClaudeUsageCacheScope, shared by the channel API,
// documentation and the frontend form.
const ClaudeUsageCacheScopeKey = "claude_usage_cache_scope"

const (
	// ClaudeUsageCacheScopeCacheRead: input_tokens already includes
	// cache_read_input_tokens only.
	ClaudeUsageCacheScopeCacheRead = "cache_read"
	// ClaudeUsageCacheScopeCacheReadAndCreation: input_tokens already
	// includes both cache_read_input_tokens and
	// cache_creation_input_tokens.
	ClaudeUsageCacheScopeCacheReadAndCreation = "cache_read_and_creation"
)

// NormalizeClaudeUsageCacheScope trims, lower-cases and underscore-normalizes
// a stored scope. Empty means the dedupe is off. Anything outside the two
// declared scopes is an error: a boolean or a free-text value cannot say
// which cache group the upstream folded, and guessing would change billed
// tokens.
func NormalizeClaudeUsageCacheScope(raw string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(raw))
	normalized = strings.ReplaceAll(normalized, "-", "_")
	switch normalized {
	case "":
		return "", nil
	case ClaudeUsageCacheScopeCacheRead, ClaudeUsageCacheScopeCacheReadAndCreation:
		return normalized, nil
	default:
		return "", fmt.Errorf("%s 取值 %q 无效，只支持 %q 或 %q（留空表示不判重）",
			ClaudeUsageCacheScopeKey, raw, ClaudeUsageCacheScopeCacheRead, ClaudeUsageCacheScopeCacheReadAndCreation)
	}
}

// GetClaudeUsageCacheScope returns the effective scope, or empty when unset or
// unrecognized. Use ClaudeUsageCacheScopeUnknown to report a bad stored value.
func (s *ChannelOtherSettings) GetClaudeUsageCacheScope() string {
	if s == nil {
		return ""
	}
	scope, err := NormalizeClaudeUsageCacheScope(s.ClaudeUsageCacheScope)
	if err != nil {
		return ""
	}
	return scope
}

// ClaudeUsageCacheScopeUnknown reports a non-empty stored scope that is not one
// of the declared values, so callers can log it instead of treating the channel
// as "dedupe off" by accident.
func (s *ChannelOtherSettings) ClaudeUsageCacheScopeUnknown() bool {
	if s == nil {
		return false
	}
	_, err := NormalizeClaudeUsageCacheScope(s.ClaudeUsageCacheScope)
	return err != nil && strings.TrimSpace(s.ClaudeUsageCacheScope) != ""
}

// ClaudeUsageDedupeCacheRead reports that the upstream folds
// cache_read_input_tokens into input_tokens.
func (s *ChannelOtherSettings) ClaudeUsageDedupeCacheRead() bool {
	return s.GetClaudeUsageCacheScope() == ClaudeUsageCacheScopeCacheRead ||
		s.GetClaudeUsageCacheScope() == ClaudeUsageCacheScopeCacheReadAndCreation
}

// ClaudeUsageDedupeCacheCreation reports that the upstream folds
// cache_creation_input_tokens into input_tokens.
func (s *ChannelOtherSettings) ClaudeUsageDedupeCacheCreation() bool {
	return s.GetClaudeUsageCacheScope() == ClaudeUsageCacheScopeCacheReadAndCreation
}

// MaxPromptTokensGuardCeiling bounds the configurable value of MaxPromptTokens.
// The largest published context windows are around 1M-2M tokens, so ten times
// that already covers every model an operator can route to while still
// rejecting the exponent-length typos (1e9, 1e12) that would leave the guard
// permanently disarmed while the form shows a limit as configured.
const MaxPromptTokensGuardCeiling = 10_000_000

// GetMaxPromptTokens returns the channel's prompt-token cap, or zero when the
// guard is disabled.
func (s *ChannelOtherSettings) GetMaxPromptTokens() int {
	if s == nil || s.MaxPromptTokens <= 0 {
		return 0
	}
	return s.MaxPromptTokens
}

type ChannelRequestBodyLimit struct {
	MaxBytes   int64  `json:"max_bytes,omitempty"`
	ObservedAt int64  `json:"observed_at,omitempty"`
	Source     string `json:"source,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

func (s *ChannelOtherSettings) EffectiveRequestBodyLimit(now time.Time, ttlHours int) *ChannelRequestBodyLimit {
	if s == nil || s.RequestBodyLimit == nil || s.RequestBodyLimit.MaxBytes <= 0 {
		return nil
	}
	limit := *s.RequestBodyLimit
	if ttlHours > 0 && limit.ObservedAt > 0 {
		expireAt := time.Unix(limit.ObservedAt, 0).Add(time.Duration(ttlHours) * time.Hour)
		if now.After(expireAt) {
			return nil
		}
	}
	return &limit
}

// ShouldSkipForRequestBodySize returns true when the request body reaches an
// observed failing size for this channel.
func (s *ChannelOtherSettings) ShouldSkipForRequestBodySize(requestBodySize int64, now time.Time, ttlHours int) bool {
	limit := s.EffectiveRequestBodyLimit(now, ttlHours)
	return limit != nil && requestBodySize >= limit.MaxBytes
}

func (s *ChannelOtherSettings) ResponsesRemoteCompactionFirstDataTimeout() time.Duration {
	if s == nil {
		return 0
	}
	seconds := s.ResponsesRemoteCompactionFirstDataTimeoutSeconds
	if seconds < MinResponsesRemoteCompactionFirstDataTimeoutSeconds ||
		seconds > MaxResponsesRemoteCompactionFirstDataTimeoutSeconds {
		return 0
	}
	return time.Duration(seconds) * time.Second
}

// PreferForResponsesCompactionWhenNamespaceUnsupportedOrDefault returns the
// channel preference for compact requests when namespace tools are unsupported.
// A nil value keeps legacy channel settings enabled by default.
func (s *ChannelOtherSettings) PreferForResponsesCompactionWhenNamespaceUnsupportedOrDefault() bool {
	if s == nil || s.PreferForResponsesCompactionWhenNamespaceUnsupported == nil {
		return true
	}
	return *s.PreferForResponsesCompactionWhenNamespaceUnsupported
}

func (s *ChannelOtherSettings) IsOpenRouterEnterprise() bool {
	if s == nil || s.OpenRouterEnterprise == nil {
		return false
	}
	return *s.OpenRouterEnterprise
}

func (s *ChannelOtherSettings) NormalizedResponsesUpstreamProfile() ResponsesUpstreamProfile {
	if s == nil {
		return ""
	}
	switch s.ResponsesUpstreamProfile {
	case ResponsesUpstreamProfileOfficialOpenAI,
		ResponsesUpstreamProfileOfficialNewAPI,
		ResponsesUpstreamProfileSameClusterNewAPI,
		ResponsesUpstreamProfileTrustedNewAPI,
		ResponsesUpstreamProfileSub2APIHTTP,
		ResponsesUpstreamProfileSub2APIWSV2,
		ResponsesUpstreamProfileGenericOpenAI,
		ResponsesUpstreamProfileGenericProxy,
		ResponsesUpstreamProfileChatOnlyProxy:
		return s.ResponsesUpstreamProfile
	default:
		return ""
	}
}

func (s *ChannelOtherSettings) HasResponsesProxyCompatibilityProfile() bool {
	profile := s.NormalizedResponsesUpstreamProfile()
	return profile == ResponsesUpstreamProfileGenericProxy ||
		profile == ResponsesUpstreamProfileChatOnlyProxy
}

func (s *ChannelOtherSettings) ResolveResponsesChannelCapability(channelType int) ResponsesChannelCapabilitySnapshot {
	modeSetting := s.NormalizedResponsesCompactModeSetting()
	effectiveMode := s.EffectiveResponsesCompactModeOrDefault()
	profile := s.NormalizedResponsesUpstreamProfile()
	reasoningContextCapability := s.ResolveResponsesReasoningContextCapability(channelType)
	encryptedReasoningReplayResolution := s.DescribeResponsesEncryptedReasoningReplayCapability(channelType)
	encryptedReasoningReplayCapability := encryptedReasoningReplayResolution.Capability
	namespaceToolsCapability := s.ResolveResponsesNamespaceToolsCapability(channelType)
	toolSearchCapability := s.ResolveResponsesToolSearchCapability(channelType)
	snapshot := ResponsesChannelCapabilitySnapshot{
		Source:                             "safe_default",
		Profile:                            profile,
		CompactModeSetting:                 modeSetting,
		CompactModeEffective:               effectiveMode,
		SupportsResponses:                  defaultSupportsResponsesCapability(channelType),
		SupportsResponsesCompact:           defaultSupportsResponsesCompactCapability(channelType, s, effectiveMode, profile),
		SupportsChat:                       defaultSupportsChatCapability(channelType, profile),
		SupportsRestPreviousResponseID:     defaultSupportsRESTPreviousResponseIDCapability(s, profile),
		SupportsCompactionItemPassthrough:  defaultSupportsCompactionItemPassthroughCapability(profile),
		SupportsFunctionTools:              defaultSupportsFunctionToolsCapability(profile),
		SupportsCustomTools:                defaultSupportsCustomToolsCapability(profile),
		SupportsNamespaceTools:             namespaceToolsCapability == ResponsesToolCapabilitySupported,
		SupportsToolSearch:                 toolSearchCapability == ResponsesToolCapabilitySupported,
		NamespaceToolsCapability:           namespaceToolsCapability,
		ToolSearchCapability:               toolSearchCapability,
		ReasoningContextCapability:         reasoningContextCapability,
		SupportsReasoningContext:           responsesReasoningContextSupportPointer(reasoningContextCapability),
		EncryptedReasoningReplayCapability: encryptedReasoningReplayCapability,
		EncryptedReasoningReplaySource:     encryptedReasoningReplayResolution.Source,
		SupportsEncryptedReasoningReplay:   responsesEncryptedReasoningReplaySupportPointer(encryptedReasoningReplayCapability),
		SupportsStreamOptionsIncludeUsage:  nil,
		StripsResponsesEncryptedReasoning:  s.ShouldStripResponsesEncryptedReasoning(),
		StripsResponsesReasoningContext:    reasoningContextCapability == ResponsesReasoningContextCapabilityUnsupported,
	}
	registry := s.responsesCapabilityRegistry()
	if registry != nil {
		if registry.Observed != nil {
			snapshot.Source = "observed_calls"
			snapshot.Observed = registry.Observed
		}
		if registry.ObservedTools != nil {
			snapshot.Source = "observed_calls"
			snapshot.ObservedTools = registry.ObservedTools
		}
		if registry.EncryptedReplay != nil {
			snapshot.EncryptedReplayObservation = registry.EncryptedReplay
		}
		if registry.Probe != nil {
			snapshot.Source = "probe"
			snapshot.Probe = registry.Probe
		}
		applyCapabilityOverrides(&snapshot, registry)
	}
	if snapshot.Source == "safe_default" && (profile != "" || s.explicitResponsesCapabilityConfigured()) {
		snapshot.Source = "explicit_settings"
	}
	return snapshot
}

func (s *ChannelOtherSettings) responsesCapabilityRegistry() *ResponsesChannelCapabilityRegistry {
	if s == nil {
		return nil
	}
	return s.ResponsesCapabilityRegistry
}

func (s *ChannelOtherSettings) ResolveResponsesNamespaceToolsCapability(channelType int) ResponsesToolCapabilityState {
	profile := s.NormalizedResponsesUpstreamProfile()
	capability := defaultNamespaceToolsCapabilityState(profile)
	if s == nil {
		return capability
	}
	if registry := s.responsesCapabilityRegistry(); registry != nil && registry.SupportsNamespaceTools != nil && registryToolCapabilityOverrideFresh(registry, registry.SupportsNamespaceToolsSource, registry.SupportsNamespaceTools) {
		return responsesToolCapabilityStateFromBool(*registry.SupportsNamespaceTools)
	}
	_ = channelType
	return capability
}

func (s *ChannelOtherSettings) ResolveResponsesToolSearchCapability(channelType int) ResponsesToolCapabilityState {
	profile := s.NormalizedResponsesUpstreamProfile()
	capability := defaultToolSearchCapabilityState(profile)
	if s == nil {
		return capability
	}
	if registry := s.responsesCapabilityRegistry(); registry != nil && registry.SupportsToolSearch != nil && registryToolCapabilityOverrideFresh(registry, registry.SupportsToolSearchSource, registry.SupportsToolSearch) {
		return responsesToolCapabilityStateFromBool(*registry.SupportsToolSearch)
	}
	_ = channelType
	return capability
}

func responsesToolCapabilityStateFromBool(supported bool) ResponsesToolCapabilityState {
	if supported {
		return ResponsesToolCapabilitySupported
	}
	return ResponsesToolCapabilityUnsupported
}

func registryToolCapabilityOverrideFresh(registry *ResponsesChannelCapabilityRegistry, source string, override *bool) bool {
	if registry == nil || registry.ObservedTools == nil {
		return true
	}
	// An explicit unsupported setting is a fail-closed routing decision. Native
	// observations must not silently turn it back into an unknown capability
	// after the observation TTL expires.
	if override != nil && !*override {
		return true
	}
	trimmedSource := strings.TrimSpace(source)
	// Legacy observed records may not have the per-capability source field.
	// Evidence-bearing records still need the same TTL as newer observed_native
	// records, while an explicit override without evidence remains permanent.
	if trimmedSource == "" && !registry.ObservedTools.HasEvidence() {
		return true
	}
	if trimmedSource != "" && !strings.HasPrefix(trimmedSource, "observed_") {
		return true
	}
	return registry.ObservedTools.IsFresh(time.Now().UTC())
}

func (s *ChannelOtherSettings) ExplicitlyDisablesResponsesNamespaceTools() bool {
	return s.ResolveResponsesNamespaceToolsCapability(0) == ResponsesToolCapabilityUnsupported
}

func (s *ChannelOtherSettings) ExplicitlyDisablesResponsesCustomTools() bool {
	if s == nil {
		return false
	}
	registry := s.responsesCapabilityRegistry()
	if registry != nil && registry.SupportsCustomTools != nil {
		return !*registry.SupportsCustomTools
	}
	profile := s.NormalizedResponsesUpstreamProfile()
	capability := defaultSupportsCustomToolsCapability(profile)
	return profile != "" && capability != nil && !*capability
}

func (s *ChannelOtherSettings) ExplicitlyDisablesResponsesFunctionTools() bool {
	if s == nil {
		return false
	}
	registry := s.responsesCapabilityRegistry()
	if registry != nil && registry.SupportsFunctionTools != nil {
		return !*registry.SupportsFunctionTools
	}
	profile := s.NormalizedResponsesUpstreamProfile()
	capability := defaultSupportsFunctionToolsCapability(profile)
	return profile != "" && capability != nil && !*capability
}

func (s *ChannelOtherSettings) ExplicitlyDisablesResponsesToolSearch() bool {
	return s.ResolveResponsesToolSearchCapability(0) == ResponsesToolCapabilityUnsupported
}

func (s *ChannelOtherSettings) ExplicitlyDisablesResponsesStreamOptionsIncludeUsage() bool {
	if s == nil {
		return false
	}
	registry := s.responsesCapabilityRegistry()
	return registry != nil &&
		registry.SupportsStreamOptionsIncludeUsage != nil &&
		!*registry.SupportsStreamOptionsIncludeUsage
}

func (s *ChannelOtherSettings) explicitResponsesCapabilityConfigured() bool {
	return s != nil && (s.ResponsesCompactMode != "" || s.ResponsesUpstreamProfile != "" || s.ResponsesCapabilityRegistry != nil)
}

func applyCapabilityOverrides(snapshot *ResponsesChannelCapabilitySnapshot, registry *ResponsesChannelCapabilityRegistry) {
	if snapshot == nil || registry == nil {
		return
	}
	if registry.SupportsResponses != nil {
		snapshot.SupportsResponses = *registry.SupportsResponses
	}
	if registry.SupportsResponsesCompact != nil {
		snapshot.SupportsResponsesCompact = *registry.SupportsResponsesCompact
	}
	if registry.SupportsChat != nil {
		snapshot.SupportsChat = *registry.SupportsChat
	}
	if registry.SupportsRestPreviousResponseID != nil {
		snapshot.SupportsRestPreviousResponseID = *registry.SupportsRestPreviousResponseID
	}
	if registry.SupportsCompactionItemPassthrough != nil {
		snapshot.SupportsCompactionItemPassthrough = *registry.SupportsCompactionItemPassthrough
	}
	if registry.SupportsFunctionTools != nil {
		snapshot.SupportsFunctionTools = cloneBool(registry.SupportsFunctionTools)
	}
	if registry.SupportsCustomTools != nil {
		snapshot.SupportsCustomTools = cloneBool(registry.SupportsCustomTools)
	}
	if registry.SupportsNamespaceTools != nil && registryToolCapabilityOverrideFresh(registry, registry.SupportsNamespaceToolsSource, registry.SupportsNamespaceTools) {
		snapshot.SupportsNamespaceTools = *registry.SupportsNamespaceTools
		snapshot.NamespaceToolsCapability = responsesToolCapabilityStateFromBool(*registry.SupportsNamespaceTools)
	}
	if registry.SupportsToolSearch != nil && registryToolCapabilityOverrideFresh(registry, registry.SupportsToolSearchSource, registry.SupportsToolSearch) {
		snapshot.SupportsToolSearch = *registry.SupportsToolSearch
		snapshot.ToolSearchCapability = responsesToolCapabilityStateFromBool(*registry.SupportsToolSearch)
	}
	if registry.SupportsReasoningContext != nil {
		snapshot.SupportsReasoningContext = cloneBool(registry.SupportsReasoningContext)
		if *registry.SupportsReasoningContext {
			snapshot.ReasoningContextCapability = ResponsesReasoningContextCapabilitySupported
			snapshot.StripsResponsesReasoningContext = false
		} else {
			snapshot.ReasoningContextCapability = ResponsesReasoningContextCapabilityUnsupported
			snapshot.StripsResponsesReasoningContext = true
		}
	}
	if registry.SupportsStreamOptionsIncludeUsage != nil {
		snapshot.SupportsStreamOptionsIncludeUsage = cloneBool(registry.SupportsStreamOptionsIncludeUsage)
	}
}

func cloneBool(value *bool) *bool {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}

func responsesReasoningContextSupportPointer(capability ResponsesReasoningContextCapability) *bool {
	if capability == ResponsesReasoningContextCapabilityUnknown {
		return nil
	}
	supported := capability == ResponsesReasoningContextCapabilitySupported
	return &supported
}

func (s *ChannelOtherSettings) ResolveResponsesReasoningContextCapability(channelType int) ResponsesReasoningContextCapability {
	if s != nil {
		if registry := s.responsesCapabilityRegistry(); registry != nil && registry.SupportsReasoningContext != nil {
			if *registry.SupportsReasoningContext {
				return ResponsesReasoningContextCapabilitySupported
			}
			return ResponsesReasoningContextCapabilityUnsupported
		}
	}

	profile := s.NormalizedResponsesUpstreamProfile()
	switch profile {
	case ResponsesUpstreamProfileOfficialOpenAI,
		ResponsesUpstreamProfileOfficialNewAPI,
		ResponsesUpstreamProfileSameClusterNewAPI,
		ResponsesUpstreamProfileTrustedNewAPI,
		ResponsesUpstreamProfileSub2APIWSV2:
		return ResponsesReasoningContextCapabilitySupported
	case ResponsesUpstreamProfileSub2APIHTTP,
		ResponsesUpstreamProfileGenericProxy,
		ResponsesUpstreamProfileChatOnlyProxy:
		return ResponsesReasoningContextCapabilityUnsupported
	default:
		if profile == "" && channelType == constant.ChannelTypeCodex {
			return ResponsesReasoningContextCapabilitySupported
		}
		return ResponsesReasoningContextCapabilityUnknown
	}
}

func (s *ChannelOtherSettings) ExplicitlyDisablesResponsesReasoningContext(channelType int) bool {
	return s.ResolveResponsesReasoningContextCapability(channelType) == ResponsesReasoningContextCapabilityUnsupported
}

func responsesEncryptedReasoningReplaySupportPointer(capability ResponsesEncryptedReasoningReplayCapability) *bool {
	if capability == ResponsesEncryptedReasoningReplayCapabilityUnknown {
		return nil
	}
	supported := capability == ResponsesEncryptedReasoningReplayCapabilitySupported
	return &supported
}

// ResponsesEncryptedReasoningReplayResolution names the resolved encrypted
// reasoning replay capability together with where the conclusion came from.
type ResponsesEncryptedReasoningReplayResolution struct {
	Capability  ResponsesEncryptedReasoningReplayCapability
	Source      string
	Observation *ResponsesEncryptedReplayObservation
}

const (
	ResponsesEncryptedReplayResolutionSourceStripSetting  = "strip_setting"
	ResponsesEncryptedReplayResolutionSourceManualSetting = "manual_setting"
	ResponsesEncryptedReplayResolutionSourceObservation   = "observation"
	ResponsesEncryptedReplayResolutionSourceProfile       = "profile"
	ResponsesEncryptedReplayResolutionSourceDefault       = "default"
)

// DescribeResponsesEncryptedReasoningReplayCapability resolves the capability
// and its provenance. Precedence: manual strip switch, manual registry
// override, fresh rejected observation (with enough evidence), upstream
// profile defaults, then unknown. Freshly accepted observations are diagnostic
// only and never change routing.
func (s *ChannelOtherSettings) DescribeResponsesEncryptedReasoningReplayCapability(channelType int) ResponsesEncryptedReasoningReplayResolution {
	if s != nil {
		if s.StripCodexEncryptedContext {
			return ResponsesEncryptedReasoningReplayResolution{
				Capability: ResponsesEncryptedReasoningReplayCapabilityUnsupported,
				Source:     ResponsesEncryptedReplayResolutionSourceStripSetting,
			}
		}
		if registry := s.responsesCapabilityRegistry(); registry != nil {
			if registry.SupportsEncryptedReasoningReplay != nil {
				capability := ResponsesEncryptedReasoningReplayCapabilityUnsupported
				if *registry.SupportsEncryptedReasoningReplay {
					capability = ResponsesEncryptedReasoningReplayCapabilitySupported
				}
				return ResponsesEncryptedReasoningReplayResolution{
					Capability: capability,
					Source:     ResponsesEncryptedReplayResolutionSourceManualSetting,
				}
			}
			if observation := registry.EncryptedReplay; observation != nil && observation.IsFresh(time.Now().UTC()) && observation.Rejects() {
				return ResponsesEncryptedReasoningReplayResolution{
					Capability:  ResponsesEncryptedReasoningReplayCapabilityUnsupported,
					Source:      ResponsesEncryptedReplayResolutionSourceObservation,
					Observation: observation,
				}
			}
		}
	}

	profile := s.NormalizedResponsesUpstreamProfile()
	switch profile {
	case ResponsesUpstreamProfileOfficialOpenAI,
		ResponsesUpstreamProfileOfficialNewAPI,
		ResponsesUpstreamProfileSameClusterNewAPI,
		ResponsesUpstreamProfileTrustedNewAPI,
		ResponsesUpstreamProfileSub2APIWSV2:
		return ResponsesEncryptedReasoningReplayResolution{
			Capability: ResponsesEncryptedReasoningReplayCapabilitySupported,
			Source:     ResponsesEncryptedReplayResolutionSourceProfile,
		}
	case ResponsesUpstreamProfileSub2APIHTTP,
		ResponsesUpstreamProfileGenericProxy,
		ResponsesUpstreamProfileChatOnlyProxy:
		return ResponsesEncryptedReasoningReplayResolution{
			Capability: ResponsesEncryptedReasoningReplayCapabilityUnsupported,
			Source:     ResponsesEncryptedReplayResolutionSourceProfile,
		}
	default:
		if profile == "" && channelType == constant.ChannelTypeCodex {
			return ResponsesEncryptedReasoningReplayResolution{
				Capability: ResponsesEncryptedReasoningReplayCapabilitySupported,
				Source:     ResponsesEncryptedReplayResolutionSourceDefault,
			}
		}
		return ResponsesEncryptedReasoningReplayResolution{
			Capability: ResponsesEncryptedReasoningReplayCapabilityUnknown,
			Source:     ResponsesEncryptedReplayResolutionSourceDefault,
		}
	}
}

func (s *ChannelOtherSettings) ResolveResponsesEncryptedReasoningReplayCapability(channelType int) ResponsesEncryptedReasoningReplayCapability {
	return s.DescribeResponsesEncryptedReasoningReplayCapability(channelType).Capability
}

func (s *ChannelOtherSettings) ExplicitlyDisablesResponsesEncryptedReasoningReplay(channelType int) bool {
	return s.ResolveResponsesEncryptedReasoningReplayCapability(channelType) == ResponsesEncryptedReasoningReplayCapabilityUnsupported
}

func defaultSupportsResponsesCapability(channelType int) bool {
	switch channelType {
	case constant.ChannelTypeOpenAI, constant.ChannelTypeAzure, constant.ChannelTypeCodex:
		return true
	// These channel types implement the Responses protocol in their adaptors:
	// request conversion, an upstream /responses path, and Responses response
	// handlers. Leaving them out would make channel selection treat them as
	// protocol-incompatible even though they can serve the request.
	case constant.ChannelTypeAli,
		constant.ChannelTypePerplexity,
		constant.ChannelCloudflare,
		constant.ChannelTypeDeepSeek,
		constant.ChannelTypeVolcEngine,
		constant.ChannelTypeXai:
		return true
	// Channel types routed to the OpenAI adaptor implement the Responses
	// protocol through that same adaptor: request conversion, an upstream
	// /responses path, and the Responses response handlers. They used to ride
	// the silent OpenAI fallback before the preflight gate existed; leaving
	// them out would reject a channel that can serve the request.
	case constant.ChannelTypeOpenRouter,
		constant.ChannelTypeXinference,
		constant.ChannelTypeAgnes,
		constant.ChannelTypeOpenAIMax,
		constant.ChannelTypeOhMyGPT,
		constant.ChannelTypeCustom,
		constant.ChannelTypeAILS,
		constant.ChannelTypeAIProxy,
		constant.ChannelTypeAPI2GPT,
		constant.ChannelTypeAIGC2D,
		constant.ChannelType360,
		constant.ChannelTypeFastGPT,
		constant.ChannelTypeLingYiWanWu:
		return true
	default:
		return false
	}
}

func defaultSupportsResponsesCompactCapability(channelType int, settings *ChannelOtherSettings, effectiveMode ResponsesCompactMode, profile ResponsesUpstreamProfile) bool {
	if effectiveMode != ResponsesCompactModeNative || (settings != nil && settings.HasDisabledResponsesCompact()) {
		return false
	}
	switch profile {
	case ResponsesUpstreamProfileSub2APIHTTP,
		ResponsesUpstreamProfileGenericProxy,
		ResponsesUpstreamProfileChatOnlyProxy:
		return false
	default:
		return channelType == constant.ChannelTypeOpenAI
	}
}

func defaultSupportsChatCapability(channelType int, profile ResponsesUpstreamProfile) bool {
	if profile == ResponsesUpstreamProfileChatOnlyProxy {
		return true
	}
	switch channelType {
	case constant.ChannelTypeOpenAI, constant.ChannelTypeAzure, constant.ChannelTypeCodex:
		return true
	default:
		return false
	}
}

func defaultSupportsRESTPreviousResponseIDCapability(settings *ChannelOtherSettings, profile ResponsesUpstreamProfile) bool {
	if settings != nil && settings.DisallowsResponsesRESTPreviousResponseID() {
		return false
	}
	switch profile {
	case ResponsesUpstreamProfileOfficialOpenAI,
		ResponsesUpstreamProfileOfficialNewAPI,
		ResponsesUpstreamProfileSameClusterNewAPI,
		ResponsesUpstreamProfileTrustedNewAPI,
		ResponsesUpstreamProfileSub2APIWSV2:
		return true
	default:
		return false
	}
}

func defaultSupportsCompactionItemPassthroughCapability(profile ResponsesUpstreamProfile) bool {
	switch profile {
	case ResponsesUpstreamProfileGenericOpenAI,
		ResponsesUpstreamProfileSub2APIHTTP,
		ResponsesUpstreamProfileGenericProxy,
		ResponsesUpstreamProfileChatOnlyProxy:
		return false
	default:
		return true
	}
}

func defaultSupportsNamespaceToolsCapability(profile ResponsesUpstreamProfile) bool {
	return defaultNamespaceToolsCapabilityState(profile) == ResponsesToolCapabilitySupported
}

func defaultNamespaceToolsCapabilityState(profile ResponsesUpstreamProfile) ResponsesToolCapabilityState {
	if profile == "" {
		return ResponsesToolCapabilityUnknown
	}
	switch profile {
	case ResponsesUpstreamProfileOfficialOpenAI,
		ResponsesUpstreamProfileOfficialNewAPI,
		ResponsesUpstreamProfileSameClusterNewAPI,
		ResponsesUpstreamProfileTrustedNewAPI,
		ResponsesUpstreamProfileSub2APIWSV2:
		return ResponsesToolCapabilitySupported
	default:
		return ResponsesToolCapabilityUnsupported
	}
}

func defaultSupportsCustomToolsCapability(profile ResponsesUpstreamProfile) *bool {
	switch profile {
	case ResponsesUpstreamProfileOfficialOpenAI,
		ResponsesUpstreamProfileOfficialNewAPI,
		ResponsesUpstreamProfileSameClusterNewAPI,
		ResponsesUpstreamProfileTrustedNewAPI,
		ResponsesUpstreamProfileSub2APIWSV2,
		ResponsesUpstreamProfileGenericOpenAI:
		value := true
		return &value
	case ResponsesUpstreamProfileSub2APIHTTP,
		ResponsesUpstreamProfileGenericProxy,
		ResponsesUpstreamProfileChatOnlyProxy:
		value := false
		return &value
	default:
		return nil
	}
}

func defaultSupportsFunctionToolsCapability(profile ResponsesUpstreamProfile) *bool {
	if profile == "" {
		return nil
	}
	value := true
	return &value
}

func defaultSupportsToolSearchCapability(profile ResponsesUpstreamProfile) bool {
	return defaultToolSearchCapabilityState(profile) == ResponsesToolCapabilitySupported
}

func defaultToolSearchCapabilityState(profile ResponsesUpstreamProfile) ResponsesToolCapabilityState {
	return defaultNamespaceToolsCapabilityState(profile)
}

func (s *ChannelOtherSettings) HasResponsesEncryptedReasoningUnsupportedProfile() bool {
	profile := s.NormalizedResponsesUpstreamProfile()
	return s.HasResponsesProxyCompatibilityProfile() ||
		profile == ResponsesUpstreamProfileSub2APIHTTP
}

func (s *ChannelOtherSettings) ShouldStripResponsesEncryptedReasoning() bool {
	return s != nil && (s.StripCodexEncryptedContext || s.HasResponsesEncryptedReasoningUnsupportedProfile())
}

func (s *ChannelOtherSettings) DisallowsResponsesRESTPreviousResponseID() bool {
	return s != nil && s.NormalizedResponsesUpstreamProfile() == ResponsesUpstreamProfileSub2APIHTTP
}

func (s *ChannelOtherSettings) HasNativeResponsesCompact() bool {
	return s != nil && s.EffectiveResponsesCompactModeOrDefault() == ResponsesCompactModeNative
}

func (s *ChannelOtherSettings) HasSyntheticResponsesCompact() bool {
	return s != nil && s.EffectiveResponsesCompactModeOrDefault() == ResponsesCompactModeSynthetic
}

func (s *ChannelOtherSettings) HasDisabledResponsesCompact() bool {
	return s != nil && s.NormalizedResponsesCompactModeSetting() == ResponsesCompactModeDisabled
}

func (s *ChannelOtherSettings) IsAutoResponsesCompact() bool {
	return s == nil || s.ResponsesCompactMode == "" || s.ResponsesCompactMode == ResponsesCompactModeAuto
}

func (s *ChannelOtherSettings) AllowAutoNativeCompactBaseFallbackAt(now time.Time) bool {
	if s != nil && !s.IsAutoResponsesCompact() {
		return false
	}
	return !s.HasActiveResponsesCompactAutoFallback(now)
}

func (s *ChannelOtherSettings) ResponsesCompactContextFallbackEnabled() bool {
	return s == nil || s.ResponsesCompactContextFallback == nil || *s.ResponsesCompactContextFallback
}

func (s *ChannelOtherSettings) ResponsesCompactSummaryModelFallbackEnabled() bool {
	return s == nil || s.ResponsesCompactSummaryModelFallback == nil || *s.ResponsesCompactSummaryModelFallback
}

func (s *ChannelOtherSettings) ResponsesCompactSummaryFallbackModelsOrDefault() []string {
	models := []string{DefaultResponsesCompactSyntheticFallbackModel}
	if s != nil && len(s.ResponsesCompactSummaryFallbackModels) > 0 {
		models = s.ResponsesCompactSummaryFallbackModels
	}
	result := make([]string, 0, len(models))
	seen := make(map[string]struct{}, len(models))
	for _, model := range models {
		model = strings.TrimSpace(model)
		if model == "" {
			continue
		}
		if _, ok := seen[model]; ok {
			continue
		}
		seen[model] = struct{}{}
		result = append(result, model)
	}
	if len(result) == 0 {
		return []string{DefaultResponsesCompactSyntheticFallbackModel}
	}
	return result
}

func (s *ChannelOtherSettings) ResponsesCompactAutoFallbackRetryIntervalHoursOrDefault() int {
	if s == nil || s.ResponsesCompactAutoFallbackRetryIntervalHours == 0 {
		return DefaultResponsesCompactAutoFallbackRetryIntervalHours
	}
	if s.ResponsesCompactAutoFallbackRetryIntervalHours < MinResponsesCompactAutoFallbackRetryIntervalHours {
		return MinResponsesCompactAutoFallbackRetryIntervalHours
	}
	if s.ResponsesCompactAutoFallbackRetryIntervalHours > MaxResponsesCompactAutoFallbackRetryIntervalHours {
		return MaxResponsesCompactAutoFallbackRetryIntervalHours
	}
	return s.ResponsesCompactAutoFallbackRetryIntervalHours
}

func (s *ChannelOtherSettings) NormalizedResponsesCompactModeSetting() ResponsesCompactMode {
	if s == nil || s.ResponsesCompactMode == "" {
		return ResponsesCompactModeAuto
	}
	switch s.ResponsesCompactMode {
	case ResponsesCompactModeAuto:
		return ResponsesCompactModeAuto
	case ResponsesCompactModeNative:
		return ResponsesCompactModeNative
	case ResponsesCompactModeSynthetic:
		return ResponsesCompactModeSynthetic
	case ResponsesCompactModeDisabled:
		return ResponsesCompactModeDisabled
	case ResponsesCompactMode("convert"):
		return ResponsesCompactModeSynthetic
	case ResponsesCompactMode("unsupported"):
		return ResponsesCompactModeNative
	default:
		return ResponsesCompactModeAuto
	}
}

func (s *ChannelOtherSettings) ResponsesCompactModeOrDefault() ResponsesCompactMode {
	return s.ResponsesCompactModeOrDefaultAt(time.Now())
}

func (s *ChannelOtherSettings) EffectiveResponsesCompactModeOrDefault() ResponsesCompactMode {
	return s.EffectiveResponsesCompactModeOrDefaultAt(time.Now())
}

func (s *ChannelOtherSettings) EffectiveResponsesCompactModeOrDefaultAt(now time.Time) ResponsesCompactMode {
	if s != nil && s.HasDisabledResponsesCompact() {
		return ResponsesCompactModeDisabled
	}
	if s != nil && s.HasResponsesProxyCompatibilityProfile() {
		return ResponsesCompactModeSynthetic
	}
	return s.ResponsesCompactModeOrDefaultAt(now)
}

func (s *ChannelOtherSettings) ResponsesCompactModeOrDefaultAt(now time.Time) ResponsesCompactMode {
	if s == nil || s.ResponsesCompactMode == "" {
		return ResponsesCompactModeNative
	}
	switch s.ResponsesCompactMode {
	case ResponsesCompactModeAuto:
		if s.HasActiveResponsesCompactAutoFallback(now) {
			return ResponsesCompactModeSynthetic
		}
		return ResponsesCompactModeNative
	case ResponsesCompactModeNative:
		return ResponsesCompactModeNative
	case ResponsesCompactModeSynthetic:
		return ResponsesCompactModeSynthetic
	case ResponsesCompactModeDisabled:
		return ResponsesCompactModeDisabled
	case ResponsesCompactMode("convert"):
		return ResponsesCompactModeSynthetic
	default:
		return ResponsesCompactModeNative
	}
}

func (s *ChannelOtherSettings) HasActiveResponsesCompactAutoFallback(now time.Time) bool {
	if s == nil || s.ResponsesCompactMode != ResponsesCompactModeAuto {
		return false
	}
	if s.ResponsesCompactAutoFallbackAt > 0 {
		elapsed := now.UTC().Unix() - s.ResponsesCompactAutoFallbackAt
		intervalSeconds := int64(s.ResponsesCompactAutoFallbackRetryIntervalHoursOrDefault()) * int64(time.Hour/time.Second)
		return elapsed >= 0 && elapsed < intervalSeconds
	}
	return s.ResponsesCompactAutoFallbackDate == ResponsesCompactAutoFallbackDate(now)
}

func (s *ChannelOtherSettings) MarkResponsesCompactAutoFallback(now time.Time, reason string) {
	if s == nil {
		return
	}
	if s.ResponsesCompactMode == "" {
		s.ResponsesCompactMode = ResponsesCompactModeAuto
	}
	if s.ResponsesCompactMode != ResponsesCompactModeAuto {
		return
	}
	s.ResponsesCompactAutoFallbackAt = now.UTC().Unix()
	s.ResponsesCompactAutoFallbackDate = 0
	s.ResponsesCompactAutoFallbackReason = reason
}

func ResponsesCompactAutoFallbackDate(t time.Time) int {
	year, month, day := t.UTC().Date()
	return year*10000 + int(month)*100 + day
}
