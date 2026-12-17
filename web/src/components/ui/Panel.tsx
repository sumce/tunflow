import type { HTMLAttributes } from 'react'
import { cn } from '../../lib/cn'

/** Surface container with the shared panel border, blur and shadow treatment. */
export function Panel({ className, ...props }: HTMLAttributes<HTMLDivElement>) {
  return (
    <div
      className={cn(
        'rounded-2xl border border-border bg-surface/85 shadow-sm backdrop-blur-sm',
        className,
      )}
      {...props}
    />
  )
}
