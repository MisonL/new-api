import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { type Table } from '@/lib/table-compat'
import { CopyButton } from '@/components/copy-button'
import { DataTableBulkActions as BulkActionsToolbar } from '@/components/data-table'
import { type Redemption } from '../types'

type DataTableBulkActionsProps<TData> = {
  table: Table<TData>
}

// 「删除无效兑换码」不在批量工具栏里：工具栏只在有选中行时出现，放在这里会让
// 管理员以为是删选中的这几行，实际调用的是不带任何过滤条件的全局删除
// （DELETE /api/redemption/invalid），一次误点会清空全站已用/禁用/过期码。
// 该操作已挪到页面级按钮，见 redemptions-primary-buttons.tsx。
export function DataTableBulkActions<TData>({
  table,
}: DataTableBulkActionsProps<TData>) {
  const { t } = useTranslation()
  const selectedRows = table.getFilteredSelectedRowModel().rows

  const contentToCopy = useMemo(() => {
    const selectedCodes = selectedRows.map((row) => {
      const redemption = row.original as Redemption
      return `${redemption.name}\t${redemption.key}`
    })
    return selectedCodes.join('\n')
  }, [selectedRows])

  return (
    <BulkActionsToolbar table={table} entityName={t('redemption code')}>
      <CopyButton
        value={contentToCopy}
        variant='outline'
        size='icon'
        className='size-8'
        tooltip={t('Copy selected codes')}
        successTooltip={t('Codes copied!')}
        aria-label={t('Copy selected codes')}
      />
    </BulkActionsToolbar>
  )
}
