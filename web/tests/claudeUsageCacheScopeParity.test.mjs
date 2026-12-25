import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'

const readSource = (path) => readFileSync(new URL(path, import.meta.url), 'utf8')

// 渠道 settings.claude_usage_cache_scope 的取值由后端决定，前端写错字符串会在保存
// 渠道时被 dto 校验拒掉，或静默落在「不判重」上，账单继续重复计缓存。这类跨语言
// 常量只能靠契约测试钉住（先例：classicNoticePrefetchWiring.test.mjs）。
test('both frontends use the scope values the Go dto accepts', () => {
  const go = readSource('../../dto/channel_settings.go')
  assert.match(
    go,
    /ClaudeUsageCacheScopeCacheRead = "cache_read"/,
    'Go must keep accepting cache_read'
  )
  assert.match(
    go,
    /ClaudeUsageCacheScopeCacheReadAndCreation = "cache_read_and_creation"/,
    'Go must keep accepting cache_read_and_creation'
  )

  const classic = readSource(
    '../classic/src/helpers/claudeUsageCacheScope.js'
  )
  const modern = readSource(
    '../default/src/features/channels/lib/channel-utils.ts'
  )
  for (const [name, source] of [
    ['classic', classic],
    ['default', modern],
  ]) {
    assert.match(source, /'cache_read'/, `${name} must offer cache_read`)
    assert.match(
      source,
      /'cache_read_and_creation'/,
      `${name} must offer cache_read_and_creation`
    )
  }
})

// 生产者侧接线：解析、下拉、序列化、清空四条都得在，少一条就会出现「界面上选了、
// 落库没写」或「切回不判重但库里留着旧值」。
test('classic channel form wires the scope through parse, select and serialize', () => {
  const modal = readSource(
    '../classic/src/components/table/channels/modals/EditChannelModal.jsx'
  )

  assert.match(
    modal,
    /data\.claude_usage_cache_scope = normalizeClaudeUsageCacheScope\(\s*parsedSettings\.claude_usage_cache_scope,?\s*\)/,
    'classic must load the stored scope into the form'
  )
  assert.match(
    modal,
    /name='claude_usage_cache_scope'|field='claude_usage_cache_scope'/,
    'classic must render a control bound to the field'
  )
  assert.match(
    modal,
    /settings\.claude_usage_cache_scope = claudeUsageCacheScope/,
    'classic must write the declared scope into settings'
  )
  assert.match(
    modal,
    /delete settings\.claude_usage_cache_scope/,
    'classic must drop the key when the scope goes back to no dedupe'
  )
  assert.match(
    modal,
    /delete localInputs\.claude_usage_cache_scope/,
    'classic must strip the local-only field before submitting the channel payload'
  )
})

test('default channel form maps the select value to the settings value', () => {
  const form = readSource('../default/src/features/channels/lib/channel-form.ts')
  const drawer = readSource(
    '../default/src/features/channels/components/drawers/channel-mutate-drawer.tsx'
  )

  assert.match(
    form,
    /claudeUsageCacheScope = claudeUsageCacheScopeToUiValue\(\s*parsed\.claude_usage_cache_scope\s*\)/,
    'default must read the stored scope into the form'
  )
  assert.match(
    form,
    /claude_usage_cache_scope: claudeUsageCacheScope,/,
    'default must return the scope in the parsed form values'
  )
  assert.match(
    form,
    /settingsObj\.claude_usage_cache_scope = claudeUsageCacheScopeValue/,
    'default must write the declared scope into settings'
  )
  assert.match(
    form,
    /delete settingsObj\.claude_usage_cache_scope/,
    'default must drop the key when the scope goes back to no dedupe'
  )
  assert.match(
    drawer,
    /name='claude_usage_cache_scope'/,
    'default drawer must render the scope select'
  )
  assert.match(
    drawer,
    /CLAUDE_USAGE_CACHE_SCOPE_OPTIONS\.map/,
    'default drawer must list the three options'
  )
})
