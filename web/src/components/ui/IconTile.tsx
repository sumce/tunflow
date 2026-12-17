import type { LucideIcon } from 'lucide-react'
import type { HTMLAttributes } from 'react'
import { cn } from '../../lib/cn'

export type IconTone = 'accent' | 'indigo' | 'neutral' | 'success' | 'warning' | 'danger'
export type IconTileSize = 'sm' | 'md' | 'lg'

const TONE_STYLES: Record<IconTone, string> = {
  accent: 'bg-accent-soft text-accent-strong',
  indigo: 'bg-indigo-soft text-indigo',
  neutral: 'bg-surface-2 text-muted',
  success: 'bg-success-soft text-success',
  warning: 'bg-warning-soft text-warning',
  danger: 'bg-danger-soft text-danger',
}

const SIZE_STYLES: Record<IconTileSize, string> = {
  sm: 'h-8 w-8 rounded-lg',
  md: 'h-10 w-10 rounded-xl',
  lg: 'h-11 w-11 rounded-xl',
}

const ICON_SIZE_STYLES: Record<IconTileSize, string> = {
  sm: 'h-4 w-4',
  md: 'h-5 w-5',
  lg: 'h-5 w-5',
}

type IconTileProps = Omit<HTMLAttributes<HTMLSpanElement>, 'children'> & {
  icon: LucideIcon
  tone?: IconTone
  size?: IconTileSize
  iconClassName?: string
}

/** Small tinted icon container shared by cards, banners and status blocks. */
export function IconTile({
  icon: Icon,
  tone = 'accent',
  size = 'md',
  iconClassName,
  className,
  ...props
}: IconTileProps) {
  return (
    <span
      className={cn(
        'flex shrink-0 items-center justify-center',
        TONE_STYLES[tone],
        SIZE_STYLES[size],
        className,
      )}
      {...props}
    >
      <Icon className={cn(ICON_SIZE_STYLES[size], iconClassName)} aria-hidden="true" />
    </span>
  )
}
