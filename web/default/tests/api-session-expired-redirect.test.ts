import { afterEach, beforeEach, describe, expect, mock, test } from 'bun:test'
import { i18nextMock } from './i18next-mock'

const toastError = mock(() => undefined)
const translate = mock((key: string) => key)

mock.module('sonner', () => ({
  toast: {
    error: toastError,
  },
}))

mock.module('i18next', i18nextMock(translate))

const { api, setSessionExpiredHandler } = await import('../src/lib/api')
const { useAuthStore } = await import('../src/stores/auth-store')

const originalReset = useAuthStore.getState().auth.reset

function failing401Adapter() {
  return (config: unknown) =>
    Promise.reject({
      config,
      response: {
        status: 401,
        data: {},
      },
    })
}

describe('api 401 leaves the authenticated area', () => {
  beforeEach(() => {
    toastError.mockClear()
    translate.mockClear()
  })

  afterEach(() => {
    setSessionExpiredHandler(() => {})
    useAuthStore.setState((state) => ({
      ...state,
      auth: {
        ...state.auth,
        reset: originalReset,
      },
    }))
  })

  // 只重置 store 不导航时，页面上的轮询接口会继续 401，用户留在空壳布局里。
  test('notifies the session-expired handler on a 401 response', async () => {
    const onExpired = mock(() => undefined)
    setSessionExpiredHandler(onExpired)

    await expect(
      api.get('/api/session-expired-test', {
        adapter: failing401Adapter(),
      })
    ).rejects.toBeTruthy()

    expect(onExpired).toHaveBeenCalledTimes(1)
  })

  // 后台静默请求（skipErrorHandler）同样意味着会话已失效，也必须离开受保护页面。
  test('notifies the session-expired handler even for silent requests', async () => {
    const onExpired = mock(() => undefined)
    setSessionExpiredHandler(onExpired)

    await expect(
      api.get('/api/session-expired-test', {
        adapter: failing401Adapter(),
        skipErrorHandler: true,
      })
    ).rejects.toBeTruthy()

    expect(onExpired).toHaveBeenCalledTimes(1)
    expect(toastError).not.toHaveBeenCalledWith('Session expired!')
  })
})
