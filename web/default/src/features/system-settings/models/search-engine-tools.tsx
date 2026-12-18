import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { Textarea } from '@/components/ui/textarea'
import {
  getSearchManual,
  probeSearchInstances,
  testSearchEngines,
} from '../api'
import { SettingsSection } from '../components/settings-section'
import { useUpdateOption } from '../hooks/use-update-option'
import type { SearchEngineTestResult, SearchProbeResult } from '../types'

type SearchEngineToolsProps = {
  defaultDisabledProviders: string[]
  defaultProviders: string
}

// 把一次探测成功实例写入 providers.searxng.endpoint；其余 per-backend 配置原样
// 保留。providers 存 JSON 字符串，写回时保持对象结构。
function withSearxngEndpoint(providersJson: string, url: string): string {
  let providers: Record<string, unknown> = {}
  try {
    const parsed: unknown = JSON.parse(providersJson)
    if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
      providers = parsed as Record<string, unknown>
    }
  } catch {
    providers = {}
  }
  const searxng =
    providers.searxng &&
    typeof providers.searxng === 'object' &&
    !Array.isArray(providers.searxng)
      ? (providers.searxng as Record<string, unknown>)
      : {}
  searxng.endpoint = url
  if (!searxng.searxng_mode) {
    searxng.searxng_mode = 'local'
  }
  providers.searxng = searxng
  return JSON.stringify(providers)
}

