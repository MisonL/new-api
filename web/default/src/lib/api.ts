import axios from 'axios'
import i18next from 'i18next'
import { toast } from 'sonner'
import { useAuthStore } from '@/stores/auth-store'
import { markToastShown } from '@/lib/handle-server-error'
import {
  applyReadonlyRequestGuard,
  installReadonlyFetchGuard,
  installReadonlyXHRGuard,
} from '@/lib/readonly-guard'

// ============================================================================
// Axios Instance Configuration
// ============================================================================

// Base URL: empty string for same-origin API requests
const baseURL = ''

// 默认 30s 超时：上游或网关挂住时请求必须有终点，否则页面既拿不到错误
// 也没有重试机会。确实更慢的端点（渠道测试、拉取模型、上游同步等）在
// 调用点用 timeout 显式放宽，见 features/channels/api.ts 等。
export const DEFAULT_API_TIMEOUT_MS = 30_000

// Create axios instance with default config
export const api = axios.create({
  baseURL,
  withCredentials: true, // Include cookies in cross-origin requests
  timeout: DEFAULT_API_TIMEOUT_MS,
  headers: {
    'Cache-Control': 'no-store', // Prevent caching
  },
})

// Read-only frontend guard. AGENTS.md section 7 requires the request layer to
// block unsafe methods and high-risk entry points itself, because the nginx
// read-only proxy only sees the HTTP method and several gateway endpoints are
// registered as GET while writing state. No-op unless the read-only mode env
// var is set. The global fetch patch covers call sites that do not go through
// this instance (the Ollama pull stream, the status bootstrap) so a future
// direct fetch cannot silently reopen the hole.
applyReadonlyRequestGuard(api)
installReadonlyFetchGuard()
installReadonlyXHRGuard()

// ============================================================================
// Request Deduplication
// ============================================================================

// Deduplicate concurrent GET requests to the same URL
// Prevents multiple identical requests from being sent simultaneously
const inFlightGet = new Map<string, Promise<unknown>>()
const originalGet = api.get.bind(api)

api.get = ((url: string, config = {}) => {
  const disableDuplicate = (config as unknown as Record<string, unknown>)
    ?.disableDuplicate
  if (disableDuplicate) return originalGet(url, config)

  // A request carrying an AbortSignal must keep its own lifecycle. A shared
  // promise cannot honour two independent abort lifecycles: the joiner's
  // signal never reaches the request, and the creator's abort cancels every
  // joiner with it. Callers that opt into cancellation therefore skip the
  // dedup map entirely; signal-less duplicates (the case the map exists for)
  // are still merged.
  if ((config as { signal?: AbortSignal }).signal)
    return originalGet(url, config)

  const params = (config as unknown as Record<string, unknown>)?.params
    ? JSON.stringify((config as unknown as Record<string, unknown>).params)
    : '{}'
  const key = `${url}?${params}`

  // Return existing in-flight request if available
  if (inFlightGet.has(key)) return inFlightGet.get(key)!

  // Create new request and clean up after completion
  const req = originalGet(url, config).finally(() => inFlightGet.delete(key))
  inFlightGet.set(key, req)
  return req
}) as typeof api.get

// ============================================================================
// Session Expiry
// ============================================================================

// 401 只重置 store 不导航时，页面上的轮询接口会继续 401，用户留在已登录布局的
// 空壳里，只有下一次导航才会被踢出。main.tsx 注册的处理器负责离开受保护页面；
// 由 api 层回调而不是直接 import router，避免 axios 实例与路由模块互相依赖。
let sessionExpiredHandler: (() => void) | null = null

export function setSessionExpiredHandler(handler: (() => void) | null) {
  sessionExpiredHandler = handler
}

// ============================================================================
// Response Interceptor
// ============================================================================

