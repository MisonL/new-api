import { describe, expect, test } from 'bun:test'
import { AxiosError, AxiosHeaders } from 'axios'

const { errorStatus } = await import('../src/lib/handle-server-error')

function axiosFailure(status?: number) {
  const config = { headers: new AxiosHeaders() }
  return new AxiosError(
    'failed',
    undefined,
    config as never,
    {},
    status == null
      ? undefined
      : ({
          status,
          statusText: '',
          data: {},
          headers: {},
          config,
        } as never)
  )
}

// 列表查询失败后，表格必须区分「接口报错」和「网络/超时失败」：前者要按状态码
// 决定重试还是重新登录。axios 抛出的 AxiosError 是 Error 子类，不能用
// instanceof Error 判断，只能读状态码。
describe('errorStatus', () => {
  test('reads the HTTP status of an axios failure', () => {
    expect(errorStatus(axiosFailure(401))).toBe(401)
    expect(errorStatus(axiosFailure(500))).toBe(500)
  })

  test('treats network failures without a response as non-HTTP', () => {
    expect(errorStatus(axiosFailure())).toBeNull()
  })

  test('returns null for errors that did not come from axios', () => {
    expect(errorStatus(new Error('Failed to load users'))).toBeNull()
    expect(errorStatus(undefined)).toBeNull()
  })
})
