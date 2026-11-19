import { useMutation, useQueryClient } from '@tanstack/react-query'
import i18next from 'i18next'
import { toast } from 'sonner'
import { updateSystemOption } from '../api'
import type { UpdateOptionRequest } from '../types'

type UpdateOptionMutationRequest = UpdateOptionRequest & {
  silent?: boolean
}

// Configuration keys that require status refresh. /api/status carries these
// values (see controller/misc.go GetStatus); saving them only invalidates
// ['system-options'], so panels reading useStatus() (announcement bell,
// dashboard api-info/faq/uptime panels, chat presets) kept the old value for
// the 5-minute staleTime. Declaring them here forces a status refetch.
const STATUS_RELATED_KEYS = [
  'theme.frontend',
  'HeaderNavModules',
  'SidebarModulesAdmin',
  'Notice',
  'Chats',
  'console_setting.announcements',
  'console_setting.announcements_enabled',
  'console_setting.api_info',
  'console_setting.api_info_enabled',
  'console_setting.faq',
  'console_setting.faq_enabled',
  'console_setting.uptime_kuma_enabled',
  'LogConsumeEnabled',
  'QuotaPerUnit',
  'USDExchangeRate',
  'DisplayInCurrencyEnabled',
  'DisplayTokenStatEnabled',
  'general_setting.quota_display_type',
  'general_setting.custom_currency_symbol',
  'general_setting.custom_currency_exchange_rate',
]

export function useUpdateOption() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async (request: UpdateOptionMutationRequest) => {
      const { silent: _silent, ...payload } = request
      const data = await updateSystemOption(payload)
      if (!data.success) {
        throw new Error(data.message || i18next.t('Failed to update setting'))
      }
      return data
    },
    onSuccess: (_data, variables) => {
      // Always refresh system-options
      queryClient.invalidateQueries({ queryKey: ['system-options'] })

      // If updating frontend-display-related config, also refresh status
      if (STATUS_RELATED_KEYS.includes(variables.key)) {
        queryClient.invalidateQueries({ queryKey: ['status'] })
      }

      if (!variables.silent) {
        toast.success(i18next.t('Setting updated successfully'))
      }
    },
    onError: (error: Error) => {
      toast.error(error.message || i18next.t('Failed to update setting'))
    },
  })
}
