import type { HomePageContentCache } from '../types'

export const HOME_PAGE_CONTENT_STORAGE_KEY = 'home_page_content'

type CacheStorage = Pick<Storage, 'getItem' | 'setItem' | 'removeItem'>

function resolveStorage(): CacheStorage | null {
  if (typeof window === 'undefined') return null
  try {
    return window.localStorage
  } catch {
    return null
  }
}

export function readCachedHomePageContent(
  storage: CacheStorage | null = resolveStorage()
): HomePageContentCache {
  if (!storage) return { found: false, content: '' }
  try {
    const content = storage.getItem(HOME_PAGE_CONTENT_STORAGE_KEY)
    if (content === null) return { found: false, content: '' }
    return { found: true, content }
  } catch {
    return { found: false, content: '' }
  }
}

export function writeCachedHomePageContent(
  content: string,
  storage: CacheStorage | null = resolveStorage()
): void {
  if (!storage) return
  try {
    storage.setItem(HOME_PAGE_CONTENT_STORAGE_KEY, content)
  } catch {
    /* storage may be disabled; the page still renders the fresh content */
  }
}

export function clearCachedHomePageContent(
  storage: CacheStorage | null = resolveStorage()
): void {
  if (!storage) return
  try {
    storage.removeItem(HOME_PAGE_CONTENT_STORAGE_KEY)
  } catch {
    /* storage may be disabled */
  }
}
