import type { ReactNode } from 'react'
import { cn } from '../../lib/cn'

export type BadgeTone = 'neutral' | 'accent' | 'indigo' | 'success' | 'warning' | 'danger'

const TONE_STYLES: Record<BadgeTone, string> = {
  neutral: 'border-border bg-surface-2/70 text-muted',
  accent: 'border-accent/25 bg-accent-soft text-accent-strong',
  indigo: 'border-indigo/25 bg-indigo-soft text-indigo',
  success: 'border-success/25 bg-success-soft text-success',
  warning: 'border-warning/25 bg-warning-soft text-warning',
  danger: 'border-danger/25 bg-danger-soft text-danger',
}

type BadgeProps = {
  tone?: BadgeTone
  className?: string
  children: ReactNode
}

export function Badge({ tone = 'neutral', className, children }: BadgeProps) {
  return (
    <span
      className={cn(
        'inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap rounded-full border px-2 py-0.5 text-[11px] font-medium leading-5',
        TONE_STYLES[tone],
        className,
      )}
    >
      {children}
    </span>
  )
}
