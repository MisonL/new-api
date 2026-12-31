import { z } from 'zod'
import { CHANNEL_STATUS, MODEL_FETCHABLE_TYPES } from '../constants'
import type {
  Channel,
  ResponsesCompactMode,
  ResponsesUpstreamProfile,
} from '../types'
import {
  CLAUDE_USAGE_CACHE_SCOPE_CACHE_READ,
  CLAUDE_USAGE_CACHE_SCOPE_CACHE_READ_AND_CREATION,
  CLAUDE_USAGE_CACHE_SCOPE_UI_DEFAULT,
  type ClaudeUsageCacheScopeOption,
  claudeUsageCacheScopeToSettingsValue,
  claudeUsageCacheScopeToUiValue,
  RESPONSES_COMPACT_AUTO_FALLBACK_RETRY_INTERVAL_HOURS_DEFAULT,
  RESPONSES_COMPACT_MODE_DEFAULT,
  RESPONSES_COMPACT_SUMMARY_FALLBACK_MODELS_DEFAULT,
  RESPONSES_REMOTE_COMPACTION_FIRST_DATA_TIMEOUT_SECONDS_DEFAULT,
  RESPONSES_UPSTREAM_PROFILE_DEFAULT,
  getResponsesCompactModeFromSettings,
  normalizeResponsesCompactAutoFallbackRetryIntervalHours,
  normalizeResponsesCompactMode,
  normalizeResponsesCompactFallbackModels,
  normalizeResponsesRemoteCompactionFirstDataTimeoutSeconds,
  normalizeResponsesUpstreamProfile,
} from './channel-utils'

// ============================================================================
// Form Validation Schema
// ============================================================================

export const channelFormSchema = z.object({
  name: z.string().min(1, 'Channel name is required'),
  type: z.number().min(0, 'Channel type is required'),
  base_url: z.string().optional(),
  key: z.string(),
  openai_organization: z.string().optional(),
  models: z.string().min(1, 'At least one model is required'),
  group: z.array(z.string()).min(1, 'At least one group is required'),
  model_mapping: z.string().optional(),
  priority: z.number().optional(),
  weight: z.number().optional(),
  max_concurrency: z.number().int().min(0).optional(),
  test_model: z.string().optional(),
  auto_ban: z.number().optional(),
  status: z.number(),
  status_code_mapping: z.string().optional(),
  tag: z.string().optional(),
  remark: z
    .string()
    .max(255, 'Remark must be less than 255 characters')
    .optional(),
  setting: z.string().optional(),
  param_override: z.string().optional(),
  header_override: z.string().optional(),
  settings: z.string().optional(),
  other: z.string().optional(),
  // Multi-key options (not sent to backend directly)
  multi_key_mode: z.enum(['single', 'batch', 'multi_to_single']).optional(),
  multi_key_type: z.enum(['random', 'polling']).optional(),
  batch_add_set_key_prefix_2_name: z.boolean().optional(),
  key_mode: z.enum(['append', 'replace']).optional(), // For editing multi-key channels
  // Channel extra settings (stored in setting JSON, not sent directly)
  force_format: z.boolean().optional(),
  thinking_to_content: z.boolean().optional(),
  proxy: z.string().optional(),
  pass_through_body_enabled: z.boolean().optional(),
  repair_tool_history: z.boolean().optional(),
  system_prompt: z.string().optional(),
  system_prompt_override: z.boolean().optional(),
  // Type-specific settings (stored in settings JSON)
  is_enterprise_account: z.boolean().optional(), // OpenRouter specific
  vertex_key_type: z.enum(['json', 'api_key']).optional(), // Vertex AI specific
  aws_key_type: z.enum(['ak_sk', 'api_key']).optional(), // AWS specific
  azure_responses_version: z.string().optional(), // Azure specific
  // Field passthrough controls (stored in settings JSON)
  allow_service_tier: z.boolean().optional(), // OpenAI/Anthropic
  disable_store: z.boolean().optional(), // OpenAI only
  allow_safety_identifier: z.boolean().optional(), // OpenAI only
  allow_include_obfuscation: z.boolean().optional(), // OpenAI: include usage obfuscation
  strip_codex_encrypted_context: z.boolean().optional(), // OpenAI: strip Codex encrypted context
  codex_folded_sse_enabled: z.boolean().optional(), // Codex only: fold reasoning continuation rounds
  responses_upstream_profile: z
    .enum([
      '',
      'official_openai',
      'official_newapi',
      'same_cluster_newapi',
      'trusted_newapi',
      'sub2api_http',
      'sub2api_wsv2',
      'generic_openai',
      'generic_proxy',
      'chat_only_proxy',
    ])
    .optional(),
  responses_compact_mode: z
    .enum(['auto', 'native', 'synthetic_summary', 'disabled'])
    .optional(),
  responses_compact_auto_fallback_retry_interval_hours: z.number().optional(),
  responses_compact_context_fallback: z.boolean().optional(),
  responses_compact_summary_model_fallback: z.boolean().optional(),
  responses_compact_summary_fallback_models: z.string().optional(),
  responses_remote_compaction_first_data_timeout_seconds: z.number().optional(),
  prefer_for_responses_compaction_when_namespace_unsupported: z
    .boolean()
    .optional(),
  allow_inference_geo: z.boolean().optional(), // OpenAI/Anthropic: inference geography
  allow_speed: z.boolean().optional(), // Anthropic: speed mode control
  claude_beta_query: z.boolean().optional(), // Anthropic: beta query passthrough
  // Upstream model update settings (stored in settings JSON)
  upstream_model_update_check_enabled: z.boolean().optional(),
  upstream_model_update_auto_sync_enabled: z.boolean().optional(),
  upstream_model_update_ignored_models: z.string().optional(),
  request_body_limit_max_bytes: z.number().min(0).optional(),
  max_prompt_tokens: z.number().int().min(0).optional(),
  claude_usage_cache_scope: z
    .enum([
      CLAUDE_USAGE_CACHE_SCOPE_UI_DEFAULT,
      CLAUDE_USAGE_CACHE_SCOPE_CACHE_READ,
      CLAUDE_USAGE_CACHE_SCOPE_CACHE_READ_AND_CREATION,
    ])
    .optional(),
})

