package dto

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/relaykit/types"
)

type ChannelSettings struct {
	TaskPluginKey             string `json:"task_plugin_key,omitempty"`
	ForceFormat               bool   `json:"force_format,omitempty"`
	ThinkingToContent         bool   `json:"thinking_to_content,omitempty"`
	Proxy                     string `json:"proxy"`
	PassThroughBodyEnabled    bool   `json:"pass_through_body_enabled,omitempty"`
	ResponsesWebSocketEnabled bool   `json:"responses_websocket_enabled,omitempty"`
	// RepairToolHistory drops tool references an upstream cannot accept
	// (tool_calls without an adjacent tool reply, and replies without a call).
	// Defaults to false; stored on the singular channel setting column.
	RepairToolHistory    bool   `json:"repair_tool_history,omitempty"`
	SystemPrompt         string `json:"system_prompt,omitempty"`
	SystemPromptOverride bool   `json:"system_prompt_override,omitempty"`
	// TaskExtendPluginKeys lists the task plugins a New API channel (type 60)
	// is extended with. The upstream gateway may host many plugins, so the
	// channel serves every listed plugin's models while the request still pins
	// the executing plugin. TaskPluginKey remains the single type-61 binding
	// and stays valid on a New API channel as well.
	TaskExtendPluginKeys []string `json:"task_extend_plugin_keys,omitempty"`
	// HTTPProtocol controls outbound HTTP version negotiation for this channel.
	// Accepted values: "", "auto" (default), "http1".
	HTTPProtocol string `json:"http_protocol,omitempty"`
	// HTTP2ConnectionShards spreads HTTP/2 traffic across N independent transports
	// (1-8). Zero/unset means 1. Ignored when HTTPProtocol is "http1".
	HTTP2ConnectionShards int `json:"http2_connection_shards,omitempty"`
}

// BindsTaskPlugin reports whether the channel is bound to the task plugin,
// either through the single binding or the New API extension list.
func (s ChannelSettings) BindsTaskPlugin(key string) bool {
	if key == "" {
		return false
	}
	return s.TaskPluginKey == key || slices.Contains(s.TaskExtendPluginKeys, key)
}

// TaskPluginBindings returns the sorted, de-duplicated set of task plugins the
// channel binds through either field, so callers can compare bindings as a set.
func (s ChannelSettings) TaskPluginBindings() []string {
	bindings := make([]string, 0, len(s.TaskExtendPluginKeys)+1)
	if s.TaskPluginKey != "" {
		bindings = append(bindings, s.TaskPluginKey)
	}
	for _, key := range s.TaskExtendPluginKeys {
		if key != "" && !slices.Contains(bindings, key) {
			bindings = append(bindings, key)
		}
	}
	slices.Sort(bindings)
	return bindings
}

const (
	HTTPProtocolAuto         = "auto"
	HTTPProtocolHTTP1        = "http1"
	MaxHTTP2ConnectionShards = 8
)