export function SearchEngineTools({
  defaultDisabledProviders,
  defaultProviders,
}: SearchEngineToolsProps) {
  const { t } = useTranslation()
  const updateOption = useUpdateOption()

  const [results, setResults] = useState<SearchEngineTestResult[]>([])
  const [testingAll, setTestingAll] = useState(false)
  const [testingEngine, setTestingEngine] = useState('')
  const [disableSelection, setDisableSelection] = useState<
    Record<string, boolean>
  >({})
  const [probeUrls, setProbeUrls] = useState('')
  const [probeResults, setProbeResults] = useState<SearchProbeResult[]>([])
  const [probing, setProbing] = useState(false)
  const [manualText, setManualText] = useState('')
  const [loadingManual, setLoadingManual] = useState(false)

  const runTest = async (engines?: string[]) => {
    if (engines && engines.length > 0) {
      setTestingEngine(engines[0])
    } else {
      setTestingAll(true)
    }
    try {
      const response = await testSearchEngines(
        engines && engines.length > 0 ? { engines } : {}
      )
      if (!response.success) {
        toast.error(response.message || t('Engine test failed'))
        return
      }
      const nextResults = response.data?.results ?? []
      setResults(nextResults)
      // 失败的引擎默认勾选进「应用禁用」，由管理员确认后写入。
      const suggestions: Record<string, boolean> = {}
      for (const result of nextResults) {
        if (result.status === 'fail') {
          suggestions[result.engine] = true
        }
      }
      setDisableSelection(suggestions)
    } catch (error) {
      toast.error(
        error instanceof Error ? error.message : t('Engine test failed')
      )
    } finally {
      setTestingAll(false)
      setTestingEngine('')
    }
  }

  const applyDisabled = async () => {
    const selected = Object.entries(disableSelection)
      .filter(([, checked]) => checked)
      .map(([engine]) => engine)
    if (selected.length === 0) {
      toast.info(t('Select at least one engine to disable'))
      return
    }
    const merged = Array.from(
      new Set([...defaultDisabledProviders, ...selected])
    ).sort()
    await updateOption.mutateAsync({
      key: 'search_setting.disabled_providers',
      value: JSON.stringify(merged),
    })
    setDisableSelection({})
  }

  const runProbe = async () => {
    const urls = probeUrls
      .split('\n')
      .map((entry) => entry.trim())
      .filter(Boolean)
    if (urls.length === 0) {
      toast.info(t('Enter at least one instance URL'))
      return
    }
    setProbing(true)
    try {
      const response = await probeSearchInstances(urls)
      if (!response.success) {
        toast.error(response.message || t('Probe failed'))
        return
      }
      setProbeResults(response.data?.results ?? [])
    } catch (error) {
      toast.error(error instanceof Error ? error.message : t('Probe failed'))
    } finally {
      setProbing(false)
    }
  }

  const applyPreferredEndpoint = async (url: string) => {
    await updateOption.mutateAsync({
      key: 'search_setting.providers',
      value: withSearxngEndpoint(defaultProviders, url),
    })
  }

  const loadManual = async () => {
    setLoadingManual(true)
    try {
      const response = await getSearchManual('engines')
      setManualText(response.text ?? '')
    } catch (error) {
      toast.error(
        error instanceof Error ? error.message : t('Failed to load manual')
      )
    } finally {
      setLoadingManual(false)
    }
  }

  const selectedCount = Object.values(disableSelection).filter(Boolean).length

  return (
    <SettingsSection
      title={t('Engine Diagnostics')}
      description={t(
        'Run engine tests and SearXNG instance probes against the current configuration. Tests consume upstream quota but are not billed.'
      )}
    >
      <div className='flex flex-wrap items-center gap-2'>
        <Button type='button' onClick={() => runTest()} disabled={testingAll}>
          {testingAll ? t('Testing...') : t('Test all enabled engines')}
        </Button>
        {results.length > 0 && (
          <Button
            type='button'
            variant='outline'
            onClick={loadManual}
            disabled={loadingManual}
          >
            {loadingManual ? t('Loading...') : t('Show engine manual')}
          </Button>
        )}
      </div>

      {results.length > 0 && (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead className='w-10'>{t('Disable')}</TableHead>
              <TableHead>{t('Engine')}</TableHead>
              <TableHead>{t('Status')}</TableHead>
              <TableHead>{t('Sample')}</TableHead>
              <TableHead className='w-24'>{t('Actions')}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {results.map((result) => (
              <TableRow key={result.engine}>
                <TableCell>
                  <Checkbox
                    checked={disableSelection[result.engine] === true}
                    onCheckedChange={(checked) =>
                      setDisableSelection((previous) => ({
                        ...previous,
                        [result.engine]: checked === true,
                      }))
                    }
                    aria-label={t('Disable') + ' ' + result.engine}
                  />
                </TableCell>
                <TableCell className='font-mono text-xs'>
                  {result.engine}
                  {result.engine_used &&
                    result.engine_used !== result.engine && (
                      <span className='text-muted-foreground'>
                        {' -> '}
                        {result.engine_used}
                      </span>
                    )}
                </TableCell>
                <TableCell>
                  <Badge
                    variant={
                      result.status === 'ok'
                        ? 'default'
                        : result.status === 'disabled'
                          ? 'secondary'
                          : 'destructive'
                    }
                  >
                    {result.status}
                  </Badge>
                  {result.failure_class && (
                    <span className='text-muted-foreground ms-2 text-xs'>
                      {result.failure_class}
                    </span>
                  )}
                </TableCell>
                <TableCell className='max-w-[320px] break-words'>
                  {result.sample_title ? (
                    <span className='text-sm'>{result.sample_title}</span>
                  ) : result.error ? (
                    <span className='text-destructive text-xs'>
                      {result.error}
                    </span>
                  ) : (
                    <span className='text-muted-foreground text-xs'>
                      {result.note || '-'}
                    </span>
                  )}
                </TableCell>
                <TableCell>
                  <Button
                    type='button'
                    variant='ghost'
                    size='sm'
                    onClick={() => runTest([result.engine])}
                    disabled={testingEngine === result.engine}
                  >
                    {testingEngine === result.engine
                      ? t('Testing...')
                      : t('Test')}
                  </Button>
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}

      {results.some((result) => result.status === 'fail') && (
        <div className='flex items-center justify-between rounded-lg border p-4'>
          <p className='text-muted-foreground text-sm'>
            {t(
              'Failing engines are pre-selected above. Applying writes them into disabled_providers; nothing changes until you click apply.'
            )}
          </p>
          <Button
            type='button'
            variant='outline'
            onClick={applyDisabled}
            disabled={selectedCount === 0 || updateOption.isPending}
          >
            {t('Apply disabled')} ({selectedCount})
          </Button>
        </div>
      )}

      {manualText && (
        <pre className='bg-muted max-h-[320px] overflow-auto rounded-lg p-4 text-xs whitespace-pre-wrap'>
          {manualText}
        </pre>
      )}

      <div className='space-y-3 rounded-lg border p-4'>
        <div className='space-y-1'>
          <p className='text-sm font-medium'>{t('SearXNG instance probe')}</p>
          <p className='text-muted-foreground text-sm'>
            {t(
              'Probe candidate instance base URLs (one per line). Nothing is saved automatically; use "Set as preferred" to write the endpoint into providers.searxng.'
            )}
          </p>
        </div>
        <Textarea
          rows={3}
          placeholder={'http://127.0.0.1:8888'}
          value={probeUrls}
          onChange={(event) => setProbeUrls(event.target.value)}
        />
        <div>
          <Button type='button' onClick={runProbe} disabled={probing}>
            {probing ? t('Probing...') : t('Probe instances')}
          </Button>
        </div>
        {probeResults.length > 0 && (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t('URL')}</TableHead>
                <TableHead>{t('Status')}</TableHead>
                <TableHead>{t('Latency')}</TableHead>
                <TableHead>{t('Actions')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {probeResults.map((result) => (
                <TableRow key={result.url}>
                  <TableCell className='font-mono text-xs break-all'>
                    {result.url}
                  </TableCell>
                  <TableCell>
                    <Badge variant={result.ok ? 'default' : 'destructive'}>
                      {result.ok ? t('reachable') : t('unreachable')}
                    </Badge>
                    {result.status ? ` ${result.status}` : ''}
                    {result.hint && (
                      <div className='text-muted-foreground text-xs'>
                        {result.hint}
                      </div>
                    )}
                  </TableCell>
                  <TableCell className='text-sm'>
                    {result.latency_ms} ms
                  </TableCell>
                  <TableCell>
                    <Button
                      type='button'
                      variant='ghost'
                      size='sm'
                      disabled={!result.ok || updateOption.isPending}
                      onClick={() => applyPreferredEndpoint(result.url)}
                    >
                      {t('Set as preferred')}
                    </Button>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </div>

      <Alert>
        <AlertDescription>
          {t(
            'Engine tests and probes call upstream backends with a fixed test query and may consume provider quota. They never create search billing records and bypass the search rate limit.'
          )}
        </AlertDescription>
      </Alert>
    </SettingsSection>
  )
}