// Handle business logic errors and HTTP errors globally
api.interceptors.response.use(
  (response) => {
    const skipBusiness = (response.config as unknown as Record<string, unknown>)
      ?.skipBusinessError

    // Unified business response format: { success, message, data }
    if (
      !skipBusiness &&
      response &&
      response.data &&
      typeof response.data.success === 'boolean'
    ) {
      if (!response.data.success) {
        // Show error toast for business failures
        const msg = response.data.message || i18next.t('Request failed')
        toast.error(msg)
      }
    }
    return response
  },
  (error) => {
    const skip = error?.config?.skipErrorHandler
    // 中继请求（/pg/chat/completions 等）的 401 来自上游渠道，不是本地会话
    // 过期：调用方用 skipAuthReset 标记，避免把正常用户踢回登录页。
    const skipAuthReset = error?.config?.skipAuthReset === true
    const status = error?.response?.status

    if (status === 401 && !skipAuthReset) {
      try {
        useAuthStore.getState().auth.reset()
      } catch (resetError) {
        // eslint-disable-next-line no-console
        console.error('Auth reset failed:', resetError)
      }
      // 会话已失效与是否弹提示无关：静默请求同样要离开受保护页面。
      sessionExpiredHandler?.()
      if (!skip) {
        markToastShown(error)
        toast.error(i18next.t('Session expired!'))
      }
    } else if (!skip) {
      // Other errors: show error message from response or default.
      // 304 carries no body, so axios' status text would surface verbatim;
      // give it the specific not-modified wording instead.
      const msg =
        status === 304
          ? i18next.t('Content not modified!')
          : error?.response?.data?.message ||
            error?.message ||
            i18next.t('Request failed')
      markToastShown(error)
      toast.error(msg)
    }
    return Promise.reject(error)
  }
)

// ============================================================================
// Common Headers Utility
// ============================================================================

/**
 * Get user ID from localStorage
 */
function getUserId(): string | null {
  try {
    if (typeof window !== 'undefined') {
      return window.localStorage.getItem('uid')
    }
  } catch {
    /* empty */
  }
  return null
}

/**
 * Get common request headers (for both axios and SSE requests)
 */
export function getCommonHeaders(): Record<string, string> {
  const headers: Record<string, string> = {
    'Content-Type': 'application/json',
  }

  const uid = getUserId()
  if (uid) {
    headers['New-Api-User'] = uid
  }

  return headers
}

// ============================================================================
// Request Interceptor
// ============================================================================

// Attach user ID header for all requests
api.interceptors.request.use((config) => {
  const uid = getUserId()
  if (uid) {
    // Custom header for user identification
    ;(config.headers as Record<string, string>)['New-Api-User'] = uid
  }
  return config
})

// ============================================================================
// Common API Functions
// ============================================================================

// ----------------------------------------------------------------------------
// User APIs
// ----------------------------------------------------------------------------

// Get current user info
export async function getSelf() {
  const res = await api.get('/api/user/self', {
    // Avoid global 401 toast during guards/preloads
    skipErrorHandler: true,
  } as Record<string, unknown>)
  return res.data
}

// Get user available models
export async function getUserModels(): Promise<{
  success: boolean
  message?: string
  data?: string[]
}> {
  const res = await api.get('/api/user/models')
  return res.data
}

// Get user groups with descriptions and ratios
export async function getUserGroups(): Promise<{
  success: boolean
  message?: string
  data?: Record<string, { desc: string; ratio: number | string }>
}> {
  const res = await api.get('/api/user/self/groups')
  return res.data
}

// ----------------------------------------------------------------------------
// System APIs
// ----------------------------------------------------------------------------

// Get system status
export async function getStatus() {
  const res = await api.get('/api/status')
  return res.data?.data as Record<string, unknown>
}

// Get system notice
export async function getNotice(): Promise<{
  success: boolean
  message?: string
  data?: string
}> {
  const res = await api.get('/api/notice')
  return res.data
}

// ----------------------------------------------------------------------------
// 2FA Management APIs
// ----------------------------------------------------------------------------

// Get 2FA status
export async function get2FAStatus() {
  const res = await api.get('/api/user/2fa/status')
  return res.data
}

// Setup 2FA
export async function setup2FA() {
  const res = await api.post('/api/user/2fa/setup')
  return res.data
}

// Enable 2FA with verification code
export async function enable2FA(code: string) {
  const res = await api.post('/api/user/2fa/enable', { code })
  return res.data
}

// Disable 2FA with verification code
export async function disable2FA(code: string) {
  const res = await api.post('/api/user/2fa/disable', { code })
  return res.data
}

// Regenerate 2FA backup codes
export async function regenerate2FABackupCodes(code: string) {
  const res = await api.post('/api/user/2fa/backup_codes', { code })
  return res.data
}
