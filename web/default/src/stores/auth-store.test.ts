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
 * auth-store 在模块加载时读取 window.localStorage，playground 清理走裸
 * localStorage；bun test 两者都不提供，必须在 import 之前安装替身。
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

// 键名字面量有意不从 constants 引入：这里钉的是真实落盘键名，
// constants 单方面改名必须让本用例失败，否则老数据会静默残留。
test('auth reset clears playground data so the next account cannot see it', async () => {
  const savedWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const savedStorage = Object.getOwnPropertyDescriptor(
    globalThis,
    'localStorage'
  )
  const storage = installBrowserStorage()
  try {
    storage.setItem('playground_config', '{"model":"prev-account-model"}')
    storage.setItem('playground_messages', '[{"id":"prev-account-message"}]')
    storage.setItem('playground_parameter_enabled', '{"seed":true}')
    storage.setItem('user', '{"id":1,"username":"prev"}')
    storage.setItem('theme', 'dark')

    const { useAuthStore } = await import('./auth-store')
    useAuthStore.getState().auth.reset()

    assert.equal(storage.getItem('playground_config'), null)
    assert.equal(storage.getItem('playground_messages'), null)
    assert.equal(storage.getItem('playground_parameter_enabled'), null)
    assert.equal(storage.getItem('user'), null)
    assert.equal(
      storage.getItem('theme'),
      'dark',
      '其它 localStorage 键不得被误删'
    )
    assert.equal(useAuthStore.getState().auth.user, null)
  } finally {
    // bun test 同进程跑多个文件，全局必须还原，避免别的用例误判"存在浏览器环境"。
    restoreGlobal('window', savedWindow)
    restoreGlobal('localStorage', savedStorage)
  }
})

function restoreGlobal(name: string, saved: PropertyDescriptor | undefined) {
  if (saved) {
    Object.defineProperty(globalThis, name, saved)
  } else {
    Reflect.deleteProperty(globalThis, name)
  }
}
