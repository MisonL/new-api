import * as z from 'zod'
import type { Resolver } from 'react-hook-form'
import { zodResolver } from '@hookform/resolvers/zod'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { FormDirtyIndicator } from '../components/form-dirty-indicator'
import { SettingsSection } from '../components/settings-section'
import { useSettingsForm } from '../hooks/use-settings-form'
import { useUpdateOption } from '../hooks/use-update-option'

const OPTION_PREFIX = 'search_setting.'

const LIST_FIELDS = [
  'provider_order',
  'disabled_providers',
  'explicit_engine_allowlist',
  'platforms',
  'fallback_on',
  'fetch_cookie_groups',
] as const

const searchSchema = z.object({
  enabled: z.boolean(),
  enable_search_api: z.boolean(),
  enable_video_search: z.boolean(),
  allow_fetch: z.boolean(),
  enable_coding_endpoints: z.boolean(),
  enable_worker_endpoints: z.boolean(),
  enable_codex_standalone: z.boolean(),
  enable_anthropic_sidecar: z.boolean(),
  cache_enabled: z.boolean(),
  fetch_allow_private: z.boolean(),
  fetch_cookie_enabled: z.boolean(),
  provider: z.string(),
  provider_order: z.string(),
  disabled_providers: z.string(),
  explicit_engine_allowlist: z.string(),
  platforms: z.string(),
  fallback_on: z.string(),
  language: z.string(),
  billing_tool_name: z.string(),
  unmatched_tool_policy: z.enum(['reject', 'strip']),
  fetch_cookie_groups: z.string(),
  fetch_user_agent: z.string(),
  fetch_referer: z.string(),
  fetch_cookie_map_env: z.string(),
  max_results: z.coerce.number().int().min(1).max(20),
  timeout_ms: z.coerce.number().int().min(500).max(60000),
  total_timeout_ms: z.coerce.number().int().min(1000).max(120000),
  multi_max_engines: z.coerce.number().int().min(1).max(10),
  cache_ttl_minutes: z.coerce.number().int().min(0).max(5),
  fetch_timeout_ms: z.coerce.number().int().min(1000).max(60000),
  max_fetch_chars: z.coerce.number().int().min(1).max(60000),
  providers: z.string().refine(
    (value) => {
      try {
        const parsed: unknown = JSON.parse(value)
        return (
          parsed !== null &&
          typeof parsed === 'object' &&
          !Array.isArray(parsed)
        )
      } catch {
        return false
      }
    },
    { message: 'Providers must be a JSON object keyed by backend id' }
  ),
})

export type SearchFormValues = z.output<typeof searchSchema>

type SearchSettingsProps = {
  defaultValues: SearchFormValues
}

const splitList = (value: string) =>
  value
    .split(/[\n,]/)
    .map((entry) => entry.trim())
    .filter(Boolean)

function toOptionValue(
  name: string,
  value: unknown
): string | number | boolean {
  if ((LIST_FIELDS as readonly string[]).includes(name)) {
    return JSON.stringify(splitList(typeof value === 'string' ? value : ''))
  }
  return value as string | number | boolean
}

const BOOLEAN_FIELDS = [
  {
    name: 'enabled',
    label: 'Enable Search',
    description:
      'Master switch. When disabled, every search endpoint and the Claude sidecar stay inert.',
  },
  {
    name: 'enable_search_api',
    label: 'Native search API',
    description:
      'Expose /v1/search, /v1/search/platform and /v1/search/manual.',
  },
  {
    name: 'enable_video_search',
    label: 'Video search',
    description: 'Expose /v1/search/video (Bing / DDG video endpoints).',
  },
  {
    name: 'allow_fetch',
    label: 'Allow fetch',
    description:
      'Expose all fetch endpoints (/v1/search/fetch and client protocol fetch).',
  },
  {
    name: 'enable_coding_endpoints',
    label: 'Coding endpoints',
    description:
      'Expose /coding/v1/search and /coding/v1/fetch (Kimi contract).',
  },
  {
    name: 'enable_worker_endpoints',
    label: 'Worker endpoints',
    description:
      'Expose /v1/code/sessions/*/worker/web-search and web-fetch (Claude Code contract).',
  },
  {
    name: 'enable_codex_standalone',
    label: 'Codex standalone',
    description: 'Expose /v1/alpha/search (Codex contract).',
  },
  {
    name: 'enable_anthropic_sidecar',
    label: 'Claude sidecar',
    description:
      'Answer the built-in web_search sidecar request locally on /v1/messages.',
  },
  {
    name: 'cache_enabled',
    label: 'Response cache',
    description:
      'In-process LRU cache across requests. Keep disabled for multi-tenant deployments.',
  },
  {
    name: 'fetch_allow_private',
    label: 'Fetch private addresses',
    description:
      'Explicitly allow private / loopback targets for fetch. Protocols, port allowlist and the 5-hop limit stay enforced.',
  },
  {
    name: 'fetch_cookie_enabled',
    label: 'Fetch cookie table',
    description:
      'Attach the per-domain cookie table (read from the configured environment variable) to fetch requests.',
  },
] as const

