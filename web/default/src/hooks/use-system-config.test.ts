import assert from 'node:assert/strict'
import test from 'node:test'

type TestStorage = {
  getItem: (key: string) => string | null
  setItem: (key: string, value: string) => void
  removeItem: (key: string) => void
  clear: () => void
  key: (index: number) => string | null
  readonly length: number
}

function installBrowserStorage(): TestStorage {
  const entries = new Map<string, string>()
  const storage: TestStorage = {
    getItem: (key) => (entries.has(key) ? entries.get(key)! : null),
    setItem: (key, value) => {
      entries.set(key, String(value))
    },
    removeItem: (key) => {
      entries.delete(key)
    },
    clear: () => entries.clear(),
    key: (index) => Array.from(entries.keys())[index] ?? null,
    get length() {
      return entries.size
    },
  }
  Object.defineProperty(globalThis, 'localStorage', {
    value: storage,
    configurable: true,
    writable: true,
  })
  Object.defineProperty(globalThis, 'window', {
    value: { localStorage: storage },
    configurable: true,
    writable: true,
  })
  return storage
}

function restoreGlobal(name: string, saved: PropertyDescriptor | undefined) {
  if (saved) {
    Object.defineProperty(globalThis, name, saved)
  } else {
    Reflect.deleteProperty(globalThis, name)
  }
}

test('syncStatusToSystemConfig 把 /api/status 数据映射进 store 并结束骨架', async () => {
  const savedWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const savedStorage = Object.getOwnPropertyDescriptor(
    globalThis,
    'localStorage'
  )
  installBrowserStorage()
  try {
    const { useSystemConfigStore, selectSystemConfigLoading } =
      await import('../stores/system-config-store')
    const { syncStatusToSystemConfig } = await import('./use-system-config')

    // store 是进程内单例，其它用例可能已经把它标记为已加载
    useSystemConfigStore.setState({ loaded: false })

    assert.equal(
      selectSystemConfigLoading(useSystemConfigStore.getState()),
      true
    )

    syncStatusToSystemConfig({
      system_name: 'Synced Site',
      logo: '/synced.png',
      display_in_currency: false,
      quota_display_type: 'CNY',
      quota_per_unit: '1000',
      usd_exchange_rate: '7.3',
      perf_metrics_enabled: true,
    })

    const state = useSystemConfigStore.getState()
    assert.equal(state.config.systemName, 'Synced Site')
    assert.equal(state.config.logo, '/synced.png')
    assert.equal(state.config.currency.displayInCurrency, false)
    assert.equal(state.config.currency.quotaDisplayType, 'CNY')
    assert.equal(state.config.currency.quotaPerUnit, 1000)
    assert.equal(state.config.currency.usdExchangeRate, 7.3)
    assert.equal(state.config.perfMetricsEnabled, true)
    assert.equal(selectSystemConfigLoading(state), false)
  } finally {
    restoreGlobal('window', savedWindow)
    restoreGlobal('localStorage', savedStorage)
  }
})

test('syncStatusToSystemConfig 无状态数据时也结束骨架且不改配置', async () => {
  const savedWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const savedStorage = Object.getOwnPropertyDescriptor(
    globalThis,
    'localStorage'
  )
  installBrowserStorage()
  try {
    const { useSystemConfigStore, selectSystemConfigLoading } =
      await import('../stores/system-config-store')
    const { syncStatusToSystemConfig } = await import('./use-system-config')

    useSystemConfigStore.setState({ loaded: false })
    const before = useSystemConfigStore.getState().config
    syncStatusToSystemConfig(undefined)

    const state = useSystemConfigStore.getState()
    assert.equal(state.config.systemName, before.systemName)
    assert.equal(selectSystemConfigLoading(state), false)
  } finally {
    restoreGlobal('window', savedWindow)
    restoreGlobal('localStorage', savedStorage)
  }
})