// ValidateHTTPTransport validates save-time HTTP transport channel settings.
func (s *ChannelSettings) ValidateHTTPTransport() error {
	if s == nil {
		return nil
	}
	protocol := strings.ToLower(strings.TrimSpace(s.HTTPProtocol))
	switch protocol {
	case "", HTTPProtocolAuto, HTTPProtocolHTTP1:
	default:
		return fmt.Errorf("invalid http_protocol: %s", s.HTTPProtocol)
	}
	if s.HTTP2ConnectionShards < 0 || s.HTTP2ConnectionShards > MaxHTTP2ConnectionShards {
		return fmt.Errorf("invalid http2_connection_shards: %d", s.HTTP2ConnectionShards)
	}
	if protocol == HTTPProtocolHTTP1 && s.HTTP2ConnectionShards > 1 {
		return fmt.Errorf("http2_connection_shards must be 1 when http_protocol is http1")
	}
	return nil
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
	ClaudeBetaQuery                                      bool                                `json:"claude_beta_query,omitempty"`          // Claude 渠道是否强制追加 ?beta=true
	AllowServiceTier                                     bool                                `json:"allow_service_tier,omitempty"`         // 是否允许 service_tier 透传（默认过滤以避免额外计费）
	AllowInferenceGeo                                    bool                                `json:"allow_inference_geo,omitempty"`        // 是否允许 inference_geo 透传（仅 Claude，默认过滤以满足数据驻留合规
	AllowSpeed                                           bool                                `json:"allow_speed,omitempty"`                // 是否允许 speed 透传（仅 Claude，默认过滤以避免意外切换推理速度模式）
	AllowSafetyIdentifier                                bool                                `json:"allow_safety_identifier,omitempty"`    // 是否允许 safety_identifier 透传（默认过滤以保护用户隐私）
	DisableStore                                         bool                                `json:"disable_store,omitempty"`              // 是否禁用 store 透传（默认允许透传，禁用后可能导致 Codex 无法使用）
	AllowIncludeObfuscation                              bool                                `json:"allow_include_obfuscation,omitempty"`  // 是否允许 stream_options.include_obfuscation 透传（默认过滤以避免关闭流混淆保护）
	DisableTaskPollingSleep                              bool                                `json:"disable_task_polling_sleep,omitempty"` // 是否跳过异步任务轮询间隔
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
	AdvancedCustom                                       *AdvancedCustomConfig               `json:"advanced_custom,omitempty"`
	// OllamaOpenAIChat routes Ollama chat completions to the OpenAI-compatible
	// /v1/chat/completions endpoint. When unset, chat completions keep using
	// the native /api/chat protocol.
	OllamaOpenAIChat bool `json:"ollama_openai_chat,omitempty"`
	// ToolLossPolicy is a channel-level opt-in for request-phase conversion
	// rejection. Empty follows the default allow policy. Accepted values:
	// "", "allow", "safe", "strict".
	ToolLossPolicy        string                 `json:"tool_loss_policy,omitempty"`
	HeaderProfileStrategy *HeaderProfileStrategy `json:"header_profile_strategy,omitempty"`
	// MaxPromptTokens bounds the estimated prompt size this channel may serve.
	// Requests whose estimate exceeds the limit skip the channel during routing
	// without spending the retry budget, so a channel that under-counts or
	// rejects long contexts cannot fail the request. Zero disables the guard.
	// The guard relies on the global CountToken switch (default on): when token
	// counting is disabled, or the relay mode produces no estimate (realtime,
	// audio transcription), the estimate is zero and the guard never rejects.
	MaxPromptTokens int `json:"max_prompt_tokens,omitempty"`
}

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

