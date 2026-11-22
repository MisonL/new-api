const HAS_LOCATION =
  typeof globalThis !== 'undefined' && 'location' in globalThis

/**
 * Coerce an upstream-provided media URL (Suno audio_url, image_url, ...) to an
 * http(s) absolute URL, or null when it is unsafe or unparseable. Rejects
 * `javascript:`, `data:`, `blob:`, `file:` and userinfo-bearing URLs: passing
 * such a value to `window.open` executes script in the opener's own origin,
 * which is a cross-account XSS sink because the data comes from an upstream
 * provider response, not from our own API. Relative URLs resolve against the
 * current location when one exists (same origin, http/https by construction).
 */
export function toMediaUrl(raw: string | undefined | null): string | null {
  if (!raw) return null
  const s = raw.trim()
  if (!s) return null
  let url: URL
  try {
    url = HAS_LOCATION
      ? new URL(s, (globalThis as { location: Location }).location.href)
      : new URL(s)
  } catch {
    return null
  }
  if (url.protocol !== 'http:' && url.protocol !== 'https:') {
    return null
  }
  if (url.username || url.password) {
    return null
  }
  return url.toString()
}
