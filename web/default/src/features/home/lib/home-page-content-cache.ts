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

export type HomeRenderMode = 'custom' | 'builtin' | 'pending'

/**
 * Decides what the home page body should paint.
 *
 * 'pending' is the first-visit window: the request has not answered and
 * nothing is cached. Painting a bare loading label there hides a landing page
 * that needs no server data at all.
 */
export function resolveHomeRenderMode({
  loaded,
  content,
}: {
  loaded: boolean
  content: string
}): HomeRenderMode {
  if (content) return 'custom'
  if (!loaded) return 'pending'
  return 'builtin'
}

/**
 * Maps a /api/home_page_content response to the value to persist, or null
 * when storage must stay untouched. A successful but empty answer is stored
 * as the empty string so a site without custom home content is recognised on
 * the next visit instead of clearing the key and blocking every first paint.
 */
export function resolveHomePageContentCacheWrite(
  success: boolean,
  data: unknown
): string | null {
  if (!success) return null
  return typeof data === 'string' ? data : ''
}
