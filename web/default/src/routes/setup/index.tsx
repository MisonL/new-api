import { createFileRoute, redirect } from '@tanstack/react-router'
import { SetupWizard } from '@/features/setup'
import { getSetupStatus } from '@/features/setup/api'
import { markSetupCompletedInStatusCache } from '@/features/setup/setup-redirect'

export const Route = createFileRoute('/setup/')({
  beforeLoad: async ({ context }) => {
    const status = await getSetupStatus().catch((error) => {
      if (import.meta.env.DEV) {
        // eslint-disable-next-line no-console
        console.warn('[setup.beforeLoad] failed to fetch setup status', error)
      }
      return null
    })

    if (status?.success && status.data?.status) {
      markSetupCompletedInStatusCache(context.queryClient)
      throw redirect({ to: '/' })
    }
  },
  component: SetupWizard,
})
