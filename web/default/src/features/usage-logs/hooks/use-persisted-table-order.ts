import {
  useCallback,
  useEffect,
  useMemo,
  useState,
  type Dispatch,
  type SetStateAction,
} from 'react'
import { normalizeColumnOrder } from '../lib/column-preferences'

function readStoredOrder(
  storageKey: string,
  defaults: readonly string[],
  legacyStorageKeys: readonly string[],
  mapLegacyOrder?: (value: unknown) => unknown
): string[] {
  if (typeof window === 'undefined') return [...defaults]

  for (const key of [storageKey, ...legacyStorageKeys]) {
    try {
      const raw = window.localStorage.getItem(key)
      if (!raw) continue
      const parsed: unknown = JSON.parse(raw)
      const candidate = key === storageKey ? parsed : mapLegacyOrder?.(parsed)
      const normalized = normalizeColumnOrder(candidate, defaults)
      if (normalized.length > 0) return normalized
    } catch {
      // Ignore malformed or unavailable browser storage and use defaults.
    }
  }

  return [...defaults]
}

interface PersistedTableOrderOptions {
  legacyStorageKeys?: readonly string[]
  mapLegacyOrder?: (value: unknown) => unknown
}

export function usePersistedTableOrder(
  tableKey: string,
  defaultOrder: readonly string[],
  options: PersistedTableOrderOptions = {}
): [string[], Dispatch<SetStateAction<string[]>>] {
  const storageKey = `table-column-order:${tableKey}`
  const defaultOrderKey = defaultOrder.join('\u0000')
  const stableDefaults = useMemo(
    () => (defaultOrderKey ? defaultOrderKey.split('\u0000') : []),
    [defaultOrderKey]
  )
  const legacyStorageKeysKey = (options.legacyStorageKeys ?? []).join('\u0000')
  const stableLegacyStorageKeys = useMemo(
    () => (legacyStorageKeysKey ? legacyStorageKeysKey.split('\u0000') : []),
    [legacyStorageKeysKey]
  )
  const mapLegacyOrder = options.mapLegacyOrder
  // 存储键或列定义变化时在渲染期重读本地存储（React 官方推荐的派生写法），
  // 避免 effect 内同步 setState。读取函数返回新数组，因此以输入快照做比较，
  // 不比较数组内容本身。
  const [orderState, setOrderState] = useState(() => ({
    source: {
      storageKey,
      defaults: stableDefaults,
      legacyKeys: stableLegacyStorageKeys,
      mapLegacyOrder,
    },
    order: readStoredOrder(
      storageKey,
      stableDefaults,
      stableLegacyStorageKeys,
      mapLegacyOrder
    ),
  }))
  if (
    orderState.source.storageKey !== storageKey ||
    orderState.source.defaults !== stableDefaults ||
    orderState.source.legacyKeys !== stableLegacyStorageKeys ||
    orderState.source.mapLegacyOrder !== mapLegacyOrder
  ) {
    setOrderState({
      source: {
        storageKey,
        defaults: stableDefaults,
        legacyKeys: stableLegacyStorageKeys,
        mapLegacyOrder,
      },
      order: readStoredOrder(
        storageKey,
        stableDefaults,
        stableLegacyStorageKeys,
        mapLegacyOrder
      ),
    })
  }
  const storedOrder = orderState.order
  const setStoredOrder: Dispatch<SetStateAction<string[]>> = useCallback(
    (action) => {
      setOrderState((prev) => ({
        ...prev,
        order: typeof action === 'function' ? action(prev.order) : action,
      }))
    },
    []
  )
  const normalizedOrder = useMemo(
    () => normalizeColumnOrder(storedOrder, stableDefaults),
    [storedOrder, stableDefaults]
  )

  useEffect(() => {
    try {
      window.localStorage.setItem(storageKey, JSON.stringify(normalizedOrder))
    } catch {
      // Storage can be unavailable in privacy-restricted browser contexts.
    }
  }, [normalizedOrder, storageKey])

  return [normalizedOrder, setStoredOrder]
}
