import assert from 'node:assert/strict'
import test from 'node:test'
import { api } from '../../lib/api'
import { searchRedemptions } from './api'

// 搜索关键字此前直接拼进查询串：含 & = # % 等字符的搜索词会被拆成额外参数
// 或截断，服务端拿到的 keyword 与用户输入不一致。与其他列表接口一致改用
// URLSearchParams 编码；这里替换 axios 实例的 get，断言实际发出的 URL。
test('searchRedemptions encodes keyword with reserved characters', async () => {
  const captured: string[] = []
  const originalGet = api.get
  api.get = (async (url: string) => {
    captured.push(url)
    return { data: { success: true, data: { items: [], total: 0 } } }
  }) as typeof api.get
  try {
    await searchRedemptions({ keyword: 'a&b=c#d%', p: 2, page_size: 5 })
  } finally {
    api.get = originalGet
  }

  assert.equal(captured.length, 1)
  const url = captured[0]
  assert.ok(url.startsWith('/api/redemption/search?'))
  assert.ok(url.includes('keyword=a%26b%3Dc%23d%25'), url)
  assert.ok(url.includes('p=2'), url)
  assert.ok(url.includes('page_size=5'), url)
  // 裸 & 拼装会让服务端把 a 当作 keyword、b 当作额外参数。
  assert.ok(!url.includes('keyword=a&b'), url)
})
