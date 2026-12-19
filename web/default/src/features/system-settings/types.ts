export type SystemOption = {
  key: string
  value: string
}

export type SystemOptionKey = string

export type SystemOptionsResponse = {
  success: boolean
  message: string
  data: SystemOption[]
}

export type UpdateOptionRequest = {
  key: string
  value: string | boolean | number
}

export type UpdateOptionResponse = {
  success: boolean
  message: string
}

export type DeleteLogsResponse = {
  success: boolean
  message: string
  data?: number
}

export type LogRetentionPolicyResult = {
  type: number
  name: string
  retention_days: number
  cutoff: number
  matched: number
  deleted: number
}

export type PayloadRetentionResult = {
  field: string
  retention_days: number
  cutoff: number
  matched: number
  updated: number
}

export type ServerLogRetentionResult = {
  enabled: boolean
  log_dir: string
  matched_files: number
  deleted_files: number
  freed_bytes: number
  failed_files?: string[]
}

export type LogRetentionExecutionResult = {
  preview: boolean
  started_at: number
  finished_at: number
  database_logs: LogRetentionPolicyResult[]
  payloads: PayloadRetentionResult[]
  server_log_files: ServerLogRetentionResult
}

export type LogRetentionExecutionResponse = {
  success: boolean
  message: string
  data?: LogRetentionExecutionResult
}

export type GeneralSettings = {
  'theme.frontend': string
  Notice: string
  SystemName: string
  Logo: string
  Footer: string
  About: string
  HomePageContent: string
  ServerAddress: string
  'legal.user_agreement': string
  'legal.privacy_policy': string
  QuotaForNewUser: number
  PreConsumedQuota: number
  QuotaForInviter: number
  QuotaForInvitee: number
  TopUpLink: string
  'general_setting.docs_link': string
  'quota_setting.enable_free_model_pre_consume': boolean
  QuotaPerUnit: number
  USDExchangeRate: number
  'general_setting.quota_display_type': string
  'general_setting.custom_currency_symbol': string
  'general_setting.custom_currency_exchange_rate': number
  RetryTimes: number
  UpstreamRateLimitRetryLimit: number
  DisplayInCurrencyEnabled: boolean
  DisplayTokenStatEnabled: boolean
  DefaultCollapseSidebar: boolean
  DemoSiteEnabled: boolean
  SelfUseModeEnabled: boolean
  'checkin_setting.enabled': boolean
  'checkin_setting.min_quota': number
  'checkin_setting.max_quota': number
  'channel_affinity_setting.enabled': boolean
  'channel_affinity_setting.switch_on_success': boolean
  'channel_affinity_setting.max_entries': number
  'channel_affinity_setting.default_ttl_seconds': number
  'channel_affinity_setting.rules': string
  'general_setting.channel_health_enabled': boolean
  'general_setting.channel_health_cooldown_seconds': number
  'general_setting.channel_health_probe_lease_seconds': number
}

export type AuthSettings = {
  PasswordLoginEnabled: boolean
  PasswordRegisterEnabled: boolean
  EmailVerificationEnabled: boolean
  RegisterEnabled: boolean
  EmailDomainRestrictionEnabled: boolean
  EmailAliasRestrictionEnabled: boolean
  EmailDomainWhitelist: string
  GitHubOAuthEnabled: boolean
  GitHubClientId: string
  GitHubClientSecret: string
  'discord.enabled': boolean
  'discord.client_id': string
  'discord.client_secret': string
  'oidc.enabled': boolean
  'oidc.client_id': string
  'oidc.client_secret': string
  'oidc.well_known': string
  'oidc.authorization_endpoint': string
  'oidc.token_endpoint': string
  'oidc.user_info_endpoint': string
  TelegramOAuthEnabled: boolean
  TelegramBotToken: string
  TelegramBotName: string
  LinuxDOOAuthEnabled: boolean
  LinuxDOClientId: string
  LinuxDOClientSecret: string
  LinuxDOMinimumTrustLevel: string
  WeChatAuthEnabled: boolean
  WeChatServerAddress: string
  WeChatServerToken: string
  WeChatAccountQRCodeImageURL: string
  TurnstileCheckEnabled: boolean
  TurnstileSiteKey: string
  TurnstileSecretKey: string
  'passkey.enabled': boolean
  'passkey.rp_display_name': string
  'passkey.rp_id': string
  'passkey.origins': string
  'passkey.allow_insecure_origin': boolean
  'passkey.user_verification': 'required' | 'preferred' | 'discouraged'
  'passkey.attachment_preference': '' | 'platform' | 'cross-platform'
}

