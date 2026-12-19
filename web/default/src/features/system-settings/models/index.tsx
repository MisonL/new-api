import { SettingsPage } from '../components/settings-page'
import type { ModelSettings } from '../types'
import {
  MODELS_DEFAULT_SECTION,
  getModelsSectionContent,
} from './section-registry.tsx'

const defaultModelSettings: ModelSettings = {
  'global.pass_through_request_enabled': false,
  'global.thinking_model_blacklist': '[]',
  'global.effort_tail_model_ids': '[]',
  'global.chat_completions_to_responses_policy': '{}',
  'global.request_body_limit_policy': '{}',
  'general_setting.ping_interval_enabled': false,
  'general_setting.ping_interval_seconds': 60,
  'gemini.safety_settings': '',
  'gemini.version_settings': '',
  'gemini.supported_imagine_models': '',
  'gemini.thinking_adapter_enabled': false,
  'gemini.thinking_adapter_budget_tokens_percentage': 0.6,
  'gemini.function_call_thought_signature_enabled': true,
  'gemini.remove_function_response_id_enabled': true,
  'claude.model_headers_settings': '',
  'claude.default_max_tokens': '',
  'claude.thinking_adapter_enabled': true,
  'claude.thinking_adapter_budget_tokens_percentage': 0.8,
  'grok.violation_deduction_enabled': true,
  'grok.violation_deduction_amount': 0.05,
  ModelPrice: '',
  ModelRatio: '',
  CacheRatio: '',
  CreateCacheRatio: '',
  CompletionRatio: '',
  ImageRatio: '',
  AudioRatio: '',
  AudioCompletionRatio: '',
  ExposeRatioEnabled: false,
  'billing_setting.billing_mode': '{}',
  'billing_setting.billing_expr': '{}',
  'tool_price_setting.prices': '{}',
  TopupGroupRatio: '',
  GroupRatio: '',
  UserUsableGroups: '',
  GroupGroupRatio: '',
  AutoGroups: '',
  DefaultUseAutoGroup: false,
  'group_ratio_setting.group_special_usable_group': '{}',
  'search_setting.enabled': false,
  'search_setting.enable_search_api': false,
  'search_setting.enable_video_search': false,
  'search_setting.allow_fetch': false,
  'search_setting.enable_coding_endpoints': false,
  'search_setting.enable_worker_endpoints': false,
  'search_setting.enable_codex_standalone': false,
  'search_setting.enable_anthropic_sidecar': false,
  'search_setting.provider': 'searxng',
  'search_setting.provider_order': [],
  'search_setting.disabled_providers': [],
  'search_setting.explicit_engine_allowlist': [],
  'search_setting.platforms': [],
  'search_setting.fallback_on': [
    'quota',
    'auth',
    'bot-wall',
    'transient',
    'invalid-response',
    'unknown',
  ],
  'search_setting.language': 'zh',
  'search_setting.max_results': 8,
  'search_setting.timeout_ms': 30000,
  'search_setting.total_timeout_ms': 30000,
  'search_setting.multi_max_engines': 3,
  'search_setting.billing_tool_name': 'web_search',
  'search_setting.unmatched_tool_policy': 'reject',
  'search_setting.cache_enabled': false,
  'search_setting.cache_ttl_minutes': 5,
  'search_setting.fetch_allow_private': false,
  'search_setting.fetch_cookie_enabled': false,
  'search_setting.fetch_cookie_groups': [],
  'search_setting.fetch_timeout_ms': 15000,
  'search_setting.max_fetch_chars': 20000,
  'search_setting.fetch_user_agent': '',
  'search_setting.fetch_referer': '',
  'search_setting.fetch_cookie_map_env': '',
  'search_setting.providers': '{}',
}

export function ModelSettings() {
  return (
    <SettingsPage
      routePath='/_authenticated/system-settings/models/$section'
      defaultSettings={defaultModelSettings}
      defaultSection={MODELS_DEFAULT_SECTION}
      getSectionContent={getModelsSectionContent}
    />
  )
}
