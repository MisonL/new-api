import type { SearchFormValues } from './search-settings'

const OPTION_PREFIX = 'search_setting.'

const joinList = (value: string[]) => value.join(', ')

export function buildSearchDefaultValues(
  settings: Record<string, unknown>
): SearchFormValues {
  const read = (key: string) => settings[OPTION_PREFIX + key]
  const asList = (key: string) => {
    const value = read(key)
    return Array.isArray(value) ? (value as string[]) : []
  }
  return {
    enabled: read('enabled') === true,
    enable_search_api: read('enable_search_api') === true,
    enable_video_search: read('enable_video_search') === true,
    allow_fetch: read('allow_fetch') === true,
    enable_coding_endpoints: read('enable_coding_endpoints') === true,
    enable_worker_endpoints: read('enable_worker_endpoints') === true,
    enable_codex_standalone: read('enable_codex_standalone') === true,
    enable_anthropic_sidecar: read('enable_anthropic_sidecar') === true,
    cache_enabled: read('cache_enabled') === true,
    fetch_allow_private: read('fetch_allow_private') === true,
    fetch_cookie_enabled: read('fetch_cookie_enabled') === true,
    provider: String(read('provider') ?? ''),
    provider_order: joinList(asList('provider_order')),
    disabled_providers: joinList(asList('disabled_providers')),
    explicit_engine_allowlist: joinList(asList('explicit_engine_allowlist')),
    platforms: joinList(asList('platforms')),
    fallback_on: joinList(asList('fallback_on')),
    language: String(read('language') ?? ''),
    billing_tool_name: String(read('billing_tool_name') ?? ''),
    unmatched_tool_policy:
      read('unmatched_tool_policy') === 'strip' ? 'strip' : 'reject',
    fetch_cookie_groups: joinList(asList('fetch_cookie_groups')),
    fetch_user_agent: String(read('fetch_user_agent') ?? ''),
    fetch_referer: String(read('fetch_referer') ?? ''),
    fetch_cookie_map_env: String(read('fetch_cookie_map_env') ?? ''),
    max_results: Number(read('max_results') ?? 8),
    timeout_ms: Number(read('timeout_ms') ?? 30000),
    total_timeout_ms: Number(read('total_timeout_ms') ?? 30000),
    multi_max_engines: Number(read('multi_max_engines') ?? 3),
    cache_ttl_minutes: Number(read('cache_ttl_minutes') ?? 5),
    fetch_timeout_ms: Number(read('fetch_timeout_ms') ?? 15000),
    max_fetch_chars: Number(read('max_fetch_chars') ?? 20000),
    providers: String(read('providers') ?? '{}'),
  }
}