export type ContentSettings = {
  'console_setting.api_info': string
  'console_setting.announcements': string
  'console_setting.faq': string
  'console_setting.uptime_kuma_groups': string
  'console_setting.api_info_enabled': boolean
  'console_setting.announcements_enabled': boolean
  'console_setting.faq_enabled': boolean
  'console_setting.uptime_kuma_enabled': boolean
  DataExportEnabled: boolean
  DataExportDefaultTime: string
  DataExportInterval: number
  Chats: string
  DrawingEnabled: boolean
  MjNotifyEnabled: boolean
  MjAccountFilterEnabled: boolean
  MjForwardUrlEnabled: boolean
  MjModeClearEnabled: boolean
  MjActionCheckSuccessEnabled: boolean
}

export type IntegrationSettings = {
  SMTPServer: string
  SMTPPort: string
  SMTPAccount: string
  SMTPFrom: string
  SMTPToken: string
  SMTPSSLEnabled: boolean
  SMTPForceAuthLogin: boolean
  WorkerUrl: string
  WorkerValidKey: string
  WorkerAllowHttpImageRequestEnabled: boolean
  ChannelDisableThreshold: string
  QuotaRemindThreshold: string
  AutomaticDisableChannelEnabled: boolean
  AutomaticEnableChannelEnabled: boolean
  AutomaticDisableKeywords: string
  AutomaticDisableStatusCodes: string
  AutomaticRetryStatusCodes: string
  'monitor_setting.auto_test_channel_enabled': boolean
  'monitor_setting.auto_test_channel_minutes': number
  'model_deployment.ionet.api_key': string
  'model_deployment.ionet.enabled': boolean
  PayAddress: string
  EpayId: string
  EpayKey: string
  Price: number
  MinTopUp: number
  CustomCallbackAddress: string
  PayMethods: string
  'payment_setting.amount_options': string
  'payment_setting.amount_discount': string
  StripeApiSecret: string
  StripeWebhookSecret: string
  StripePriceId: string
  StripeUnitPrice: number
  StripeMinTopUp: number
  StripePromotionCodesEnabled: boolean
  CreemApiKey: string
  CreemWebhookSecret: string
  CreemTestMode: boolean
  CreemProducts: string
  WaffoEnabled: boolean
  WaffoApiKey: string
  WaffoPrivateKey: string
  WaffoPublicCert: string
  WaffoSandboxPublicCert: string
  WaffoSandboxApiKey: string
  WaffoSandboxPrivateKey: string
  WaffoSandbox: boolean
  WaffoMerchantId: string
  WaffoCurrency: string
  WaffoUnitPrice: number
  WaffoMinTopUp: number
  WaffoNotifyUrl: string
  WaffoReturnUrl: string
  WaffoPayMethods: string
  WaffoPancakeEnabled: boolean
  WaffoPancakeSandbox: boolean
  WaffoPancakeMerchantID: string
  WaffoPancakePrivateKey: string
  WaffoPancakeWebhookPublicKey: string
  WaffoPancakeWebhookTestKey: string
  WaffoPancakeStoreID: string
  WaffoPancakeProductID: string
  WaffoPancakeReturnURL: string
  WaffoPancakeCurrency: string
  WaffoPancakeUnitPrice: number
  WaffoPancakeMinTopUp: number
}

