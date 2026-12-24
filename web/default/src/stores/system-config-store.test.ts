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

/**
 * system-config-store 通过 zustand persist 在模块加载时读取
 * window.localStorage；bun test 不提供浏览器全局，必须在 import 之前安装替身。
 */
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

test('hydrated system config renders without a header skeleton and keeps loaded persisted', async () => {
  const savedWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const savedStorage = Object.getOwnPropertyDescriptor(
    globalThis,
    'localStorage'
  )
  const storage = installBrowserStorage()
  try {
    storage.setItem(
      'system-config-storage',
      JSON.stringify({
        state: {
          config: {
            systemName: 'Cached Site',
            logo: '/cached.png',
            currency: {
              displayInCurrency: true,
              quotaDisplayType: 'USD',
              quotaPerUnit: 500000,
              usdExchangeRate: 1,
              customCurrencySymbol: '¤',
              customCurrencyExchangeRate: 1,
            },
          },
          loaded: true,
          loadedLogoUrl: '/cached.png',
        },
        version: 0,
      })
    )

    const { useSystemConfigStore, selectSystemConfigLoading } =
      await import('./system-config-store')

    // 显式 rehydrate：bun test 在同一进程里跑多个文件，store 模块可能在本文件
    // 之前就被别的用例加载，模块加载时的自动水合拿不到这里写入的种子数据。
    await useSystemConfigStore.persist.rehydrate()

    const hydrated = useSystemConfigStore.getState()
    assert.equal(hydrated.config.systemName, 'Cached Site')
    assert.equal(
      selectSystemConfigLoading(hydrated),
      false,
      '已持久化的配置不应再显示顶栏骨架'
    )

    // 首次访问没有持久化配置：loaded 为 false，顶栏骨架照常显示，
    // 直到拉取结束后 markLoaded 落下。
    assert.equal(selectSystemConfigLoading({ loaded: false }), true)

    // 首次访问（无持久化配置）时 loaded 为 false，由 markLoaded 结束骨架状态
    // 并把 loaded 落盘，供下一次访问直接跳过骨架。
    useSystemConfigStore.setState({ loaded: false })
    useSystemConfigStore.getState().setConfig({ systemName: 'Fresh Name' })
    assert.equal(
      selectSystemConfigLoading(useSystemConfigStore.getState()),
      true
    )
    useSystemConfigStore.getState().markLoaded()
    const persisted = JSON.parse(
      storage.getItem('system-config-storage') ?? '{}'
    )
    assert.equal(persisted.state.loaded, true)
    assert.equal(persisted.state.config.systemName, 'Fresh Name')
  } finally {
    restoreGlobal('window', savedWindow)
    restoreGlobal('localStorage', savedStorage)
  }
})