export type ChannelFormValues = z.infer<typeof channelFormSchema>

// ============================================================================
// Default Form Values
// ============================================================================

export const CHANNEL_FORM_DEFAULT_VALUES: ChannelFormValues = {
  name: '',
  type: 1,
  base_url: '',
  key: '',
  openai_organization: '',
  models: '',
  group: ['default'],
  model_mapping: '',
  priority: 0,
  weight: 0,
  max_concurrency: 0,
  test_model: '',
  auto_ban: 1,
  status: CHANNEL_STATUS.ENABLED,
  status_code_mapping: '',
  tag: '',
  remark: '',
  setting: '',
  param_override: '',
  header_override: '',
  settings: '{}',
  other: '',
  multi_key_mode: 'single',
  multi_key_type: 'random',
  batch_add_set_key_prefix_2_name: false,
  key_mode: 'append',
  // Channel extra settings
  force_format: false,
  thinking_to_content: false,
  proxy: '',
  pass_through_body_enabled: false,
  repair_tool_history: false,
  system_prompt: '',
  system_prompt_override: false,
  // Type-specific settings
  is_enterprise_account: false,
  vertex_key_type: 'json',
  aws_key_type: 'ak_sk',
  azure_responses_version: '',
  // Field passthrough controls
  allow_service_tier: false,
  disable_store: false,
  allow_safety_identifier: false,
  allow_include_obfuscation: false,
  strip_codex_encrypted_context: false,
  codex_folded_sse_enabled: false,
  responses_upstream_profile: RESPONSES_UPSTREAM_PROFILE_DEFAULT,
  responses_compact_mode: RESPONSES_COMPACT_MODE_DEFAULT,
  responses_compact_auto_fallback_retry_interval_hours:
    RESPONSES_COMPACT_AUTO_FALLBACK_RETRY_INTERVAL_HOURS_DEFAULT,
  responses_compact_context_fallback: true,
  responses_compact_summary_model_fallback: true,
  responses_compact_summary_fallback_models:
    RESPONSES_COMPACT_SUMMARY_FALLBACK_MODELS_DEFAULT.join(','),
  responses_remote_compaction_first_data_timeout_seconds:
    RESPONSES_REMOTE_COMPACTION_FIRST_DATA_TIMEOUT_SECONDS_DEFAULT,
  prefer_for_responses_compaction_when_namespace_unsupported: true,
  allow_inference_geo: false,
  allow_speed: false,
  claude_beta_query: false,
  upstream_model_update_check_enabled: false,
  upstream_model_update_auto_sync_enabled: false,
  upstream_model_update_ignored_models: '',
  request_body_limit_max_bytes: 0,
  max_prompt_tokens: 0,
  claude_usage_cache_scope: CLAUDE_USAGE_CACHE_SCOPE_UI_DEFAULT,
}

type ChannelSubmitDirtyFields = Partial<
  Record<keyof ChannelFormValues, unknown>