export type ModelSettings = {
  'global.pass_through_request_enabled': boolean
  'global.thinking_model_blacklist': string
  'global.effort_tail_model_ids': string
  'global.chat_completions_to_responses_policy': string
  'global.request_body_limit_policy': string
  'general_setting.ping_interval_enabled': boolean
  'general_setting.ping_interval_seconds': number
  'gemini.safety_settings': string
  'gemini.version_settings': string
  'gemini.supported_imagine_models': string
  'gemini.thinking_adapter_enabled': boolean
  'gemini.thinking_adapter_budget_tokens_percentage': number
  'gemini.function_call_thought_signature_enabled': boolean
  'gemini.remove_function_response_id_enabled': boolean
  'claude.model_headers_settings': string
  'claude.default_max_tokens': string
  'claude.thinking_adapter_enabled': boolean
  'claude.thinking_adapter_budget_tokens_percentage': number
  'grok.violation_deduction_enabled': boolean
  'grok.violation_deduction_amount': number
  ModelPrice: string
  ModelRatio: string
  CacheRatio: string
  CreateCacheRatio: string
  CompletionRatio: string
  ImageRatio: string
  AudioRatio: string
  AudioCompletionRatio: string
  ExposeRatioEnabled: boolean
  'billing_setting.billing_mode': string
  'billing_setting.billing_expr': string
  'tool_price_setting.prices': string
  TopupGroupRatio: string
  GroupRatio: string
  UserUsableGroups: string
  GroupGroupRatio: string
  AutoGroups: string
  DefaultUseAutoGroup: boolean
  'group_ratio_setting.group_special_usable_group': string
  'search_setting.enabled': boolean
  'search_setting.enable_search_api': boolean
  'search_setting.enable_video_search': boolean
  'search_setting.allow_fetch': boolean
  'search_setting.enable_coding_endpoints': boolean
  'search_setting.enable_worker_endpoints': boolean
  'search_setting.enable_codex_standalone': boolean
  'search_setting.enable_anthropic_sidecar': boolean
  'search_setting.provider': string
  'search_setting.provider_order': string[]
  'search_setting.disabled_providers': string[]
  'search_setting.explicit_engine_allowlist': string[]
  'search_setting.platforms': string[]
  'search_setting.fallback_on': string[]
  'search_setting.language': string
  'search_setting.max_results': number
  'search_setting.timeout_ms': number
  'search_setting.total_timeout_ms': number
  'search_setting.multi_max_engines': number
  'search_setting.billing_tool_name': string
  'search_setting.unmatched_tool_policy': string
  'search_setting.cache_enabled': boolean
  'search_setting.cache_ttl_minutes': number
  'search_setting.fetch_allow_private': boolean
  'search_setting.fetch_cookie_enabled': boolean
  'search_setting.fetch_cookie_groups': string[]
  'search_setting.fetch_timeout_ms': number
  'search_setting.max_fetch_chars': number
  'search_setting.fetch_user_agent': string
  'search_setting.fetch_referer': string
  'search_setting.fetch_cookie_map_env': string
  'search_setting.providers': string
}

export type MaintenanceSettings = {
  Notice: string
  LogConsumeEnabled: boolean
  'log_retention_setting.enabled': boolean
  'log_retention_setting.run_interval_hours': number
  'log_retention_setting.batch_size': number
  'log_retention_setting.max_batches': number
  'log_retention_setting.consume_retention_days': number
  'log_retention_setting.error_retention_days': number
  'log_retention_setting.system_retention_days': number
  'log_retention_setting.manage_retention_days': number
  'log_retention_setting.topup_retention_days': number
  'log_retention_setting.refund_retention_days': number
  'log_retention_setting.unknown_retention_days': number
  'log_retention_setting.request_payload_retention_days': number
  'log_retention_setting.response_payload_retention_days': number
  'log_retention_setting.server_log_cleanup_enabled': boolean
  'log_retention_setting.server_log_keep_files': number
  'log_retention_setting.server_log_keep_days': number
  'log_retention_setting.server_log_max_total_size_mb': number
  HeaderNavModules: string
  SidebarModulesAdmin: string
  'performance_setting.disk_cache_enabled': boolean
  'performance_setting.disk_cache_threshold_mb': number
  'performance_setting.disk_cache_max_size_mb': number
  'performance_setting.disk_cache_path': string
  'performance_setting.monitor_enabled': boolean
  'performance_setting.monitor_cpu_threshold': number
  'performance_setting.monitor_memory_threshold': number
  'performance_setting.monitor_disk_threshold': number
  'perf_metrics_setting.enabled': boolean
  'perf_metrics_setting.flush_interval': number
  'perf_metrics_setting.bucket_time': 'hour' | 'minute' | '5min'
  'perf_metrics_setting.retention_days': number
}

