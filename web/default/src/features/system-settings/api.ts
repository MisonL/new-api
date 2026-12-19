import { api } from '@/lib/api'
import type {
  DeleteLogsResponse,
  FetchUpstreamRatiosRequest,
  LogRetentionExecutionResponse,
  SearchEngineTestRequest,
  SearchEngineTestResponse,
  SearchManualResponse,
  SearchProbeResponse,
  SystemOptionsResponse,
  UpdateOptionRequest,
  UpdateOptionResponse,
  UpstreamChannelsResponse,
  UpstreamRatiosResponse,
} from './types'

export async function getSystemOptions() {
  const res = await api.get<SystemOptionsResponse>('/api/option/')
  return res.data
}

export async function updateSystemOption(request: UpdateOptionRequest) {
  const res = await api.put<UpdateOptionResponse>('/api/option/', request)
  return res.data
}

export async function deleteLogsBefore(targetTimestamp: number) {
  const res = await api.delete<DeleteLogsResponse>('/api/log/', {
    params: { target_timestamp: targetTimestamp },
  })
  return res.data
}

export async function executeLogRetention(preview: boolean) {
  const res = await api.post<LogRetentionExecutionResponse>(
    '/api/log/retention/execute',
    { preview }
  )
  return res.data
}

export async function resetModelRatios() {
  const res = await api.post<UpdateOptionResponse>(
    '/api/option/rest_model_ratio'
  )
  return res.data
}

export async function getUpstreamChannels() {
  const res = await api.get<UpstreamChannelsResponse>(
    '/api/ratio_sync/channels'
  )
  return res.data
}

export async function fetchUpstreamRatios(request: FetchUpstreamRatiosRequest) {
  const res = await api.post<UpstreamRatiosResponse>(
    '/api/ratio_sync/fetch',
    request,
    { timeout: 120_000 }
  )
  return res.data
}

export async function testSearchEngines(request: SearchEngineTestRequest) {
  const res = await api.post<SearchEngineTestResponse>(
    '/api/option/search/test',
    request,
    { timeout: 130_000 }
  )
  return res.data
}

export async function probeSearchInstances(urls: string[]) {
  const res = await api.post<SearchProbeResponse>(
    '/api/option/search/probe',
    { urls },
    { timeout: 30_000 }
  )
  return res.data
}

export async function getSearchManual(topic: string) {
  const res = await api.get<SearchManualResponse>('/api/option/search/manual', {
    params: { topic },
  })
  return res.data
}
