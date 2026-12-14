import { beforeEach, describe, expect, test } from 'bun:test'

// 节点测试环境没有 window：用最小实现模拟 localStorage 与全局 window，
// 被测代码只用到 getItem/setItem/removeItem/clear。
const storage = new Map<string, string>()
const localStorageStub = {
  getItem: (key: string) => storage.get(key) ?? null,
  setItem: (key: string, value: string) => {
    storage.set(key, value)
  },
  removeItem: (key: string) => {
    storage.delete(key)
  },
  clear: () => storage.clear(),
}
;(globalThis as unknown as { window: { localStorage: typeof localStorageStub } }).window = {
  localStorage: localStorageStub,
}

// 登录后整份 user（含 setting）会被写入 localStorage，同源脚本可读。通知凭据
// 在站点 Cookie 失效后仍然有效，不能落进本地缓存；通知设置页由服务端重新拉取。
const store = await import('../src/stores/auth-store')
const { auth } = store.useAuthStore.getState()

const userWithSecrets = {
  id: 7,
  username: 'notify-user',
  role: 1,
  setting: {
    notify_type: 'webhook',
    webhook_url: 'https://hooks.example.com/abc',
    webhook_secret: 'whsec_secret_value',
    gotify_url: 'https://gotify.example.com',
    gotify_token: 'gotify_secret_value',
    bark_url: 'https://api.day.app/BARK_DEVICE_KEY/title/body',
    language: 'zh',
  },
}

describe('auth-store persistence', () => {
  beforeEach(() => {
    localStorageStub.clear()
    auth.reset()
  })

  test('setUser does not persist notification credentials', () => {
    auth.setUser(userWithSecrets)

    const raw = localStorageStub.getItem('user')
    expect(raw).not.toBeNull()
    expect(raw as string).not.toContain('whsec_secret_value')
    expect(raw as string).not.toContain('gotify_secret_value')
    expect(raw as string).not.toContain('BARK_DEVICE_KEY')

    const stored = JSON.parse(raw as string)
    expect(stored.setting.language).toBe('zh')
    expect(stored.setting.notify_type).toBe('webhook')
    expect(stored.setting.webhook_secret).toBeUndefined()
    expect(stored.setting.gotify_token).toBeUndefined()
    expect(stored.setting.bark_url).toBeUndefined()
  })

  test('in-memory user keeps the full setting for the current session', () => {
    auth.setUser(userWithSecrets)
    const current = store.useAuthStore.getState().auth.user
    expect(current?.setting?.webhook_secret).toBe('whsec_secret_value')
  })

  test('string settings are parsed and sanitized like object settings', () => {
    // 生产 /api/user/self 的 setting 是 JSON 字符串（model/user.go Setting 为
    // string），清洗必须覆盖这个形态，否则通知凭据原样落盘。
    auth.setUser({
      id: 8,
      username: 's',
      role: 1,
      setting: JSON.stringify({
        language: 'en',
        webhook_secret: 'whsec_string_secret',
        gotify_token: 'gotify_string_secret',
        bark_url: 'https://api.day.app/STRING_DEVICE_KEY/x',
      }),
    })
    const raw = localStorageStub.getItem('user') as string
    expect(raw).not.toContain('whsec_string_secret')
    expect(raw).not.toContain('gotify_string_secret')
    expect(raw).not.toContain('STRING_DEVICE_KEY')

    const stored = JSON.parse(raw)
    expect(typeof stored.setting).toBe('string')
    const parsed = JSON.parse(stored.setting)
    expect(parsed.language).toBe('en')
    expect(parsed.webhook_secret).toBeUndefined()
    expect(parsed.gotify_token).toBeUndefined()
    expect(parsed.bark_url).toBeUndefined()
  })

  test('unparseable string settings are kept out of storage untouched', () => {
    auth.setUser({ id: 9, username: 's', role: 1, setting: 'not-json' })
    const stored = JSON.parse(localStorageStub.getItem('user') as string)
    expect(stored.setting).toBe('not-json')
  })
})