export type RequestLimitsSettings = {
  GlobalRateLimitAdminExemptEnabled: boolean
  ModelRequestRateLimitEnabled: boolean
  ModelRequestRateLimitCount: number
  ModelRequestRateLimitSuccessCount: number
  ModelRequestRateLimitDurationMinutes: number
  ModelRequestRateLimitGroup: string
  CheckSensitiveEnabled: boolean
  CheckSensitiveOnPromptEnabled: boolean
  SensitiveWords: string
  'fetch_setting.enable_ssrf_protection': boolean
  'fetch_setting.allow_private_ip': boolean
  'fetch_setting.domain_filter_mode': boolean
  'fetch_setting.ip_filter_mode': boolean
  'fetch_setting.domain_list': string[]
  'fetch_setting.ip_list': string[]
  'fetch_setting.allowed_ports': number[]
  'fetch_setting.apply_ip_filter_for_domain': boolean
}

export type UpstreamChannel = {
  id: number
  name: string
  base_url: string
  status: number
  type?: number
}

export type RatioType =
  | 'model_ratio'
  | 'completion_ratio'
  | 'cache_ratio'
  | 'create_cache_ratio'
  | 'image_ratio'
  | 'audio_ratio'
  | 'audio_completion_ratio'
  | 'model_price'
  | 'billing_mode'
  | 'billing_expr'

export type RatioDifference = {
  current: number | string | null
  upstreams: Record<string, number | string | 'same'>
  confidence: Record<string, boolean>
}

export type DifferencesMap = Record<
  string,
  Partial<Record<RatioType, RatioDifference>>
>

export type UpstreamChannelsResponse = {
  success: boolean
  message: string
  data: UpstreamChannel[]
}

export type UpstreamConfig = {
  id: number
  name: string
  base_url: string
  endpoint: string
}

export type FetchUpstreamRatiosRequest = {
  upstreams: UpstreamConfig[]
  timeout: number
}

export type TestResult = {
  name: string
  status: 'success' | 'error'
  error?: string
}

export type UpstreamRatiosResponse = {
  success: boolean
  message: string
  data: {
    differences: DifferencesMap
    test_results: TestResult[]
  }
}

export type SearchEngineTestRequest = {
  engines?: string[]
  query?: string
  time_range?: string
  max_results?: number
}

export type SearchEngineTestResult = {
  engine: string
  status: 'ok' | 'fail' | 'disabled'
  results?: Array<{ title: string; url: string; snippet?: string }>
  engine_used?: string
  sample_title?: string
  sample_url?: string
  note?: string
  error?: string
  failure_class?: string
}

export type SearchEngineTestResponse = {
  success: boolean
  message?: string
  data?: { results: SearchEngineTestResult[] }
}

export type SearchProbeResult = {
  url: string
  ok: boolean
  latency_ms: number
  status?: number
  results?: number
  hint?: string
}

export type SearchProbeResponse = {
  success: boolean
  message?: string
  data?: { results: SearchProbeResult[] }
}

export type SearchManualResponse = {
  topic?: string
  text?: string
  success?: boolean
  message?: string
}