>

const HIDDEN_SUBMIT_STATE_FIELDS = [
  'settings',
  'param_override',
  'header_override',
  'status_code_mapping',
] as const satisfies ReadonlyArray<keyof ChannelFormValues>

function isEmptyHiddenSubmitValue(value: unknown): boolean {
  if (value == null) return true
  if (typeof value !== 'string') return false

  const trimmed = value.trim()
  return trimmed === '' || trimmed === '{}'
}

function isSubmitFieldDirty(
  dirtyFields: ChannelSubmitDirtyFields | undefined,
  field: keyof ChannelFormValues
): boolean {
  return dirtyFields?.[field] === true
}

export function mergeChannelSubmitFormValues(
  formValues: ChannelFormValues,
  persistedValues: Partial<ChannelFormValues> | undefined,
  dirtyFields?: ChannelSubmitDirtyFields
): ChannelFormValues {
  if (!persistedValues) return formValues

  const merged = { ...persistedValues, ...formValues } as ChannelFormValues
  const mutableMerged = merged as Record<keyof ChannelFormValues, unknown>

  for (const field of HIDDEN_SUBMIT_STATE_FIELDS) {
    const persistedValue = persistedValues[field]
    if (
      persistedValue == null ||
      isSubmitFieldDirty(dirtyFields, field) ||
      !isEmptyHiddenSubmitValue(formValues[field])
    ) {
      continue
    }

    mutableMerged[field] = persistedValue
  }

  return merged
}

// ============================================================================
// Transform Functions
// ============================================================================

/**
 * Transform Channel from API to Form default values
 */