const TEXT_FIELDS = [
  {
    name: 'provider',
    label: 'Preferred provider',
    description:
      'Backend id from the 29 supported engines, or auto / multi. Empty = searxng.',
  },
  {
    name: 'provider_order',
    label: 'Fallback order',
    description:
      'Comma-separated backend ids tried after the preferred provider.',
  },
  {
    name: 'disabled_providers',
    label: 'Disabled providers',
    description: 'Comma-separated backend ids never used by the chain.',
  },
  {
    name: 'explicit_engine_allowlist',
    label: 'Explicit engine allowlist',
    description:
      'Backend ids that client requests may select explicitly beyond the chain.',
  },
  {
    name: 'platforms',
    label: 'Platforms',
    description:
      'Comma-separated platform ids: github, v2ex, bilibili, reddit, hn, stackoverflow, wikipedia, npm, youtube, vimeo.',
  },
  {
    name: 'fallback_on',
    label: 'Fallback triggers',
    description:
      'Failure classes that trigger fallback: quota, auth, bot-wall, transient, invalid-response, unknown.',
  },
  {
    name: 'language',
    label: 'Language',
    description: 'Language preference passed to backends, e.g. zh or en.',
  },
  {
    name: 'billing_tool_name',
    label: 'Billing tool name',
    description:
      'Tool price key used for search billing, e.g. web_search. The key must exist in Tool Pricing.',
  },
  {
    name: 'fetch_cookie_groups',
    label: 'Cookie groups',
    description:
      'User groups allowed to use the fetch cookie table. Empty = none.',
  },
  {
    name: 'fetch_user_agent',
    label: 'Fetch User-Agent',
    description: 'Override for fetch requests. Empty = built-in browser UA.',
  },
  {
    name: 'fetch_referer',
    label: 'Fetch Referer',
    description: 'Referer sent with fetch requests. Empty = not sent.',
  },
  {
    name: 'fetch_cookie_map_env',
    label: 'Cookie table env var',
    description:
      'Environment variable holding the per-domain cookie table (name only, never the value).',
  },
] as const

const NUMBER_FIELDS = [
  {
    name: 'max_results',
    label: 'Max results',
    description: 'Result cap for backend queries (1-20).',
  },
  {
    name: 'timeout_ms',
    label: 'Backend timeout (ms)',
    description: 'Per-backend search timeout (500-60000).',
  },
  {
    name: 'total_timeout_ms',
    label: 'Total chain budget (ms)',
    description: 'Hard budget for the whole fallback chain (1000-120000).',
  },
  {
    name: 'multi_max_engines',
    label: 'Multi max engines',
    description: 'Concurrent engines for multi mode (1-10).',
  },
  {
    name: 'cache_ttl_minutes',
    label: 'Cache TTL (minutes)',
    description: 'Cache entry TTL (0-5). 0 disables caching.',
  },
  {
    name: 'fetch_timeout_ms',
    label: 'Fetch timeout (ms)',
    description: 'Whole fetch timeout (1000-60000).',
  },
  {
    name: 'max_fetch_chars',
    label: 'Max fetch chars',
    description: 'Default fetch output cap in characters (1-60000).',
  },
] as const

