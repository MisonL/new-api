import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'

const readSource = (path) => readFileSync(new URL(path, import.meta.url), 'utf8')

// classic 首页在"今天没关过公告"时会先拉一次 /api/notice 决定是否自动弹出，
// 弹窗挂载后又自己拉一次。首页把扫描结果通过 prefetchedNotice 交给弹窗后，
// 弹窗必须先消费预取内容并直接返回，不能再打一次请求。classic 测试栈没有
// jsdom，用源码契约钉住接线（先例：classicSearchDiagnosticsWiring.test.mjs）。
test('classic home hands the prefetched notice to NoticeModal without a second request', () => {
  const home = readSource('../classic/src/pages/Home/index.jsx')
  const modal = readSource('../classic/src/components/layout/NoticeModal.jsx')

  assert.match(
    home,
    /setPrefetchedNotice\(data\)/,
    'home must keep the /api/notice payload it already fetched'
  )
  assert.match(
    home,
    /<NoticeModal[\s\S]*?prefetchedNotice=\{prefetchedNotice\}/,
    'home must pass the prefetched notice into NoticeModal'
  )
  assert.match(
    modal,
    /typeof prefetchedNotice === 'string'/,
    'NoticeModal must accept a prefetched notice string'
  )
  const prefetchBranch = modal.indexOf("typeof prefetchedNotice === 'string'")
  const noticeFetch = modal.indexOf("API.get('/api/notice')")
  assert.ok(
    prefetchBranch !== -1 &&
      noticeFetch !== -1 &&
      prefetchBranch < noticeFetch,
    'prefetch branch must short-circuit before the API fetch'
  )
})
