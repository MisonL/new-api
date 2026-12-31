import { z } from 'zod'

// ============================================================================
// Channel Schema & Types
// ============================================================================

export const channelInfoSchema = z.object({
  is_multi_key: z.boolean().default(false),
  multi_key_size: z.number().default(0),
  multi_key_status_list: z.record(z.string(), z.number()).optional(),
  multi_key_disabled_reason: z.record(z.string(), z.string()).optional(),
  multi_key_disabled_time: z.record(z.string(), z.number()).optional(),
  multi_key_polling_index: z.number().default(0),
  multi_key_mode: z.enum(['random', 'polling']).default('random'),
})

export type ChannelInfo = z.infer<typeof channelInfoSchema>

export const channelSchema = z.object({
  id: z.number(),
  type: z.number(),
  key: z.string(),
  openai_organization: z.string().nullish(),
  test_model: z.string().nullish(),
  status: z.number(), // 1: enabled, 0: manual disabled, 2: auto disabled
  name: z.string(),
  weight: z.number().nullish(),
  created_time: z.number(),
  test_time: z.number(),
  response_time: z.number(), // in milliseconds
  base_url: z.string().nullish(),
  other: z.string().default(''),
  balance: z.number().default(0), // in USD
  balance_unlimited: z.boolean().optional(),
  balance_updated_time: z.number(),
  models: z.string().default(''),
  group: z.string().default('default'),
  used_quota: z.number().default(0),
  model_mapping: z.string().nullish(),
  status_code_mapping: z.string().nullish(),
  priority: z.number().nullish(),
  pin_order: z.number().nullish(),
  max_concurrency: z.number().int().min(0).default(0),
  auto_ban: z.number().nullish(),
  other_info: z.string().default(''),
  tag: z.string().nullish(),
  setting: z.string().nullish(),
  param_override: z.string().nullish(),
  header_override: z.string().nullish(),
  remark: z.string().default(''),
  max_input_tokens: z.number().default(0),
  channel_info: channelInfoSchema.default({
    is_multi_key: false,
    multi_key_size: 0,
    multi_key_polling_index: 0,
    multi_key_mode: 'random',
  }),
  settings: z.string().default('{}'), // other_settings JSON
})

export type Channel = z.infer<typeof channelSchema>

// ============================================================================
// Channel Settings Types
// ============================================================================

export interface ChannelSettings {
  force_format?: boolean
  thinking_to_content?: boolean
  proxy?: string
  pass_through_body_enabled?: boolean
  repair_tool_history?: boolean
  system_prompt?: string
  system_prompt_override?: boolean
}

export type ResponsesCompactMode =
  'auto' | 'native' | 'synthetic_summary' | 'disabled'

export type ResponsesUpstreamProfile =
  | ''
  | 'official_openai'
  | 'official_newapi'
  | 'same_cluster_newapi'
  | 'trusted_newapi'
  | 'sub2api_http'
  | 'sub2api_wsv2'
  | 'generic_openai'
  | 'generic_proxy'
  | 'chat_only_proxy'

export interface ChannelOtherSettings {
  azure_responses_version?: string
  responses_compact_mode?: ResponsesCompactMode
  responses_compact_auto_fallback_date?: number
  responses_compact_auto_fallback_at?: number
  responses_compact_auto_fallback_reason?: string
  responses_compact_auto_fallback_retry_interval_hours?: number
  responses_compact_context_fallback?: boolean
  responses_compact_summary_model_fallback?: boolean
  responses_compact_summary_fallback_models?: string[]
  responses_remote_compaction_first_data_timeout_seconds?: number
  responses_upstream_profile?: ResponsesUpstreamProfile
  vertex_key_type?: 'json' | 'api_key'
  openrouter_enterprise?: boolean
  aws_key_type?: 'ak_sk' | 'api_key'
  allow_service_tier?: boolean
  disable_store?: boolean
  allow_safety_identifier?: boolean
  allow_include_obfuscation?: boolean
  strip_codex_encrypted_context?: boolean
  codex_folded_sse_enabled?: boolean
  allow_inference_geo?: boolean
  allow_speed?: boolean
  claude_beta_query?: boolean
  upstream_model_update_check_enabled?: boolean
  upstream_model_update_auto_sync_enabled?: boolean
  upstream_model_update_ignored_models?: string[]
  upstream_model_update_last_check_time?: number
  upstream_model_update_last_detected_models?: string[]
  // 渠道声明上游 input_tokens 已折入哪几组缓存；缺省不判重。取值必须与
  // dto/channel_settings.go 一致。
  claude_usage_cache_scope?: 'cache_read' | 'cache_read_and_creation'
}

