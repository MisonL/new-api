// sort-imports-ignore
import './lib/browser-compatibility'
import { StrictMode } from 'react'
import ReactDOM from 'react-dom/client'
import { AxiosError } from 'axios'
import {
  QueryCache,
  QueryClient,
  QueryClientProvider,
} from '@tanstack/react-query'
import { RouterProvider, createRouter } from '@tanstack/react-router'
import i18next from 'i18next'
import { toast } from 'sonner'
import { useAuthStore } from '@/stores/auth-store'
import { getStatus, setSessionExpiredHandler } from '@/lib/api'
import { syncStatusToSystemConfig } from '@/hooks/use-system-config'
import { resetSessionVerified } from '@/routes/_authenticated/route'
import '@/lib/dayjs'
import { applyFaviconToDom } from '@/lib/dom-utils'
import { handleServerError, wasToastShown } from '@/lib/handle-server-error'
import { DirectionProvider } from './context/direction-provider'
import { FontProvider } from './context/font-provider'
import { ThemeProvider } from './context/theme-provider'
import { localeReady } from './i18n/config'
// Generated Routes
import { routeTree } from './routeTree.gen'
// Styles
import './styles/index.css'

// Ensure VChart theme is initialized before any chart mounts (prevents white default theme flash)
// VChart theme is driven by our ThemeProvider (html.light/html.dark) via per-chart `theme` prop.

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      retry: (failureCount, error) => {
        if (failureCount >= 0 && import.meta.env.DEV) return false
        if (failureCount > 3 && import.meta.env.PROD) return false

        return !(
          error instanceof AxiosError &&
          [401, 403].includes(error.response?.status ?? 0)
        )
      },
      refetchOnWindowFocus: import.meta.env.PROD,
      staleTime: 10 * 1000, // 10s
    },
    mutations: {
      onError: (error) => {
        handleServerError(error)
      },
    },
  },
  queryCache: new QueryCache({
    onError: (error) => {
      if (error instanceof AxiosError) {
        if (error.response?.status === 401) {
          if (!wasToastShown(error)) {
            toast.error(i18next.t('Session expired!'))
          }
          useAuthStore.getState().auth.reset()
          // 401 之后走的是 SPA 内跳转，页面不重载：缓存里仍留着上一个
          // 用户的额度、令牌、日志等数据，下一个登录用户在 freshTime
          // 内会直接读到前一个人的 query。必须整缓存清空。
          void queryClient.clear()
          // 请求可能发生在 router 初始化之前，必须由这里带上重定向目标；
          // api 层的统一处理器只负责兜底其它调用路径。
          resetSessionVerified()
          const redirect = `${router.history.location.href}`
          router.navigate({ to: '/sign-in', search: { redirect } })
        }
        if (error.response?.status === 500) {
          // 只提示，不整页跳转。任意后台轮询（useStatus 等）返回 500 就把
          // 用户从填了一半的表单上踢到 /500，损失远大于收益；真正的渲染
          // 错误仍由路由的 errorComponent 承接。
          if (!wasToastShown(error)) {
            toast.error(i18next.t('Internal Server Error!'))
          }
        }
      }
    },
  }),
})

// Create a new router instance
const router = createRouter({
  routeTree,
  context: { queryClient },
  defaultPreload: 'intent',
  defaultPreloadStaleTime: 0,
})

// Register the router instance for type safety
declare module '@tanstack/react-router' {
  interface Register {
    router: typeof router
  }
}

// 任何接口返回 401 都意味着会话已失效。QueryCache 的 onError 只覆盖 TanStack
// Query 发起的请求，axios 直调（充值、提交表单、静默轮询）不会走到那里；
// 这里统一把用户送回登录页，并复位模块级的会话校验标记，让下一次登录重新
// 调用 getSelf。
setSessionExpiredHandler(() => {
  // 与 QueryCache.onError 同规则：SPA 跳转不重载页面，缓存必须清空，
  // 否则下一个登录用户会读到上一个用户的 query 数据。
  void queryClient.clear()
  resetSessionVerified()
  const redirect = `${router.history.location.href}`
  if (router.history.location.pathname.startsWith('/sign-in')) return
  void router.navigate({ to: '/sign-in', search: { redirect } })
})

// Render the app
const rootElement = document.getElementById('root')!
// Set document.title and favicon from cached status, then refresh from network
;(function initSystemBranding() {
  try {
    if (typeof window === 'undefined' || typeof document === 'undefined') return
    const apply = (name: string) => {
      document.title = name
      const metaTitle = document.querySelector(
        'meta[name="title"]'
      ) as HTMLMetaElement | null
      if (metaTitle) metaTitle.setAttribute('content', name)
    }
    // Cache-first
    try {
      const saved = localStorage.getItem('status')
      if (saved) {
        const s = JSON.parse(saved)
        if (s?.system_name) apply(s.system_name)
        if (s?.logo) applyFaviconToDom(s.logo)
      }
    } catch {
      /* empty */
    }
    // Background refresh
    getStatus()
      .then((s) => {
        queryClient.setQueryData(['status'], s)
        syncStatusToSystemConfig(s)
        if (s?.system_name) {
          apply(s.system_name as string)
          try {
            localStorage.setItem('status', JSON.stringify(s))
          } catch {
            /* empty */
          }
        }
        if (s?.logo) applyFaviconToDom(s.logo as string)
      })
      .catch(() => {
        // 请求失败也要结束顶栏骨架，退回默认配置而不是一直挂骨架。
        syncStatusToSystemConfig(undefined)
      })
  } catch {
    /* empty */
  }
})()
function renderApp() {
  if (rootElement.innerHTML) return
  const root = ReactDOM.createRoot(rootElement)
  root.render(
    <StrictMode>
      <QueryClientProvider client={queryClient}>
        <ThemeProvider>
          <FontProvider>
            <DirectionProvider>
              <RouterProvider router={router} />
            </DirectionProvider>
          </FontProvider>
        </ThemeProvider>
      </QueryClientProvider>
    </StrictMode>
  )
}

// 语言包按需加载：先等当前语言的词条就绪再渲染，避免首屏先闪一下英文。
// 状态接口的引导请求已在上面同步发出，不被这里阻塞。
void localeReady.then(renderApp)
