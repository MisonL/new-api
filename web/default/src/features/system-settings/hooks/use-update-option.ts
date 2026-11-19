import { useMutation, useQueryClient } from '@tanstack/react-query'
import i18next from 'i18next'
import { toast } from 'sonner'
import { updateSystemOption } from '../api'
import { invalidatedQueryKeys } from './option-invalidation'
import type { UpdateOptionRequest } from '../types'

type UpdateOptionMutationRequest = UpdateOptionRequest & {
  silent?: boolean
}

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

      // 键集合与判定规则集中在 option-invalidation.ts：哪些键被
      // /api/status、/api/notice、/api/pricing 消费，漏一个就是保存后
      // 界面最长 5 分钟不变。
      for (const queryKey of invalidatedQueryKeys(variables.key)) {
        queryClient.invalidateQueries({ queryKey })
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