// ============================================================================
// API Response Types
// ============================================================================

export interface GetChannelsResponse {
  success: boolean
  message?: string
  data?: {
    items: Channel[]
    total: number
    page: number
    page_size: number
    type_counts?: Record<string, number>
  }
}

export interface SearchChannelsResponse {
  success: boolean
  message?: string
  data?: {
    items: Channel[]
    total: number
    type_counts?: Record<string, number>
  }
}

export interface GetChannelResponse {
  success: boolean
  message?: string
  data?: Channel
}

export interface ChannelRouteScopeItem {
  channel_id: number
  channel_name: string
  channel_type: number
  channel_status: number
  ability_enabled: boolean
  route_priority: number
  route_weight_bps: number
  legacy_weight?: number
  max_concurrency: number
}

export interface ChannelRouteScope {
  id: string
  group: string
  effective_route_model: string
  route_priority: number
  version: string
  member_hash: string
  total_weight_bps: number
  items: ChannelRouteScopeItem[]
}

export interface ChannelRouteScopeResponse {
  success: boolean
  message?: string
  data?: ChannelRouteScope[]
}

export interface ChannelRouteScopeDetailResponse {
  success: boolean
  message?: string
  data?: ChannelRouteScope
}

export interface ChannelRoutingConfig {
  v2_enabled: boolean
  shadow_enabled: boolean
  strict_writes: boolean
}

export interface ChannelRoutingConfigResponse {
  success: boolean
  message?: string
  data?: ChannelRoutingConfig
}

export interface ChannelRouteScopeMetricItem {
  channel_id: number
  max_concurrency: number
  current_in_flight: number
  available_slots: number
  redis_available: boolean
  confirmed: boolean
  source: string
}

export interface ChannelRouteScopeMetrics {
  scope_id: string
  scope_version: string
  redis_available: boolean
  concurrency: {
    acquire_success: number
    acquire_rejected: number
    acquire_unavailable: number
    reselect_skipped: number
    strict_429: number
    redis_unavailable: number
    renew_failure: number
    release_failure: number
    saturated_events: number
    current_leases_local: number
  }
  items: ChannelRouteScopeMetricItem[]
}

export interface ChannelRouteScopeMetricsResponse {
  success: boolean
  message?: string
  data?: ChannelRouteScopeMetrics
}

export interface ChannelTestResponse {
  success: boolean
  message?: string
  error_code?: string
  time?: number
  runtime_config?: ChannelTestRuntimeConfig
  diagnosis?: ChannelTestErrorDiagnosis
  data?: {
    response_time?: number
    error?: string
  }
}

export interface ChannelCapabilitySnapshot {
  source?: string
  profile?: ResponsesUpstreamProfile | string
  compact_mode_setting?: ResponsesCompactMode | string
  compact_mode_effective?: ResponsesCompactMode | string
  supports_responses?: boolean
  supports_responses_compact?: boolean
  supports_chat?: boolean
  supports_rest_previous_response_id?: boolean
  supports_compaction_item_passthrough?: boolean
  supports_custom_tools?: boolean
  supports_namespace_tools?: boolean
  supports_tool_search?: boolean
  reasoning_context_capability?: 'supported' | 'unsupported' | 'unknown'
  supports_reasoning_context?: boolean
  strips_responses_reasoning_context?: boolean
  strips_responses_encrypted_reasoning?: boolean
  observed?: ResponsesCapabilityObservation
  probe?: ResponsesCapabilityObservation
}

export interface ResponsesCapabilityObservation {
  observed_at?: number
  status_code?: number
  error_code?: string
  reason?: string
}

export interface ResponsesEncryptedReplayObservation {
  status?: 'accepted' | 'rejected' | string
  source?: string
  observed_at?: number
  expires_at?: number
  evidence_count?: number
  model?: string
  reason?: string
}

export interface ChannelEncryptedReasoningReplayCapability {
  capability: 'supported' | 'unsupported' | 'unknown' | string
  source: string
  strip_codex_encrypted_context?: boolean
  upstream_profile?: string
  manual_setting?: boolean
  observation?: ResponsesEncryptedReplayObservation
  observation_effective?: boolean
}

export interface ChannelSkipCount {
  reason: string
  count: number
}

export interface ChannelCapabilityData {
  channel_id: number
  channel_name?: string
  channel_type?: number
  status?: number
  encrypted_reasoning_replay: ChannelEncryptedReasoningReplayCapability
  skip_counts_24h?: ChannelSkipCount[]
  skip_counts_source?: string
}

