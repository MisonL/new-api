import type { LucideIcon } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { MESSAGE_ACTION_BUTTON_STYLES } from '../constants'

interface MessageActionButtonProps {
  icon: LucideIcon
  label: string
  onClick: () => void
  disabled?: boolean
  className?: string
  variant?: 'default' | 'destructive'
}

export function MessageActionButton({
  icon: Icon,
  label,
  onClick,
  disabled = false,
  className = '',
  variant = 'default',
}: MessageActionButtonProps) {
  const { t } = useTranslation()
  // label 来自 MESSAGE_ACTION_LABELS，值是英文 i18n 键；不经过 t() 时中文
  // 界面会原样显示英文。
  const translatedLabel = t(label)
  const baseStyle =
    variant === 'destructive'
      ? MESSAGE_ACTION_BUTTON_STYLES.DELETE
      : MESSAGE_ACTION_BUTTON_STYLES.BASE

  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <Button
          variant='ghost'
          size='icon'
          className={`${baseStyle} ${className}`}
          onClick={onClick}
          disabled={disabled}
          aria-label={translatedLabel}
        >
          <Icon className={MESSAGE_ACTION_BUTTON_STYLES.ICON} />
        </Button>
      </TooltipTrigger>
      <TooltipContent>
        <p>{translatedLabel}</p>
      </TooltipContent>
    </Tooltip>
  )
}
