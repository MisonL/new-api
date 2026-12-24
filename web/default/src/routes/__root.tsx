import { useEffect } from 'react'
import { type QueryClient } from '@tanstack/react-query'
import {
  createRootRouteWithContext,
  Outlet,
  useNavigate,
  useRouterState,
} from '@tanstack/react-router'
import { ReactQueryDevtools } from '@tanstack/react-query-devtools'
import { TanStackRouterDevtools } from '@tanstack/react-router-devtools'
import { useStatus } from '@/hooks/use-status'
import { useSystemConfig } from '@/hooks/use-system-config'
import { Toaster } from '@/components/ui/sonner'
import { NavigationProgress } from '@/components/navigation-progress'
import { GeneralError } from '@/features/errors/general-error'
import { NotFoundError } from '@/features/errors/not-found-error'
import { shouldRedirectToSetup } from '@/features/setup/setup-redirect'

function canUseDevtoolsLocale(): boolean {
  if (typeof navigator === 'undefined') return false

  try {
    Intl.NumberFormat.supportedLocalesOf([navigator.language])
    return true
  } catch {
    return false
  }
}

function RootComponent() {
  // Load system configuration (logo, system name, etc.) from backend
  useSystemConfig({ autoLoad: true })
  const showDevtools =
    import.meta.env.MODE === 'development' && canUseDevtoolsLocale()
  const { status } = useStatus()
  const navigate = useNavigate()
  const pathname = useRouterState({ select: (s) => s.location.pathname })

  // setup 状态直接复用 /api/status 的 setup 字段（缓存里已有就先同步生效），
  // 不再在 beforeLoad 里额外 await /api/setup：首访渲染不被这趟请求阻塞，
  // 未初始化的实例在状态返回后跳到 /setup（与 classic 的 SetupCheck 同语义）。
  const setupUninitialized = shouldRedirectToSetup(status, pathname)
  useEffect(() => {
    if (setupUninitialized) {
      void navigate({ to: '/setup', replace: true })
    }
  }, [setupUninitialized, navigate])

  return (
    <>
      <NavigationProgress />
      <Outlet />
      <Toaster duration={5000} />
      {showDevtools && (
        <>
          <ReactQueryDevtools buttonPosition='bottom-left' />
          <TanStackRouterDevtools position='bottom-right' />
        </>
      )}
    </>
  )
}

export const Route = createRootRouteWithContext<{
  queryClient: QueryClient
}>()({
  component: RootComponent,
  notFoundComponent: NotFoundError,
  errorComponent: GeneralError,
})
