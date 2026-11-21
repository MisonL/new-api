import i18next from 'i18next'
import { api } from '@/lib/api'
import type {
  LoginPayload,
  LoginResponse,
  Login2FAResponse,
  TwoFAPayload,
  RegisterPayload,
  ApiResponse,
} from './types'

// ============================================================================
// Authentication APIs
// ============================================================================

// ----------------------------------------------------------------------------
// Login & Logout
// ----------------------------------------------------------------------------

// User login with username and password
export async function login(payload: LoginPayload) {
  const turnstile = payload.turnstile ?? ''
  const res = await api.post<LoginResponse>(
    `/api/user/login?turnstile=${turnstile}`,
    {
      username: payload.username,
      password: payload.password,
    }
  )
  return res.data
}

// Two-factor authentication login
export async function login2fa(payload: TwoFAPayload) {
  const res = await api.post<Login2FAResponse>('/api/user/login/2fa', payload)
  return res.data
}

// User logout
export async function logout(): Promise<ApiResponse> {
  const res = await api.get('/api/user/logout')
  return res.data
}

// ----------------------------------------------------------------------------
// Password Management
// ----------------------------------------------------------------------------

// Send password reset email
export async function sendPasswordResetEmail(
  email: string,
  turnstile?: string
): Promise<ApiResponse> {
  const res = await api.get('/api/reset_password', {
    params: { email, turnstile },
  })
  return res.data
}

// ----------------------------------------------------------------------------
// OAuth
// ----------------------------------------------------------------------------

// Start GitHub OAuth flow
export async function githubOAuthStart(clientId: string, state: string) {
  const url = `https://github.com/login/oauth/authorize?client_id=${clientId}&state=${state}&scope=user:email`
  window.open(url)
}

// Get OAuth state for CSRF protection
export async function getOAuthState(): Promise<string> {
  const aff =
    typeof window !== 'undefined' ? (localStorage.getItem('aff') ?? '') : ''
  const res = await api.get('/api/oauth/state', { params: { aff } })
  if (res.data?.success) return res.data.data
  return ''
}

// WeChat login by authorization code. Requires a browser session with a
// matching OAuth state nonce to prevent login CSRF (sending our own code
// to the victim's browser would otherwise log them into our account).
export async function wechatLoginByCode(code: string): Promise<ApiResponse> {
  const state = await getOAuthState()
  if (!state) {
    throw new Error(i18next.t('无法发起微信登录，请刷新页面重试'))
  }
  const res = await api.get('/api/oauth/wechat', { params: { code, state } })
  return res.data
}

// Telegram login with widget-signed parameters. Requires a browser session
// with a matching OAuth state nonce: the signed payload only proves it was
// issued by our bot; it doesn't prove it came from this browser. Sending
// our own signed URL to the victim would otherwise log them into our account.
export async function telegramLoginByParams(
  params: Record<string, string>
): Promise<ApiResponse> {
  const state = await getOAuthState()
  if (!state) {
    throw new Error(i18next.t('无法发起 Telegram 登录，请刷新页面重试'))
  }
  const res = await api.get('/api/oauth/telegram/login', {
    params: { ...params, state },
  })
  return res.data
}

// Telegram bind with widget-signed parameters. Like login, binding must prove
// it comes from this browser: without a matching OAuth state nonce an attacker
// could bind the victim's account to the attacker's Telegram and then log in
// as the victim. Requests JSON so the backend returns a parseable response
// instead of a 302 redirect.
export async function telegramBindByParams(
  params: Record<string, string>
): Promise<ApiResponse> {
  const state = await getOAuthState()
  if (!state) {
    throw new Error(i18next.t('无法发起 Telegram 绑定，请刷新页面重试'))
  }
  const res = await api.get('/api/oauth/telegram/bind', {
    params: { ...params, state },
    headers: { Accept: 'application/json' },
  })
  return res.data
}

// ----------------------------------------------------------------------------
// Registration
// ----------------------------------------------------------------------------

// User registration
export async function register(payload: RegisterPayload): Promise<ApiResponse> {
  const res = await api.post(`/api/user/register`, payload, {
    params: { turnstile: payload.turnstile ?? '' },
  })
  return res.data
}

// Send email verification code
export async function sendEmailVerification(
  email: string,
  turnstile?: string
): Promise<ApiResponse> {
  const res = await api.get('/api/verification', {
    params: { email, turnstile },
  })
  return res.data
}

// Bind email to OAuth account
export async function bindEmail(
  email: string,
  code: string,
  password?: string
): Promise<ApiResponse> {
  const res = await api.post('/api/oauth/email/bind', {
    email,
    code,
    //密码账户必须再次验证当前密码；OAuth账户没有密码，留空即可。
    ...(password ? { password } : {}),
  })
  return res.data
}
