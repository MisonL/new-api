import { create } from 'zustand'
import { clearPlaygroundData } from '../features/playground/lib/storage'

export type UserPermissions = {
  sidebar_settings?: boolean
  sidebar_modules?: Record<string, unknown>
}

export interface AuthUser {
  id: number
  username: string
  display_name?: string
  email?: string
  role: number
  status?: number
  group?: string
  quota?: number
  used_quota?: number
  request_count?: number
  aff_code?: string
  aff_count?: number
  aff_quota?: number
  aff_history_quota?: number
  inviter_id?: number
  github_id?: string
  oidc_id?: string
  wechat_id?: string
  telegram_id?: string
  linux_do_id?: string
  setting?: Record<string, unknown> | string
  stripe_customer?: string
  sidebar_modules?: string
  permissions?: UserPermissions
}

interface AuthState {
  auth: {
    user: AuthUser | null
    setUser: (user: AuthUser | null) => void
    reset: () => void
  }
}

/**
 * 写入 localStorage 前剔除的通知凭据字段。
 *
 * 登录后 auth.user 的整份 setting 会被持久化到 localStorage（同源脚本可读）。
 * 其中 webhook_secret / gotify_token / bark_url（URL 里带设备 key）是可直接
 * 用于向外部服务发送消息的凭据：本站 Cookie 失效后它们依然有效。这些字段在
 * 通知设置页由服务端重新拉取，不需要从本地缓存恢复。
 */
const NOTIFICATION_SECRET_SETTING_FIELDS = [
  'webhook_secret',
  'gotify_token',
  'bark_url',
  'webhook_url',
  'gotify_url',
] as const

export function sanitizeUserForStorage(user: AuthUser): AuthUser {
  if (!user.setting) {
    return user
  }
  if (typeof user.setting === 'string') {
    // 生产 /api/user/self 下发的是 JSON 字符串（后端 Setting 为 string），
    // 只处理对象形态等于从不生效。解析后按同一形态写回字符串。
    let parsed: unknown
    try {
      parsed = JSON.parse(user.setting)
    } catch (_error) {
      void _error
      return user
    }
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
      return user
    }
    const setting: Record<string, unknown> = {
      ...(parsed as Record<string, unknown>),
    }
    for (const field of NOTIFICATION_SECRET_SETTING_FIELDS) {
      delete setting[field]
    }
    return { ...user, setting: JSON.stringify(setting) }
  }
  const setting: Record<string, unknown> = { ...user.setting }
  for (const field of NOTIFICATION_SECRET_SETTING_FIELDS) {
    delete setting[field]
  }
  return { ...user, setting }
}

export const useAuthStore = create<AuthState>()((set) => {
  // Restore user info from localStorage
  const initUser = (() => {
    try {
      if (typeof window !== 'undefined') {
        const saved = window.localStorage.getItem('user')
        return saved ? JSON.parse(saved) : null
      }
    } catch {
      // Clear dirty data when parsing fails
      if (typeof window !== 'undefined') {
        window.localStorage.removeItem('user')
      }
    }
    return null
  })()

  return {
    auth: {
      user: initUser,
      setUser: (user) =>
        set((state) => {
          // 持久化失败不能拖垮状态更新：Safari 无痕、存储配额耗尽或被策略
          // 禁用时 setItem 会抛异常。旧写法让它从 set() 里冒出去，调用点在
          // beforeLoad 中就会整页进入 errorComponent，用户看到 500 而非登录页。
          if (typeof window !== 'undefined') {
            try {
              if (user) {
                window.localStorage.setItem(
                  'user',
                  JSON.stringify(sanitizeUserForStorage(user))
                )
              } else {
                window.localStorage.removeItem('user')
              }
            } catch (_error) {
              // 内存中的 user 仍然有效，只是本会话不再跨刷新保留。
              void _error
            }
          }
          return { ...state, auth: { ...state.auth, user } }
        }),
      reset: () =>
        set((state) => {
          if (typeof window !== 'undefined') {
            try {
              window.localStorage.removeItem('user')
            } catch (_error) {
              void _error
            }
            // playground 数据放在与账号无关的全局键下，登出/401 汇聚于此；
            // 不清会让下一个登录的账号看到上一个账号的对话。
            clearPlaygroundData()
          }
          return {
            ...state,
            auth: { ...state.auth, user: null },
          }
        }),
    },
  }
})
