import { AlertTriangle } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { errorStatus } from '@/lib/handle-server-error'
import { Button } from '@/components/ui/button'
import { TableEmpty } from './table-empty'

interface TableErrorProps {
  colSpan: number
  onRetry?: () => void
  /**
   * React Query 抛出的失败；仅在 401（会话已失效）时显示「重新登录」。
   * 拦截器此时已复位登录态并送去登录页，这里只补一个明确的出口按钮。
   */
  error?: unknown
}

/**
 * 表格请求失败时的占位行。
 *
 * 列表请求失败不能复用「没有数据」空态：那会告诉用户数据不存在、引导他去改
 * 筛选条件，而真正该做的是重试。这个组件与 TableEmpty 同一视觉语言，只是把
 * 图标、文案和操作换成失败语义。
 */
export function TableError(props: TableErrorProps) {
  const { t } = useTranslation()
  const requiresRelogin = errorStatus(props.error) === 401
  return (
    <TableEmpty
      colSpan={props.colSpan}
      icon={<AlertTriangle className='text-destructive size-6' />}
      title={t('Failed to load data')}
      description={t(
        'The request did not complete. Check your connection and try again.'
      )}
      action={
        requiresRelogin ? (
          <Button
            variant='outline'
            size='sm'
            onClick={() => {
              // 网络 401 时拦截器已复位登录态并送回登录页；这里只负责进入登录页。
              window.location.assign('/sign-in')
            }}
          >
            {t('Sign in again')}
          </Button>
        ) : props.onRetry != null ? (
          <Button variant='outline' size='sm' onClick={props.onRetry}>
            {t('Retry')}
          </Button>
        ) : null
      }
    />
  )
}