export function transformChannelToFormDefaults(
  channel: Channel
): ChannelFormValues {
  // Parse channel extra settings from setting field
  let extraSettings = {
    force_format: false,
    thinking_to_content: false,
    proxy: '',
    pass_through_body_enabled: false,
    repair_tool_history: false,
    system_prompt: '',
    system_prompt_override: false,
  }

  if (channel.setting) {
    try {
      const parsed = JSON.parse(channel.setting)
      extraSettings = {
        force_format: parsed.force_format || false,
        thinking_to_content: parsed.thinking_to_content || false,
        proxy: parsed.proxy || '',
        pass_through_body_enabled: parsed.pass_through_body_enabled || false,
        repair_tool_history: parsed.repair_tool_history || false,
        system_prompt: parsed.system_prompt || '',
        system_prompt_override: parsed.system_prompt_override || false,
      }
    } catch (error) {
      // eslint-disable-next-line no-console
      console.error('Failed to parse channel setting:', error)
    }
  }

  // Parse type-specific settings from settings field
  let vertexKeyType: 'json' | 'api_key' = 'json'
  let azureResponsesVersion = ''
  let isEnterpriseAccount = false
  let awsKeyType: 'ak_sk' | 'api_key' = 'ak_sk'
  let allowServiceTier = false
  let disableStore = false
  let allowSafetyIdentifier = false
  let allowIncludeObfuscation = false
  let stripCodexEncryptedContext = false
  let codexFoldedSSEEnabled = false
  let responsesUpstreamProfile: ResponsesUpstreamProfile =
    RESPONSES_UPSTREAM_PROFILE_DEFAULT
  let responsesCompactMode: ResponsesCompactMode =
    RESPONSES_COMPACT_MODE_DEFAULT
  let responsesCompactAutoFallbackRetryIntervalHours =
    RESPONSES_COMPACT_AUTO_FALLBACK_RETRY_INTERVAL_HOURS_DEFAULT
  let responsesCompactContextFallback = true
  let responsesCompactSummaryModelFallback = true
  let responsesCompactSummaryFallbackModels =
    RESPONSES_COMPACT_SUMMARY_FALLBACK_MODELS_DEFAULT.join(',')
  let responsesRemoteCompactionFirstDataTimeoutSeconds =
    RESPONSES_REMOTE_COMPACTION_FIRST_DATA_TIMEOUT_SECONDS_DEFAULT
  let preferForResponsesCompactionWhenNamespaceUnsupported = true
  let allowInferenceGeo = false
  let allowSpeed = false
  let claudeBetaQuery = false
  let upstreamModelUpdateCheckEnabled = false
  let upstreamModelUpdateAutoSyncEnabled = false
  let upstreamModelUpdateIgnoredModels = ''
  let requestBodyLimitMaxBytes = 0
  let maxPromptTokens = 0
  let claudeUsageCacheScope: ClaudeUsageCacheScopeOption =
    CLAUDE_USAGE_CACHE_SCOPE_UI_DEFAULT

  if (channel.settings) {
    try {
      const parsed = JSON.parse(channel.settings)
      vertexKeyType = parsed.vertex_key_type || 'json'
      azureResponsesVersion = parsed.azure_responses_version || ''
      isEnterpriseAccount = parsed.openrouter_enterprise === true
      awsKeyType = parsed.aws_key_type || 'ak_sk'
      allowServiceTier = parsed.allow_service_tier === true
      disableStore = parsed.disable_store === true
      allowSafetyIdentifier = parsed.allow_safety_identifier === true
      allowIncludeObfuscation = parsed.allow_include_obfuscation === true
      responsesUpstreamProfile = normalizeResponsesUpstreamProfile(
        parsed.responses_upstream_profile
      )
      stripCodexEncryptedContext = parsed.strip_codex_encrypted_context === true
      maxPromptTokens = Math.max(
        0,
        Math.trunc(Number(parsed.max_prompt_tokens || 0)) || 0
      )
      claudeUsageCacheScope = claudeUsageCacheScopeToUiValue(
        parsed.claude_usage_cache_scope
      )
      codexFoldedSSEEnabled =
        channel.type === 57 && parsed.codex_folded_sse_enabled === true
      responsesCompactMode = getResponsesCompactModeFromSettings({
        responses_compact_mode: normalizeResponsesCompactMode(
          parsed.responses_compact_mode
        ),
        responses_upstream_profile: responsesUpstreamProfile,
      })
      responsesCompactAutoFallbackRetryIntervalHours =
        normalizeResponsesCompactAutoFallbackRetryIntervalHours(
          parsed.responses_compact_auto_fallback_retry_interval_hours
        )
      responsesCompactContextFallback =
        parsed.responses_compact_context_fallback !== false
      responsesCompactSummaryModelFallback =
        parsed.responses_compact_summary_model_fallback !== false
      responsesCompactSummaryFallbackModels =
        normalizeResponsesCompactFallbackModels(
          parsed.responses_compact_summary_fallback_models
        ).join(',')
      responsesRemoteCompactionFirstDataTimeoutSeconds =
        normalizeResponsesRemoteCompactionFirstDataTimeoutSeconds(
          parsed.responses_remote_compaction_first_data_timeout_seconds
        )
      preferForResponsesCompactionWhenNamespaceUnsupported =
        parsed.prefer_for_responses_compaction_when_namespace_unsupported !==
        false
      allowInferenceGeo = parsed.allow_inference_geo === true
      allowSpeed = parsed.allow_speed === true
      claudeBetaQuery = parsed.claude_beta_query === true
      upstreamModelUpdateCheckEnabled =
        parsed.upstream_model_update_check_enabled === true
      upstreamModelUpdateAutoSyncEnabled =
        parsed.upstream_model_update_auto_sync_enabled === true
      upstreamModelUpdateIgnoredModels = Array.isArray(
        parsed.upstream_model_update_ignored_models
      )
        ? parsed.upstream_model_update_ignored_models.join(',')
        : ''
      const requestBodyLimit = parsed.request_body_limit
      requestBodyLimitMaxBytes =
        requestBodyLimit &&
        typeof requestBodyLimit === 'object' &&
        Number.isFinite(Number(requestBodyLimit.max_bytes))
          ? Math.max(0, Math.trunc(Number(requestBodyLimit.max_bytes)))
          : 0
    } catch (error) {
      // eslint-disable-next-line no-console
      console.error('Failed to parse channel settings:', error)
    }
  }

  return {
    name: channel.name || '',
    type: channel.type,
    base_url: channel.base_url || '',
    key: '', // Never populate key from backend for security
    openai_organization: channel.openai_organization || '',
    models: channel.models || '',
    group: parseGroups(channel.group || 'default'),
    model_mapping: channel.model_mapping || '',
    priority: channel.priority || 0,
    weight: channel.weight || 0,
    max_concurrency: channel.max_concurrency ?? 0,
    test_model: channel.test_model || '',
    auto_ban: channel.auto_ban ?? 1,
    status: channel.status,
    status_code_mapping: channel.status_code_mapping || '',
    tag: channel.tag || '',
    remark: channel.remark || '',
    setting: channel.setting || '',
    param_override: channel.param_override || '',
    header_override: channel.header_override || '',
    settings: channel.settings || '{}',
    other: channel.other || '',
    multi_key_mode: 'single',
    multi_key_type: channel.channel_info.multi_key_mode || 'random',
    batch_add_set_key_prefix_2_name: false,
    key_mode: 'append', // Default to append mode for editing multi-key channels
    // Channel extra settings
    ...extraSettings,
    // Type-specific settings
    is_enterprise_account: isEnterpriseAccount,
    vertex_key_type: vertexKeyType,
    azure_responses_version: azureResponsesVersion,
    aws_key_type: awsKeyType,
    allow_service_tier: allowServiceTier,
    disable_store: disableStore,
    allow_include_obfuscation: allowIncludeObfuscation,
    allow_inference_geo: allowInferenceGeo,
    allow_speed: allowSpeed,
    claude_beta_query: claudeBetaQuery,
    allow_safety_identifier: allowSafetyIdentifier,
    strip_codex_encrypted_context: stripCodexEncryptedContext,
    codex_folded_sse_enabled: codexFoldedSSEEnabled,
    responses_upstream_profile: responsesUpstreamProfile,
    responses_compact_mode: responsesCompactMode,
    responses_compact_auto_fallback_retry_interval_hours:
      responsesCompactAutoFallbackRetryIntervalHours,
    responses_compact_context_fallback: responsesCompactContextFallback,
    responses_compact_summary_model_fallback:
      responsesCompactSummaryModelFallback,
    responses_compact_summary_fallback_models:
      responsesCompactSummaryFallbackModels,
    responses_remote_compaction_first_data_timeout_seconds:
      responsesRemoteCompactionFirstDataTimeoutSeconds,
    prefer_for_responses_compaction_when_namespace_unsupported:
      preferForResponsesCompactionWhenNamespaceUnsupported,
    upstream_model_update_check_enabled: upstreamModelUpdateCheckEnabled,
    upstream_model_update_auto_sync_enabled: upstreamModelUpdateAutoSyncEnabled,
    upstream_model_update_ignored_models: upstreamModelUpdateIgnoredModels,
    request_body_limit_max_bytes: requestBodyLimitMaxBytes,
    max_prompt_tokens: maxPromptTokens,
    claude_usage_cache_scope: claudeUsageCacheScope,
  }
}

