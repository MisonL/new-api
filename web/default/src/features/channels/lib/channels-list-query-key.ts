import { channelsQueryKeys } from './channel-actions'

export const CHANNELS_LIST_ENDPOINT_SEARCH = 'search' as const
export const CHANNELS_LIST_ENDPOINT_LIST = 'list' as const

type ChannelsListQueryKeyInput = {
  shouldSearch: boolean
  searchParams: Record<string, unknown>
  queryParams: Record<string, unknown>
}

// buildChannelsListQueryKey 为渠道列表构造查询键。
//
// 搜索模式走 /api/channel/search（读 keyword / model），列表模式走
// /api/channel（忽略这两项）。两者必须落在不同的缓存条目上：否则关闭筛选
// 时 placeholderData 会把之前缓存的未筛选行集挂到界面上，而筛选框仍显示
// 着旧关键字，期间的行操作会作用在错误的数据上。
export function buildChannelsListQueryKey({
  shouldSearch,
  searchParams,
  queryParams,
}: ChannelsListQueryKeyInput) {
  if (shouldSearch) {
    return channelsQueryKeys.list(searchParams, CHANNELS_LIST_ENDPOINT_SEARCH)
  }
  const { keyword: _keyword, model: _model, ...rest } = queryParams
  return channelsQueryKeys.list(rest, CHANNELS_LIST_ENDPOINT_LIST)
}
