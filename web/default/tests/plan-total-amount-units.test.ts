import { afterEach, describe, expect, test } from 'bun:test'

// zustand 的 persist 中间件在初始化时读取 localStorage；Node 测试环境没有
// window，必须先装一个最小实现，否则模块初始化失败。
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
const planForm = await import('../src/features/subscriptions/lib/plan-form')

const originalCurrency = useSystemConfigStore.getState().config.currency
const quotaPerUnit = 500000

afterEach(() => {
  useSystemConfigStore.setState((state) => ({
    ...state,
    config: { ...state.config, currency: originalCurrency },
  }))
})

function planWithTotal(total: number) {
  return {
    id: 1,
    title: 'Plan',
    price_amount: 10,
    duration_unit: 'month',
    duration_value: 1,
    total_amount: total,
  } as unknown as Parameters<typeof planForm.planToFormValues>[0]
}

// 套餐额度按额度单位存储，列表与购买页用 formatQuota 展示。表单若不换算，
// 同一份套餐在表单里显示 500000、在买家看到的页面上显示 $1，管理员无法核对。
describe('subscription plan total quota units', () => {
  test('form shows plain quota units in USD display mode', () => {
    useSystemConfigStore.setState((state) => ({
      ...state,
      config: {
        ...state.config,
        currency: { ...state.config.currency, quotaDisplayType: 'USD', quotaPerUnit },
      },
    }))
    const values = planForm.planToFormValues(planWithTotal(quotaPerUnit))
    expect(values.total_amount).toBe(1)
    const payload = planForm.formValuesToPlanPayload(values)
    expect(payload.plan.total_amount).toBe(quotaPerUnit)
  })

  test('form converts through the CNY exchange rate in both directions', () => {
    useSystemConfigStore.setState((state) => ({
      ...state,
      config: {
        ...state.config,
        currency: {
          ...state.config.currency,
          quotaDisplayType: 'CNY',
          usdExchangeRate: 7,
          quotaPerUnit,
        },
      },
    }))
    const values = planForm.planToFormValues(planWithTotal(3.5 * quotaPerUnit))
    expect(values.total_amount).toBeCloseTo(3.5 * 7, 6)
    // 回程按额度单位取整，允许一个 token 的误差。
    const payload = planForm.formValuesToPlanPayload(values)
    expect(Math.abs(payload.plan.total_amount - 3.5 * quotaPerUnit)).toBeLessThanOrEqual(1)
  })
})
