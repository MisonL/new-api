import { describe, expect, test } from 'bun:test'

// 渠道列表按 shouldSearch 在两个端点之间切换：/api/channel/search 读
// keyword 与 model，/api/channel 忽略它们。构建查询键时如果两种模式共用
// 同一批字段，同一个关键字筛选项会产出键不同的缓存条目：关闭筛选（或先
// 访问带 /channels?filter= 的地址、再清空）时，TanStack Query 会按
// placeholderData 把之前缓存的未筛选行集挂到界面上，筛选条件却还显示着。
// 查询键必须带上请求模式，并在非搜索模式剔除被忽略的参数。
import { buildChannelsListQueryKey } from './channels-list-query-key'

describe('buildChannelsListQueryKey', () => {
  const base = {
    group: undefined,
    status: undefined,
    type: undefined,
    tag_mode: false,
    id_sort: false,
    p: 1,
    page_size: 20,
  }

  test('search mode includes keyword and model and marks the endpoint', () => {
    const key = buildChannelsListQueryKey({
      shouldSearch: true,
      searchParams: { ...base, keyword: 'abc', model: '' },
      queryParams: base,
    })
    expect(key[2]).toEqual({ ...base, keyword: 'abc', model: '' })
    expect(key[3]).toBe('search')
  })

  test('list mode drops keyword and model and uses a different endpoint marker', () => {
    const key = buildChannelsListQueryKey({
      shouldSearch: false,
      searchParams: { ...base, keyword: 'abc', model: 'gpt' },
      queryParams: base,
    })
    expect(key[2]).toEqual(base)
    expect(key[3]).toBe('list')
  })

  test('the two modes never collide even when ignored params are present', () => {
    const searchKey = buildChannelsListQueryKey({
      shouldSearch: true,
      searchParams: { ...base, keyword: 'abc', model: 'gpt' },
      queryParams: base,
    })
    const listKey = buildChannelsListQueryKey({
      shouldSearch: false,
      searchParams: { ...base, keyword: 'abc', model: 'gpt' },
      queryParams: base,
    })
    expect(JSON.stringify(searchKey)).not.toBe(JSON.stringify(listKey))
  })
})
