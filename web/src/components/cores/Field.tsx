import type { ReactNode } from 'react'

/** Definition-list field used by release and artifact details. */
export function Field({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="min-w-0 space-y-1">
      <dt className="text-xs font-medium text-muted">{label}</dt>
      <dd className="wrap-anywhere text-sm font-medium leading-6">{children}</dd>
    </div>
  )
}