/**
 * Build the setting JSON string from form extra settings
 */
function buildSettingJSON(formData: ChannelFormValues): string {
  const settingObj = {
    force_format: formData.force_format || false,
    thinking_to_content: formData.thinking_to_content || false,
    proxy: formData.proxy || '',
    pass_through_body_enabled: formData.pass_through_body_enabled || false,
    repair_tool_history: formData.repair_tool_history || false,
    system_prompt: formData.system_prompt || '',
    system_prompt_override: formData.system_prompt_override || false,
  }
  return JSON.stringify(settingObj)
}

/**
 * Build the settings JSON string (for type-specific config like vertex_key_type)
 */
function buildSettingsJSON(formData: ChannelFormValues): string {
  let settingsObj: Record<string, unknown> = {}

  // Try to parse existing settings first
  if (formData.settings && formData.settings !== '{}') {
    try {
      settingsObj = JSON.parse(formData.settings)
    } catch (error) {
      // eslint-disable-next-line no-console
      console.error('Failed to parse existing settings:', error)
    }
  }

  // Add vertex_key_type for Vertex AI channels (type 41)
  if (formData.type === 41) {
    settingsObj.vertex_key_type = formData.vertex_key_type || 'json'
  } else if ('vertex_key_type' in settingsObj) {
    delete settingsObj.vertex_key_type
  }

  // Add azure_responses_version for Azure channels (type 3)
  if (formData.type === 3 && formData.azure_responses_version) {
    settingsObj.azure_responses_version = formData.azure_responses_version
  } else if ('azure_responses_version' in settingsObj) {
    delete settingsObj.azure_responses_version
  }

  // Add enterprise account setting for OpenRouter (type 20)
  if (formData.type === 20) {
    settingsObj.openrouter_enterprise = formData.is_enterprise_account === true
  } else if ('openrouter_enterprise' in settingsObj) {
    delete settingsObj.openrouter_enterprise
  }

  // Add aws_key_type for AWS channels (type 33)
  if (formData.type === 33) {
    settingsObj.aws_key_type = formData.aws_key_type || 'ak_sk'
  } else if ('aws_key_type' in settingsObj) {
    delete settingsObj.aws_key_type
  }

  // Field passthrough controls:
  // - OpenAI (type 1) and Anthropic (type 14): allow_service_tier
  // - OpenAI and Azure: strip_codex_encrypted_context
  // - OpenAI only: disable_store, allow_safety_identifier
  if (formData.type === 1 || formData.type === 14) {
    settingsObj.allow_service_tier = formData.allow_service_tier === true
  } else if ('allow_service_tier' in settingsObj) {
    delete settingsObj.allow_service_tier
  }

  if (formData.type === 1 || formData.type === 3 || formData.type === 57) {
    settingsObj.strip_codex_encrypted_context =
      formData.strip_codex_encrypted_context === true
  } else if ('strip_codex_encrypted_context' in settingsObj) {
    delete settingsObj.strip_codex_encrypted_context
  }

  if (formData.type === 1) {
    const upstreamProfile = normalizeResponsesUpstreamProfile(
      formData.responses_upstream_profile
    )
    if (upstreamProfile) {
      settingsObj.responses_upstream_profile = upstreamProfile
    } else {
      delete settingsObj.responses_upstream_profile
    }
  } else if ('responses_upstream_profile' in settingsObj) {
    delete settingsObj.responses_upstream_profile
  }

  if (formData.type === 1) {
    const previousResponsesCompactMode = normalizeResponsesCompactMode(
      settingsObj.responses_compact_mode
    )
    const nextResponsesCompactMode = normalizeResponsesCompactMode(
      formData.responses_compact_mode
    )
    settingsObj.responses_compact_mode = nextResponsesCompactMode
    settingsObj.responses_compact_auto_fallback_retry_interval_hours =
      normalizeResponsesCompactAutoFallbackRetryIntervalHours(
        formData.responses_compact_auto_fallback_retry_interval_hours
      )
    settingsObj.responses_compact_context_fallback =
      formData.responses_compact_context_fallback !== false
    settingsObj.responses_compact_summary_model_fallback =
      formData.responses_compact_summary_model_fallback !== false
    settingsObj.responses_compact_summary_fallback_models =
      normalizeResponsesCompactFallbackModels(
        String(formData.responses_compact_summary_fallback_models || '')
          .split(',')
          .map((model) => model.trim())
          .filter(Boolean)
      )
    settingsObj.responses_remote_compaction_first_data_timeout_seconds =
      normalizeResponsesRemoteCompactionFirstDataTimeoutSeconds(
        formData.responses_remote_compaction_first_data_timeout_seconds
      )
    settingsObj.prefer_for_responses_compaction_when_namespace_unsupported =
      formData.prefer_for_responses_compaction_when_namespace_unsupported !==
      false
    if (previousResponsesCompactMode !== nextResponsesCompactMode) {
      delete settingsObj.responses_compact_auto_fallback_date
      delete settingsObj.responses_compact_auto_fallback_at
      delete settingsObj.responses_compact_auto_fallback_reason
    }
  } else {
    settingsObj.responses_compact_mode = RESPONSES_COMPACT_MODE_DEFAULT
    delete settingsObj.responses_compact_auto_fallback_date
    delete settingsObj.responses_compact_auto_fallback_at
    delete settingsObj.responses_compact_auto_fallback_reason
    delete settingsObj.responses_compact_auto_fallback_retry_interval_hours
    delete settingsObj.responses_compact_context_fallback
    delete settingsObj.responses_compact_summary_model_fallback
    delete settingsObj.responses_compact_summary_fallback_models
    delete settingsObj.responses_remote_compaction_first_data_timeout_seconds
    delete settingsObj.prefer_for_responses_compaction_when_namespace_unsupported
  }

  if (formData.type === 57) {
    settingsObj.codex_folded_sse_enabled =
      formData.codex_folded_sse_enabled === true
  } else if ('codex_folded_sse_enabled' in settingsObj) {
    delete settingsObj.codex_folded_sse_enabled
  }

  if (formData.type === 1) {
    settingsObj.disable_store = formData.disable_store === true
    settingsObj.allow_safety_identifier =
      formData.allow_safety_identifier === true
    settingsObj.allow_include_obfuscation =
      formData.allow_include_obfuscation === true
    settingsObj.allow_inference_geo = formData.allow_inference_geo === true
  } else {
    if ('disable_store' in settingsObj) delete settingsObj.disable_store
    if ('allow_safety_identifier' in settingsObj)
      delete settingsObj.allow_safety_identifier
    if ('allow_include_obfuscation' in settingsObj)
      delete settingsObj.allow_include_obfuscation
    if (formData.type !== 14 && 'allow_inference_geo' in settingsObj)
      delete settingsObj.allow_inference_geo
  }

  // Anthropic (type 14): claude_beta_query, allow_inference_geo, allow_speed
  if (formData.type === 14) {
    settingsObj.allow_inference_geo = formData.allow_inference_geo === true
    settingsObj.allow_speed = formData.allow_speed === true
    settingsObj.claude_beta_query = formData.claude_beta_query === true
  } else {
    if ('allow_speed' in settingsObj) delete settingsObj.allow_speed
    if ('claude_beta_query' in settingsObj) delete settingsObj.claude_beta_query
  }

  // Upstream model update settings (for model-fetchable channel types)
  if (MODEL_FETCHABLE_TYPES.has(formData.type)) {
    settingsObj.upstream_model_update_check_enabled =
      formData.upstream_model_update_check_enabled === true
    settingsObj.upstream_model_update_auto_sync_enabled =
      settingsObj.upstream_model_update_check_enabled === true &&
      formData.upstream_model_update_auto_sync_enabled === true
    settingsObj.upstream_model_update_ignored_models = Array.from(
      new Set(
        String(formData.upstream_model_update_ignored_models || '')
          .split(',')
          .map((model) => model.trim())
          .filter(Boolean)
      )
    )
    if (
      !Array.isArray(settingsObj.upstream_model_update_last_detected_models) ||
      settingsObj.upstream_model_update_check_enabled !== true
    ) {
      settingsObj.upstream_model_update_last_detected_models = []
    }
    if (typeof settingsObj.upstream_model_update_last_check_time !== 'number') {
      settingsObj.upstream_model_update_last_check_time = 0
    }
  }

  const maxPromptTokens = Math.trunc(Number(formData.max_prompt_tokens || 0))
  if (Number.isFinite(maxPromptTokens) && maxPromptTokens > 0) {
    settingsObj.max_prompt_tokens = maxPromptTokens
  } else if ('max_prompt_tokens' in settingsObj) {
    delete settingsObj.max_prompt_tokens
  }

  // 渠道声明的缓存口径：哨兵值不落库，回到「不判重」时删键，保持后端默认形状。
  const claudeUsageCacheScopeValue = claudeUsageCacheScopeToSettingsValue(
    formData.claude_usage_cache_scope
  )
  if (claudeUsageCacheScopeValue) {
    settingsObj.claude_usage_cache_scope = claudeUsageCacheScopeValue
  } else if ('claude_usage_cache_scope' in settingsObj) {
    delete settingsObj.claude_usage_cache_scope
  }

  const requestBodyLimitMaxBytes = Math.trunc(
    Number(formData.request_body_limit_max_bytes || 0)
  )
  if (
    Number.isFinite(requestBodyLimitMaxBytes) &&
    requestBodyLimitMaxBytes > 0
  ) {
    const currentLimit =
      settingsObj.request_body_limit &&
      typeof settingsObj.request_body_limit === 'object' &&
      !Array.isArray(settingsObj.request_body_limit)
        ? (settingsObj.request_body_limit as Record<string, unknown>)
        : {}
    const valueChanged =
      Number(currentLimit.max_bytes) !== requestBodyLimitMaxBytes
    settingsObj.request_body_limit = {
      ...currentLimit,
      max_bytes: requestBodyLimitMaxBytes,
      observed_at:
        !valueChanged && typeof currentLimit.observed_at === 'number'
          ? currentLimit.observed_at
          : Math.floor(Date.now() / 1000),
      source:
        !valueChanged &&
        typeof currentLimit.source === 'string' &&
        currentLimit.source.trim()
          ? currentLimit.source
          : 'manual',
      reason:
        !valueChanged &&
        typeof currentLimit.reason === 'string' &&
        currentLimit.reason.trim()
          ? currentLimit.reason
          : 'manual override',
    }
  } else if ('request_body_limit' in settingsObj) {
    delete settingsObj.request_body_limit
  }

  return JSON.stringify(settingsObj)
}

