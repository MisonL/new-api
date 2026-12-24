import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const repoRoot = resolve(dirname(fileURLToPath(import.meta.url)), '..', '..')
const read = (relPath) =>
  readFileSync(resolve(repoRoot, 'web/default', relPath), 'utf8')

test('default 启动引导复用 /api/status 同步系统配置，不再重复请求', () => {
  const main = read('src/main.tsx')
  const root = read('src/routes/__root.tsx')
  const hook = read('src/hooks/use-system-config.ts')

  // main.tsx 的 getStatus() 回调负责同步配置，成功和失败都结束骨架
  assert.match(main, /syncStatusToSystemConfig\(s\)/)
  assert.match(main, /syncStatusToSystemConfig\(undefined\)/)

  // 根组件不再用 autoLoad 另起一条原生 fetch('/api/status')
  assert.doesNotMatch(root, /useSystemConfig\(\s*\{\s*autoLoad/)
  assert.doesNotMatch(hook, /fetch\('\/api\/status'\)/)
  assert.doesNotMatch(hook, /autoLoad/)
})