export interface ChannelCapabilityResponse {
  success: boolean
  message?: string
  data?: ChannelCapabilityData
}

export interface ChannelTestErrorDiagnosis {
  category?: string
  summary?: string
  suggestion?: string
}

export interface ChannelTestRuntimeConfig {
  channel_capability_snapshot?: ChannelCapabilitySnapshot
  error_diagnosis?: ChannelTestErrorDiagnosis
  final_request_path?: string
  final_relay_format?: string
  protocol_strategy?: string
  request_conversion_chain?: string[]
  request_path?: string
  upstream_request_path?: string
}

export interface ChannelBalanceResponse {
  success: boolean
  message?: string
  balance?: number
  balance_unlimited?: boolean
  currency?: string
}

export interface FetchModelsResponse {
  success: boolean
  message?: string
  data?: string[]
}

export interface CopyChannelResponse {
  success: boolean
  message?: string
  data?: {
    id: number
  }
}

// ============================================================================
// Multi-Key Management Types
// ============================================================================

export interface KeyStatus {
  index: number
  status: number // 1: enabled, 2: manual disabled, 3: auto disabled
  disabled_time?: number
  reason?: string
  key_preview?: string
}

export type MultiKeyConfirmAction = {
  type:
    | 'enable'
    | 'disable'
    | 'delete'
    | 'enable-all'
    | 'disable-all'
    | 'delete-disabled'
  keyIndex?: number
}

export interface MultiKeyStatusResponse {
  success: boolean
  message?: string
  data?: {
    keys: KeyStatus[]
    total: number
    page: number
    page_size: number
    total_pages: number
    enabled_count: number
    manual_disabled_count: number
    auto_disabled_count: number
  }
}

// ============================================================================
// API Request Parameters
// ============================================================================

export type ChannelSortBy =
  | 'id'
  | 'name'
  | 'priority'
  | 'pin_order'
  | 'balance'
  | 'response_time'
  | 'test_time'

export type ChannelSortOrder = 'asc' | 'desc'

export interface GetChannelsParams {
  p?: number
  page_size?: number
  status?: string // 'enabled', 'disabled', or empty for all
  type?: number
  group?: string
  id_sort?: boolean
  tag_mode?: boolean
  sort_by?: ChannelSortBy
  sort_order?: ChannelSortOrder
}

export interface SearchChannelsParams {
  keyword?: string
  group?: string
  model?: string
  status?: string
  type?: number
  id_sort?: boolean
  tag_mode?: boolean
  sort_by?: ChannelSortBy
  sort_order?: ChannelSortOrder
  p?: number
  page_size?: number
}

export interface ChannelTestParams {
  test_model?: string
}

export interface CopyChannelParams {
  suffix?: string
  reset_balance?: boolean
}

export interface MultiKeyManageParams {
  channel_id: number
  action:
    | 'get_key_status'
    | 'disable_key'
    | 'enable_key'
    | 'enable_all_keys'
    | 'disable_all_keys'
    | 'delete_key'
    | 'delete_disabled_keys'
  key_index?: number
  page?: number
  page_size?: number
  status?: number // 1=enabled, 2=manual_disabled, 3=auto_disabled
}

export interface BatchDeleteParams {
  ids: number[]
}

export interface BatchSetTagParams {
  ids: number[]
  tag: string | null
}

export interface TagOperationParams {
  tag: string
  new_tag?: string
  priority?: number
  weight?: number
  max_concurrency?: number
  model_mapping?: string
  models?: string
  groups?: string
}

// ============================================================================
// Form Data Types
// ============================================================================

export interface ChannelFormData {
  name: string
  type: number
  base_url: string
  key: string
  openai_organization?: string
  models: string
  group: string
  model_mapping?: string
  priority?: number
  weight?: number
  max_concurrency?: number
  test_model?: string
  auto_ban?: number
  status: number
  status_code_mapping?: string
  tag?: string
  remark?: string
  setting?: string
  param_override?: string
  header_override?: string
  settings?: string
  other?: string
  // Multi-key specific
  multi_key_mode?: 'single' | 'batch' | 'multi_to_single'
  multi_key_type?: 'random' | 'polling'
  batch_add_set_key_prefix_2_name?: boolean
}

// ============================================================================
// Add Channel Request (special structure)
// ============================================================================

export interface AddChannelRequest {
  mode: 'single' | 'batch' | 'multi_to_single'
  multi_key_mode?: 'random' | 'polling'
  batch_add_set_key_prefix_2_name?: boolean
  channel: Partial<Channel>
}
