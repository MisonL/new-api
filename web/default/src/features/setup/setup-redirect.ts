import type { QueryClient } from '@tanstack/react-query'

/**
 * An uninitialized instance (status.setup === false) must be sent to /setup.
 * The setup wizard itself is exempt so the redirect cannot loop.
 */
export function shouldRedirectToSetup(
  status: { setup?: boolean } | null | undefined,
  pathname: string
): boolean {
  return status?.setup === false && !pathname.startsWith('/setup')
}

/**
 * Setup 完成后，把根组件读取的 ['status'] 缓存改成已初始化并标记过期。
 *
 * 缓存里的 /api/status 是向导完成前取的（setup:false，5 分钟内视为新鲜）。
 * 不更新它的话，向导跳回 / 后根组件会按旧缓存再跳 /setup，而 /setup 路由的
 * beforeLoad 又按最新状态跳回 /，两边来回弹跳直到缓存过期。
 */
export function markSetupCompletedInStatusCache(
  queryClient: QueryClient
): void {
  // queryKey 与 hooks/use-status.ts、main.tsx 用的是同一个 'status'
  queryClient.setQueryData<Record<string, unknown> | undefined>(
    ['status'],
    (previous) => (previous ? { ...previous, setup: true } : previous)
  )
  void queryClient.invalidateQueries({ queryKey: ['status'] })
}