/**
 * Transform form data to API payload for creating channel
 */
export function transformFormDataToCreatePayload(formData: ChannelFormValues): {
  mode: 'single' | 'batch' | 'multi_to_single'
  multi_key_mode?: 'random' | 'polling'
  batch_add_set_key_prefix_2_name?: boolean
  channel: Partial<Channel>
} {
  const mode = formData.multi_key_mode || 'single'

  const channel: Partial<Channel> = {
    name: formData.name,
    type: formData.type,
    base_url: formData.base_url || null,
    key: formData.key,
    openai_organization: formData.openai_organization || null,
    models: formData.models,
    group: formatGroups(formData.group),
    model_mapping: formData.model_mapping || null,
    priority: formData.priority ?? 0,
    weight: formData.weight ?? 0,
    max_concurrency: formData.max_concurrency ?? 0,
    test_model: formData.test_model || null,
    auto_ban: formData.auto_ban ?? 1,
    status: formData.status,
    status_code_mapping: formData.status_code_mapping || null,
    tag: formData.tag || null,
    remark: formData.remark || '',
    setting: buildSettingJSON(formData),
    param_override: formData.param_override || null,
    header_override: formData.header_override || null,
    settings: buildSettingsJSON(formData),
    other: formData.other || '',
  }

  // Clean up empty strings to null for optional fields
  Object.keys(channel).forEach((key) => {
    if (channel[key as keyof typeof channel] === '') {
      ;(channel as Record<string, unknown>)[key] = null
    }
  })

  return {
    mode,
    multi_key_mode:
      mode === 'multi_to_single' ? formData.multi_key_type : undefined,
    batch_add_set_key_prefix_2_name:
      mode === 'batch' ? formData.batch_add_set_key_prefix_2_name : undefined,
    channel,
  }
}