export function SearchSettings({ defaultValues }: SearchSettingsProps) {
  const { t } = useTranslation()
  const updateOption = useUpdateOption()

  const { form, handleSubmit, handleReset, isDirty, isSubmitting } =
    useSettingsForm<SearchFormValues>({
      resolver: zodResolver(searchSchema) as Resolver<
        SearchFormValues,
        unknown,
        SearchFormValues
      >,
      defaultValues,
      onSubmit: async (_data, changed) => {
        for (const [name, value] of Object.entries(changed)) {
          if (value === undefined || value === null) continue
          await updateOption.mutateAsync({
            key: OPTION_PREFIX + name,
            value: toOptionValue(name, value),
          })
        }
      },
    })

  return (
    <SettingsSection
      title={t('Search Backend')}
      description={t(
        'Configure the built-in multi-backend search, client protocol endpoints and fetch policy.'
      )}
    >
      <FormDirtyIndicator isDirty={isDirty} />
      <Form {...form}>
        <form onSubmit={handleSubmit} className='space-y-6'>
          {BOOLEAN_FIELDS.map((item) => (
            <FormField
              key={item.name}
              control={form.control}
              name={item.name}
              render={({ field }) => (
                <FormItem className='flex flex-row items-center justify-between rounded-lg border p-4'>
                  <div className='space-y-0.5'>
                    <FormLabel className='text-base'>{t(item.label)}</FormLabel>
                    <FormDescription>{t(item.description)}</FormDescription>
                  </div>
                  <FormControl>
                    <Switch
                      checked={field.value === true}
                      onCheckedChange={field.onChange}
                    />
                  </FormControl>
                </FormItem>
              )}
            />
          ))}

          <FormField
            control={form.control}
            name='unmatched_tool_policy'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Unmatched tool policy')}</FormLabel>
                <Select onValueChange={field.onChange} value={field.value}>
                  <FormControl>
                    <SelectTrigger>
                      <SelectValue />
                    </SelectTrigger>
                  </FormControl>
                  <SelectContent>
                    <SelectItem value='reject'>
                      {t(
                        'Reject with 400 when the sidecar shape is incomplete'
                      )}
                    </SelectItem>
                    <SelectItem value='strip'>
                      {t('Strip the tool and forward to non-native channels')}
                    </SelectItem>
                  </SelectContent>
                </Select>
                <FormDescription>
                  {t(
                    'Applies only when the web_search tool is present but the request is not a sidecar call. Native Claude / AWS / Vertex channels always pass the tool through.'
                  )}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />

          {TEXT_FIELDS.map((item) => (
            <FormField
              key={item.name}
              control={form.control}
              name={item.name}
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t(item.label)}</FormLabel>
                  <FormControl>
                    <Input {...field} value={field.value ?? ''} />
                  </FormControl>
                  <FormDescription>{t(item.description)}</FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
          ))}

          {NUMBER_FIELDS.map((item) => (
            <FormField
              key={item.name}
              control={form.control}
              name={item.name}
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t(item.label)}</FormLabel>
                  <FormControl>
                    <Input
                      type='number'
                      value={field.value as number}
                      onChange={field.onChange}
                      onBlur={field.onBlur}
                      name={field.name}
                      ref={field.ref}
                    />
                  </FormControl>
                  <FormDescription>{t(item.description)}</FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
          ))}

          <FormField
            control={form.control}
            name='providers'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Provider configuration (JSON)')}</FormLabel>
                <FormControl>
                  <Textarea rows={12} className='font-mono' {...field} />
                </FormControl>
                <FormDescription>
                  {t(
                    'Per-backend settings keyed by backend id: credential_env (all), endpoint/endpoints/searxng_mode/searxng_language (searxng), bing_market (bing), region/safe_search, model/base_url (built-in engines and kimi), zhipu_engine, metaso_scope, search_type/country/search_language_filter (perplexity). Secret values never go here — only environment variable names.'
                  )}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />

          <div className='flex items-center justify-end gap-2'>
            <Button
              type='button'
              variant='outline'
              onClick={handleReset}
              disabled={isSubmitting}
            >
              {t('Reset')}
            </Button>
            <Button type='submit' disabled={isSubmitting}>
              {t('Save Changes')}
            </Button>
          </div>
        </form>
      </Form>
    </SettingsSection>
  )
}