// ValidateToolLossPolicy validates the channel-level request-phase tool-loss
// policy. Empty keeps the default allow policy.
func (s *ChannelOtherSettings) ValidateToolLossPolicy() error {
	if s == nil {
		return nil
	}
	switch strings.TrimSpace(s.ToolLossPolicy) {
	case "", string(types.ConversionLossPolicyAllow), string(types.ConversionLossPolicySafe), string(types.ConversionLossPolicyStrict):
		return nil
	default:
		return fmt.Errorf("invalid tool_loss_policy: %s", s.ToolLossPolicy)
	}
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
		if profile == "" && channelType == ChannelTypeCodex {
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
		if profile == "" && channelType == ChannelTypeCodex {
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
	case ChannelTypeOpenAI, ChannelTypeAzure, ChannelTypeCodex:
		return true
	// These channel types implement the Responses protocol in their adaptors:
	// request conversion, an upstream /responses path, and Responses response
	// handlers. Leaving them out would make channel selection treat them as
	// protocol-incompatible even though they can serve the request.
	case ChannelTypeAli,
		ChannelTypePerplexity,
		ChannelCloudflare,
		ChannelTypeDeepSeek,
		ChannelTypeVolcEngine,
		ChannelTypeXai:
		return true
	// Channel types routed to the OpenAI adaptor implement the Responses
	// protocol through that same adaptor: request conversion, an upstream
	// /responses path, and the Responses response handlers. They used to ride
	// the silent OpenAI fallback before the preflight gate existed; leaving
	// them out would reject a channel that can serve the request.
	case ChannelTypeOpenRouter,
		ChannelTypeXinference,
		ChannelTypeAgnes,
		ChannelTypeOpenAIMax,
		ChannelTypeOhMyGPT,
		ChannelTypeCustom,
		ChannelTypeAILS,
		ChannelTypeAIProxy,
		ChannelTypeAPI2GPT,
		ChannelTypeAIGC2D,
		ChannelType360,
		ChannelTypeFastGPT,
		ChannelTypeLingYiWanWu:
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
		return channelType == ChannelTypeOpenAI
	}
}

func defaultSupportsChatCapability(channelType int, profile ResponsesUpstreamProfile) bool {
	if profile == ResponsesUpstreamProfileChatOnlyProxy {
		return true
	}
	switch channelType {
	case ChannelTypeOpenAI, ChannelTypeAzure, ChannelTypeCodex:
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

const (
	AdvancedCustomConverterSGLangRerank                = "jina_rerank_to_sglang"
	advancedCustomConverterNone                        = "none"
	advancedCustomConverterClaudeMessagesToOpenAIChat  = "anthropic_messages_to_openai_chat_completions"
	advancedCustomConverterOpenAIChatToClaudeMessages  = "openai_chat_completions_to_anthropic_messages"
	advancedCustomConverterOpenAIChatToOpenAIResponses = "openai_chat_completions_to_openai_responses"
	advancedCustomConverterOpenAIResponsesToOpenAIChat = "openai_responses_to_openai_chat_completions"
	advancedCustomConverterOpenAIResponsesToGemini     = "openai_responses_to_gemini_generate_content"
	advancedCustomConverterGeminiContentToOpenAIChat   = "gemini_generate_content_to_openai_chat_completions"
	advancedCustomConverterOpenAIChatToGeminiContent   = "openai_chat_completions_to_gemini_generate_content"
)

const (
	AdvancedCustomAuthTypeNone   = "none"
	AdvancedCustomAuthTypeHeader = "header"
	AdvancedCustomAuthTypeQuery  = "query"
)

type AdvancedCustomConfig struct {
	Routes []AdvancedCustomRoute `json:"advanced_routes,omitempty"`
}

type AdvancedCustomRoute struct {
	IncomingPath           string                   `json:"incoming_path,omitempty"`
	UpstreamPath           string                   `json:"upstream_path,omitempty"`
	Converter              string                   `json:"converter,omitempty"`
	Models                 []string                 `json:"models,omitempty"`
	Auth                   *AdvancedCustomRouteAuth `json:"auth,omitempty"`
	PassThroughBodyEnabled bool                     `json:"pass_through_body_enabled,omitempty"`
}

// SupportsPassThroughBody reports whether the route converter leaves the request body untouched.
func (r AdvancedCustomRoute) SupportsPassThroughBody() bool {
	switch strings.TrimSpace(r.Converter) {
	case "", advancedCustomConverterNone, AdvancedCustomConverterSGLangRerank:
		return true
	default:
		return false
	}
}

type AdvancedCustomRouteAuth struct {
	Type  string `json:"type,omitempty"`
	Name  string `json:"name,omitempty"`
	Value string `json:"value,omitempty"`
}

const (
	advancedCustomModelPlaceholder = "{model}"
	advancedCustomModelRegexPrefix = "re:"
)

const (
	advancedCustomEndpointPathOpenAIChat             = "/v1/chat/completions"
	advancedCustomEndpointPathOpenAIResponses        = "/v1/responses"
	advancedCustomEndpointPathOpenAIResponsesCompact = "/v1/responses/compact"
	advancedCustomEndpointPathOpenAIAlphaSearch      = "/v1/alpha/search"
	advancedCustomEndpointPathClaudeMessages         = "/v1/messages"
	advancedCustomEndpointPathJinaRerank             = "/v1/rerank"
	advancedCustomEndpointPathImageGeneration        = "/v1/images/generations"
	advancedCustomEndpointPathEmbeddings             = "/v1/embeddings"
)

const (
	// AdvancedCustomModelListPath identifies the optional OpenAI Models discovery route.
	AdvancedCustomModelListPath = "/v1/models"
	// AdvancedCustomBalancePath identifies the optional balance lookup route used by channel management.
	AdvancedCustomBalancePath = "/v1/dashboard/billing/credit_grants"
)

// IsNative reports whether the route forwards requests without protocol
// conversion. Validate normalizes an empty converter to none, but callers may
// see configurations that were never saved.
func (r AdvancedCustomRoute) IsNative() bool {
	converter := strings.TrimSpace(r.Converter)
	return converter == "" || converter == advancedCustomConverterNone
}

// MatchPath returns the first route whose IncomingPath matches requestPath.
// Matching mirrors the relay adaptor: exact match, {model} placeholder, and
// :generateContent <-> :streamGenerateContent equivalence.
func (c *AdvancedCustomConfig) MatchPath(requestPath string) (AdvancedCustomRoute, bool) {
	if c == nil {
		return AdvancedCustomRoute{}, false
	}
	for _, route := range c.Routes {
		if matchAdvancedCustomIncomingPath(strings.TrimSpace(route.IncomingPath), requestPath) {
			return route, true
		}
	}
	return AdvancedCustomRoute{}, false
}

// MatchPathForModel returns the first route whose IncomingPath and Models match.
// An empty Models list is a catch-all fallback for that incoming path.
func (c *AdvancedCustomConfig) MatchPathForModel(requestPath string, model string) (AdvancedCustomRoute, bool) {
	if c == nil {
		return AdvancedCustomRoute{}, false
	}
	model = strings.TrimSpace(model)
	for _, route := range c.Routes {
		if matchAdvancedCustomIncomingPath(strings.TrimSpace(route.IncomingPath), requestPath) &&
			matchAdvancedCustomRouteModel(route.Models, model) {
			return route, true
		}
	}
	return AdvancedCustomRoute{}, false
}

// ModelListRoute returns the explicitly configured OpenAI Models discovery route.
// Template routes that merely happen to match /v1/models are not discovery routes.
func (c *AdvancedCustomConfig) ModelListRoute() (AdvancedCustomRoute, bool) {
	if c == nil {
		return AdvancedCustomRoute{}, false
	}
	for _, route := range c.Routes {
		if strings.TrimSpace(route.IncomingPath) == AdvancedCustomModelListPath {
			return route, true
		}
	}
	return AdvancedCustomRoute{}, false
}

// BalanceRoute returns the explicitly configured channel-management balance route.
func (c *AdvancedCustomConfig) BalanceRoute() (AdvancedCustomRoute, bool) {
	if c == nil {
		return AdvancedCustomRoute{}, false
	}
	for _, route := range c.Routes {
		if strings.TrimSpace(route.IncomingPath) == AdvancedCustomBalancePath {
			return route, true
		}
	}
	return AdvancedCustomRoute{}, false
}

// SupportsPath reports whether any route matches requestPath.
func (c *AdvancedCustomConfig) SupportsPath(requestPath string) bool {
	_, ok := c.MatchPath(requestPath)
	return ok
}

// SupportsPathForModel reports whether any route matches requestPath and model.
func (c *AdvancedCustomConfig) SupportsPathForModel(requestPath string, model string) bool {
	_, ok := c.MatchPathForModel(requestPath, model)
	return ok
}

func (c *AdvancedCustomConfig) SupportedEndpointTypesForModel(model string) []types.EndpointType {
	if c == nil {
		return nil
	}
	model = strings.TrimSpace(model)
	endpoints := make([]types.EndpointType, 0, len(c.Routes))
	seen := make(map[types.EndpointType]struct{}, len(c.Routes))
	for _, route := range c.Routes {
		if !matchAdvancedCustomRouteModel(route.Models, model) {
			continue
		}
		endpointType, ok := advancedCustomEndpointTypeFromIncomingPath(strings.TrimSpace(route.IncomingPath))
		if !ok {
			continue
		}
		if _, exists := seen[endpointType]; exists {
			continue
		}
		seen[endpointType] = struct{}{}
		endpoints = append(endpoints, endpointType)
	}
	return endpoints
}

func advancedCustomEndpointTypeFromIncomingPath(incomingPath string) (types.EndpointType, bool) {
	switch incomingPath {
	case advancedCustomEndpointPathOpenAIChat:
		return types.EndpointTypeOpenAI, true
	case advancedCustomEndpointPathOpenAIResponses:
		return types.EndpointTypeOpenAIResponse, true
	case advancedCustomEndpointPathOpenAIResponsesCompact:
		return types.EndpointTypeOpenAIResponseCompact, true
	case advancedCustomEndpointPathOpenAIAlphaSearch:
		return types.EndpointTypeOpenAIAlphaSearch, true
	case advancedCustomEndpointPathClaudeMessages:
		return types.EndpointTypeAnthropic, true
	case advancedCustomEndpointPathJinaRerank:
		return types.EndpointTypeJinaRerank, true
	case advancedCustomEndpointPathImageGeneration:
		return types.EndpointTypeImageGeneration, true
	case advancedCustomEndpointPathEmbeddings:
		return types.EndpointTypeEmbeddings, true
	default:
		if isAdvancedCustomGeminiIncomingPath(incomingPath) {
			return types.EndpointTypeGemini, true
		}
		return "", false
	}
}

func isAdvancedCustomGeminiIncomingPath(incomingPath string) bool {
	if !strings.HasPrefix(incomingPath, "/v1beta/models/") {
		return false
	}
	return strings.Contains(incomingPath, ":generateContent") || strings.Contains(incomingPath, ":streamGenerateContent")
}

func matchAdvancedCustomRouteModel(models []string, model string) bool {
	normalizedModels := normalizeAdvancedCustomRouteModels(models)
	if len(normalizedModels) == 0 {
		return true
	}
	for _, allowedModel := range normalizedModels {
		if matchAdvancedCustomRouteModelRule(allowedModel, model) {
			return true
		}
	}
	return false
}

// advancedCustomModelRegexCache caches compiled route model patterns. Route model
// matching runs on the request hot path (distributor affinity, ability filtering,
// channel cache filtering, adaptor resolve), so patterns must not be recompiled per
// request. Invalid patterns are cached as nil to avoid recompiling them as well.
var advancedCustomModelRegexCache sync.Map // pattern string -> *regexp.Regexp (nil when invalid)

func compileAdvancedCustomModelRegex(pattern string) *regexp.Regexp {
	if cached, ok := advancedCustomModelRegexCache.Load(pattern); ok {
		re, _ := cached.(*regexp.Regexp)
		return re
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		re = nil
	}
	advancedCustomModelRegexCache.Store(pattern, re)
	return re
}

func matchAdvancedCustomRouteModelRule(rule string, model string) bool {
	if !strings.HasPrefix(rule, advancedCustomModelRegexPrefix) {
		return rule == model
	}
	pattern := strings.TrimPrefix(rule, advancedCustomModelRegexPrefix)
	if pattern == "" {
		return false
	}
	re := compileAdvancedCustomModelRegex(pattern)
	return re != nil && re.MatchString(model)
}

func matchAdvancedCustomIncomingPath(configuredPath string, requestPath string) bool {
	if matchAdvancedCustomIncomingPathTemplate(configuredPath, requestPath) {
		return true
	}
	if strings.Contains(configuredPath, ":generateContent") {
		streamPath := strings.Replace(configuredPath, ":generateContent", ":streamGenerateContent", 1)
		return matchAdvancedCustomIncomingPathTemplate(streamPath, requestPath)
	}
	return false
}

func matchAdvancedCustomIncomingPathTemplate(configuredPath string, requestPath string) bool {
	if !strings.Contains(configuredPath, advancedCustomModelPlaceholder) {
		return configuredPath == requestPath
	}

	parts := strings.Split(configuredPath, advancedCustomModelPlaceholder)
	if len(parts) != 2 {
		return false
	}
	if !strings.HasPrefix(requestPath, parts[0]) || !strings.HasSuffix(requestPath, parts[1]) {
		return false
	}

	model := strings.TrimSuffix(strings.TrimPrefix(requestPath, parts[0]), parts[1])
	return model != "" && !strings.Contains(model, "/")
}

func IsAdvancedCustomConverterAllowed(converter string) bool {
	switch converter {
	case advancedCustomConverterNone,
		AdvancedCustomConverterSGLangRerank,
		advancedCustomConverterClaudeMessagesToOpenAIChat,
		advancedCustomConverterOpenAIChatToClaudeMessages,
		advancedCustomConverterOpenAIChatToOpenAIResponses,
		advancedCustomConverterOpenAIResponsesToOpenAIChat,
		advancedCustomConverterOpenAIResponsesToGemini,
		advancedCustomConverterGeminiContentToOpenAIChat,
		advancedCustomConverterOpenAIChatToGeminiContent:
		return true
	default:
		return false
	}
}

func (c *AdvancedCustomConfig) Validate() error {
	if c == nil {
		return fmt.Errorf("advanced_custom is required")
	}
	if len(c.Routes) == 0 {
		return fmt.Errorf("advanced_custom requires at least one route")
	}

	paths := make(map[string]*advancedCustomPathModelState, len(c.Routes))
	modelListRouteIndex := -1
	balanceRouteIndex := -1
	for i := range c.Routes {
		route := c.Routes[i]
		route.IncomingPath = strings.TrimSpace(route.IncomingPath)
		upstreamPath := strings.TrimSpace(route.UpstreamPath)
		route.Converter = strings.TrimSpace(route.Converter)
		if route.Converter == "" {
			route.Converter = advancedCustomConverterNone
		}

		if route.IncomingPath == "" {
			return fmt.Errorf("advanced_custom.advanced_routes[%d].incoming_path is required", i)
		}
		if !strings.HasPrefix(route.IncomingPath, "/") {
			return fmt.Errorf("advanced_custom.advanced_routes[%d].incoming_path must start with /", i)
		}
		if strings.Contains(route.IncomingPath, "?") {
			return fmt.Errorf("advanced_custom.advanced_routes[%d].incoming_path must not include query", i)
		}
		if route.IncomingPath == AdvancedCustomModelListPath || route.IncomingPath == AdvancedCustomBalancePath {
			managementRouteName := route.IncomingPath
			previousIndex := modelListRouteIndex
			if route.IncomingPath == AdvancedCustomBalancePath {
				previousIndex = balanceRouteIndex
			}
			if previousIndex >= 0 {
				return fmt.Errorf("advanced_custom.advanced_routes[%d] duplicates the %s route at advanced_routes[%d]", i, managementRouteName, previousIndex)
			}
			if route.IncomingPath == AdvancedCustomModelListPath {
				modelListRouteIndex = i
			} else {
				balanceRouteIndex = i
			}
			if len(normalizeAdvancedCustomRouteModels(route.Models)) > 0 {
				return fmt.Errorf("advanced_custom.advanced_routes[%d].models must be empty for %s", i, managementRouteName)
			}
			if route.Converter != advancedCustomConverterNone {
				return fmt.Errorf("advanced_custom.advanced_routes[%d].converter must be none for %s", i, managementRouteName)
			}
			if strings.Contains(upstreamPath, advancedCustomModelPlaceholder) {
				return fmt.Errorf("advanced_custom.advanced_routes[%d].upstream_path must not contain %s for %s", i, advancedCustomModelPlaceholder, managementRouteName)
			}
			if route.PassThroughBodyEnabled {
				return fmt.Errorf("advanced_custom.advanced_routes[%d].pass_through_body_enabled must be false for %s", i, managementRouteName)
			}
		}
		if err := validateAdvancedCustomRouteModels(i, route.IncomingPath, route.Models, paths); err != nil {
			return err
		}

		if upstreamPath == "" {
			return fmt.Errorf("advanced_custom.advanced_routes[%d].upstream_path is required", i)
		}
		if err := validateAdvancedCustomUpstreamTarget(i, upstreamPath); err != nil {
			return err
		}

		if !IsAdvancedCustomConverterAllowed(route.Converter) {
			return fmt.Errorf("advanced_custom.advanced_routes[%d].converter is not registered: %s", i, route.Converter)
		}
		if err := validateAdvancedCustomConverterPath(i, route.IncomingPath, route.Converter); err != nil {
			return err
		}
		if route.PassThroughBodyEnabled && !route.SupportsPassThroughBody() {
			return fmt.Errorf("advanced_custom.advanced_routes[%d].pass_through_body_enabled requires converter none: %s", i, route.Converter)
		}
		if err := validateAdvancedCustomRouteAuth(i, route.Auth); err != nil {
			return err
		}
	}

	return nil
}

type advancedCustomPathModelState struct {
	catchAllIndex int
	modelIndexes  map[string]int
}

func validateAdvancedCustomRouteModels(index int, incomingPath string, models []string, paths map[string]*advancedCustomPathModelState) error {
	state := paths[incomingPath]
	if state == nil {
		state = &advancedCustomPathModelState{
			catchAllIndex: -1,
			modelIndexes:  make(map[string]int),
		}
		paths[incomingPath] = state
	}

	normalizedModels := normalizeAdvancedCustomRouteModels(models)
	if len(normalizedModels) == 0 {
		if state.catchAllIndex >= 0 {
			return fmt.Errorf("advanced_custom.advanced_routes[%d].models catch-all already exists for incoming_path: %s", index, incomingPath)
		}
		state.catchAllIndex = index
		return nil
	}

	if state.catchAllIndex >= 0 {
		return fmt.Errorf("advanced_custom.advanced_routes[%d].models catch-all route must be last for incoming_path: %s", index, incomingPath)
	}

	seenInRoute := make(map[string]struct{}, len(normalizedModels))
	for _, model := range normalizedModels {
		if err := validateAdvancedCustomRouteModelRule(index, incomingPath, model); err != nil {
			return err
		}
		if _, exists := seenInRoute[model]; exists {
			return fmt.Errorf("advanced_custom.advanced_routes[%d].models contains duplicate model for incoming_path %s: %s", index, incomingPath, model)
		}
		seenInRoute[model] = struct{}{}
		if existingIndex, exists := state.modelIndexes[model]; exists {
			return fmt.Errorf("advanced_custom.advanced_routes[%d].models overlaps with advanced_routes[%d] for incoming_path %s: %s", index, existingIndex, incomingPath, model)
		}
		state.modelIndexes[model] = index
	}
	return nil
}

func validateAdvancedCustomRouteModelRule(index int, incomingPath string, model string) error {
	if !strings.HasPrefix(model, advancedCustomModelRegexPrefix) {
		return nil
	}
	pattern := strings.TrimPrefix(model, advancedCustomModelRegexPrefix)
	if pattern == "" {
		return fmt.Errorf("advanced_custom.advanced_routes[%d].models regex is empty for incoming_path %s: %s", index, incomingPath, model)
	}
	if _, err := regexp.Compile(pattern); err != nil {
		return fmt.Errorf("advanced_custom.advanced_routes[%d].models regex is invalid for incoming_path %s: %s", index, incomingPath, model)
	}
	return nil
}

func normalizeAdvancedCustomRouteModels(models []string) []string {
	if len(models) == 0 {
		return nil
	}
	normalized := make([]string, 0, len(models))
	for _, model := range models {
		model = strings.TrimSpace(model)
		if model != "" {
			normalized = append(normalized, model)
		}
	}
	return normalized
}

func validateAdvancedCustomUpstreamTarget(index int, upstreamPath string) error {
	if strings.HasPrefix(upstreamPath, "/") {
		if strings.HasPrefix(upstreamPath, "//") {
			return fmt.Errorf("advanced_custom.advanced_routes[%d].upstream_path must be a full URL or a path starting with /", index)
		}
		return nil
	}

	parsedURL, err := url.Parse(upstreamPath)
	if err != nil || parsedURL.Scheme == "" || parsedURL.Host == "" {
		return fmt.Errorf("advanced_custom.advanced_routes[%d].upstream_path must be a full URL or a path starting with /", index)
	}
	if !strings.EqualFold(parsedURL.Scheme, "http") && !strings.EqualFold(parsedURL.Scheme, "https") {
		return fmt.Errorf("advanced_custom.advanced_routes[%d].upstream_path must use http or https", index)
	}
	return nil
}

func validateAdvancedCustomConverterPath(index int, incomingPath string, converter string) error {
	if converter == AdvancedCustomConverterSGLangRerank && (incomingPath == "/v1/rerank" || incomingPath == "/rerank") {
		return nil
	}
	if incomingPath == advancedCustomEndpointPathOpenAIAlphaSearch {
		if converter == advancedCustomConverterNone {
			return nil
		}
		return fmt.Errorf("advanced_custom.advanced_routes[%d].converter does not match incoming_path: %s", index, converter)
	}
	switch converter {
	case advancedCustomConverterNone:
		return nil
	case advancedCustomConverterClaudeMessagesToOpenAIChat:
		if incomingPath == "/v1/messages" {
			return nil
		}
	case advancedCustomConverterOpenAIChatToClaudeMessages,
		advancedCustomConverterOpenAIChatToOpenAIResponses,
		advancedCustomConverterOpenAIChatToGeminiContent:
		if incomingPath == "/v1/chat/completions" {
			return nil
		}
	case advancedCustomConverterOpenAIResponsesToOpenAIChat:
		if incomingPath == "/v1/responses" {
			return nil
		}
	case advancedCustomConverterOpenAIResponsesToGemini:
		if incomingPath == "/v1/responses" {
			return nil
		}
	case advancedCustomConverterGeminiContentToOpenAIChat:
		if strings.Contains(incomingPath, ":generateContent") || strings.Contains(incomingPath, ":streamGenerateContent") {
			return nil
		}
	}
	return fmt.Errorf("advanced_custom.advanced_routes[%d].converter does not match incoming_path: %s", index, converter)
}

func validateAdvancedCustomRouteAuth(index int, auth *AdvancedCustomRouteAuth) error {
	if auth == nil {
		return nil
	}
	authType := strings.TrimSpace(auth.Type)
	switch authType {
	case AdvancedCustomAuthTypeNone:
		return nil
	case AdvancedCustomAuthTypeHeader, AdvancedCustomAuthTypeQuery:
		if strings.TrimSpace(auth.Name) == "" {
			return fmt.Errorf("advanced_custom.advanced_routes[%d].auth.name is required", index)
		}
		if strings.TrimSpace(auth.Value) == "" {
			return fmt.Errorf("advanced_custom.advanced_routes[%d].auth.value is required", index)
		}
		return nil
	default:
		return fmt.Errorf("advanced_custom.advanced_routes[%d].auth.type is invalid: %s", index, auth.Type)
	}
}
