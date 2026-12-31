import { afterEach, beforeEach, describe, expect, mock, test } from 'bun:test'
import type { AxiosAdapter } from 'axios'
import { i18nextMock } from './i18next-mock'

const toastError = mock(() => undefined)
const translate = mock((key: string) => key)

mock.module('sonner', () => ({
  toast: {
    error: toastError,
  },
}))

mock.module('i18next', i18nextMock(translate))

const { api } = await import('../src/lib/api')
const { useAuthStore } = await import('../src/stores/auth-store')

const originalReset = useAuthStore.getState().auth.reset
const runtimeConsole = globalThis['console']
const originalConsoleError = runtimeConsole.error
const consoleError = mock(() => undefined)

function failing401Adapter(): AxiosAdapter {
  return (config) =>
    Promise.reject({
      config,
      response: {
        status: 401,
        data: {},
      },
    })
}

async function trigger401WithReset(reset: () => void) {
  useAuthStore.setState((state) => ({
    ...state,
    auth: {
      ...state.auth,
      reset,
    },
  }))
  await expect(
    api.get('/api/session-expired-test', {
      adapter: failing401Adapter(),
    })
  ).rejects.toBeTruthy()
}

describe('api 401 session reset handling', () => {
  beforeEach(() => {
    toastError.mockClear()
    translate.mockClear()
    consoleError.mockClear()
    runtimeConsole.error = consoleError as typeof runtimeConsole.error
  })

  afterEach(() => {
    useAuthStore.setState((state) => ({
      ...state,
      auth: {
        ...state.auth,
        reset: originalReset,
      },
    }))
    runtimeConsole.error = originalConsoleError
  })

  test('keeps the session expired message when reset throws a non-empty Error', async () => {
    await trigger401WithReset(() => {
      throw new Error('custom reset failure')
    })

    expect(toastError).toHaveBeenCalledWith('Session expired!')
    expect(consoleError).toHaveBeenCalled()
  })

  test('falls back when reset throws a non-Error value', async () => {
    await trigger401WithReset(() => {
      throw 'reset failed'
    })

    expect(toastError).toHaveBeenCalledWith('Session expired!')
    expect(consoleError).toHaveBeenCalled()
  })

  test('falls back when reset throws an Error with an empty message', async () => {
    await trigger401WithReset(() => {
      throw new Error('')
    })

    expect(toastError).toHaveBeenCalledWith('Session expired!')
    expect(consoleError).toHaveBeenCalled()
  })

  // 中继请求的上游 401 是「渠道 key 失效」，不是本地会话过期：把会话和缓存
  // 一起清掉会把正常登录的用户踢回登录页。调用方用 skipAuthReset 标记中继请求。
  test('relay 401 marked skipAuthReset does not end the local session', async () => {
    const { setSessionExpiredHandler } = await import('../src/lib/api')
    let resetCalls = 0
    let expiredCalls = 0
    setSessionExpiredHandler(() => {
      expiredCalls++
    })
    useAuthStore.setState((state) => ({
      ...state,
      auth: {
        ...state.auth,
        reset: () => {
          resetCalls++
        },
      },
    }))
    const relayAdapter: AxiosAdapter = (config) =>
      Promise.reject({
        config,
        response: {
          status: 401,
          data: { error: { message: 'invalid api key', type: 'invalid_request_error' } },
        },
      })

    await expect(
      api.post(
        '/pg/chat/completions',
        {},
        { adapter: relayAdapter, skipAuthReset: true } as Record<string, unknown>
      )
    ).rejects.toBeTruthy()

    expect(resetCalls).toBe(0)
    expect(expiredCalls).toBe(0)
    setSessionExpiredHandler(null)
  })

  test('gateway 401 still ends the session', async () => {
    const { setSessionExpiredHandler } = await import('../src/lib/api')
    let resetCalls = 0
    let expiredCalls = 0
    setSessionExpiredHandler(() => {
      expiredCalls++
    })
    useAuthStore.setState((state) => ({
      ...state,
      auth: {
        ...state.auth,
        reset: () => {
          resetCalls++
        },
      },
    }))

    await expect(
      api.get('/api/user/self', { adapter: failing401Adapter() })
    ).rejects.toBeTruthy()

    expect(resetCalls).toBe(1)
    expect(expiredCalls).toBe(1)
    setSessionExpiredHandler(null)
  })
})