/**
 * Transform form data to API payload for updating channel
 */
// The drawer's `settings` field carries the channel's settings JSON snapshot.
// After the capability endpoint clears the machine-written encrypted-replay
// observation, the snapshot must drop the stale observation too; otherwise the
// next save would echo it back to the server and resurrect the cleared
// evidence.
export function clearEncryptedReplayObservationInSettings(
  settingsJson?: string
): string | undefined {
  if (!settingsJson) {
    return settingsJson
  }
  let settingsObj: Record<string, unknown>
  try {
    settingsObj = JSON.parse(settingsJson)
  } catch {
    return settingsJson
  }
  const registry = settingsObj?.responses_capability_registry
  if (!registry || typeof registry !== 'object') {
    return settingsJson
  }
  delete (registry as Record<string, unknown>).encrypted_replay
  return JSON.stringify(settingsObj)
}

export function transformFormDataToUpdatePayload(
  formData: ChannelFormValues,
  channelId: number
): Partial<Channel> {
  const payload: Partial<Channel> = {
    id: channelId,
    name: formData.name,
    type: formData.type,
    base_url: formData.base_url || null,
    openai_organization: formData.openai_organization || null,
    models: formData.models,
    group: formatGroups(formData.group),
    model_mapping: formData.model_mapping || null,
    priority: formData.priority ?? 0,
    weight: formData.weight ?? 0,
    max_concurrency: formData.max_concurrency ?? 0,
    test_model: formData.test_model || null,
    auto_ban: formData.auto_ban ?? 1,
    status: formData.status,
    status_code_mapping: formData.status_code_mapping || null,
    tag: formData.tag || null,
    remark: formData.remark || '',
    setting: buildSettingJSON(formData),
    param_override: formData.param_override || null,
    header_override: formData.header_override || null,
    settings: buildSettingsJSON(formData),
    other: formData.other || '',
  }

  // Only include key if it was changed (not empty)
  if (formData.key && formData.key.trim()) {
    payload.key = formData.key
  }

  // Clean up empty strings to null for optional fields
  Object.keys(payload).forEach((key) => {
    if (payload[key as keyof typeof payload] === '') {
      ;(payload as Record<string, unknown>)[key] = null
    }
  })

  // Send explicit empty strings for nullable fields so GORM updates can clear them.
  payload.base_url = formData.base_url || ''
  payload.openai_organization = formData.openai_organization || ''
  payload.test_model = formData.test_model || ''
  payload.tag = formData.tag || ''
  payload.remark = formData.remark || ''
  payload.model_mapping = formData.model_mapping || ''
  payload.status_code_mapping = formData.status_code_mapping || ''
  payload.param_override = formData.param_override || ''
  payload.header_override = formData.header_override || ''

  return payload
}

// ============================================================================
// Validation Helpers
// ============================================================================

/**
 * Validate JSON string
 */
export function validateJSON(value: string): boolean {
  if (!value || value.trim() === '') return true
  try {
    JSON.parse(value)
    return true
  } catch {
    return false
  }
}

/**
 * Validate model mapping format
 */
export function validateModelMapping(value: string): boolean {
  if (!value || value.trim() === '') return true
  return validateJSON(value)
}

/**
 * Parse models string to array
 */
export function parseModels(models: string): string[] {
  if (!models) return []
  return models
    .split(',')
    .map((m) => m.trim())
    .filter((m) => m.length > 0)
}

/**
 * Parse groups string to array
 */
export function parseGroups(groups: string): string[] {
  if (!groups) return []
  return groups
    .split(',')
    .map((g) => g.trim())
    .filter((g) => g.length > 0)
}

/**
 * Format models array to string
 */
export function formatModels(models: string[]): string {
  return models.join(',')
}

/**
 * Format groups array to string
 */
export function formatGroups(groups: string[]): string {
  return groups.join(',')
}
