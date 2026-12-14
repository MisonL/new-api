import { afterEach, describe, expect, test } from 'bun:test'

// zustand 的 persist 中间件在初始化时读取 localStorage；Node 测试环境没有
// window，必须像 auth-store 测试那样先装一个最小实现，否则整个模块初始化
// 失败，之后 import 到的都是未生效的空壳。
const storage = new Map<string, string>()
;(globalThis as unknown as { window: { localStorage: unknown } }).window = {
  localStorage: {
    getItem: (key: string) => storage.get(key) ?? null,
    setItem: (key: string, value: string) => {
      storage.set(key, value)
    },
    removeItem: (key: string) => {
      storage.delete(key)
    },
    clear: () => storage.clear(),
  },
}

const { useSystemConfigStore } = await import(
  '../src/stores/system-config-store'
)
const formModule = await import('../src/features/keys/lib/api-key-form')
const getApiKeyFormDefaultValues = formModule.getApiKeyFormDefaultValues
const transformFormDataToPayload = formModule.transformFormDataToPayload

const originalCurrency = useSystemConfigStore.getState().config.currency
const originalQuotaPerUnit = 500000

function setDisplay(d: Record<string, unknown>) {
  useSystemConfigStore.setState((state) => ({
    ...state,
    config: {
      ...state.config,
      currency: {
        ...state.config.currency,
        quotaPerUnit: originalQuotaPerUnit,
        ...d,
      },
    },
  }))
}

afterEach(() => {
  useSystemConfigStore.setState((state) => ({
    ...state,
    config: { ...state.config, currency: originalCurrency },
  }))
})

// 新建密钥时额度输入框显示的是用户配置的货币单位，默认额度必须按同一单位
// 换算。写死数字 10 会让 CNY（汇率 7）下的默认值变成 ¥10，tokens 模式下
// 直接是 10 个 token。
describe('api key form default quota', () => {
  test('default quota is ten USD expressed in the display currency', () => {
    setDisplay({ quotaDisplayType: 'USD' })
    expect(getApiKeyFormDefaultValues(false).remain_quota_dollars).toBe(10)

    setDisplay({ quotaDisplayType: 'CNY', usdExchangeRate: 7 })
    const cny = getApiKeyFormDefaultValues(false)
    // 默认额度按显示单位换算（$10 × 7 = ¥70 的额度），回程按 tokens 取整，
    // 因此允许一个 token 的取整误差。
    expect(cny.remain_quota_dollars).toBeCloseTo(70, 1)

    const payload = transformFormDataToPayload({
      ...cny,
      unlimited_quota: false,
    })
    expect(Math.abs(payload.remain_quota - 10 * originalQuotaPerUnit)).toBeLessThanOrEqual(1)
  })

  test('default quota in tokens mode is the token amount, not a literal 10', () => {
    setDisplay({ quotaDisplayType: 'TOKENS' })
    const defaults = getApiKeyFormDefaultValues(false)
    expect(defaults.remain_quota_dollars).toBe(10 * originalQuotaPerUnit)
  })
})
