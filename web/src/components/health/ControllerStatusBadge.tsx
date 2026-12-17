import * as Tooltip from '@radix-ui/react-tooltip'
import { Link } from 'react-router-dom'
import { useI18n } from '../../i18n/useI18n'
import { HEALTH_ENDPOINT } from '../../lib/api'
import { formatDateTime } from '../../lib/format'
import { CONTROLLER_STATUS_META } from '../../lib/health-status'
import { cn } from '../../lib/cn'
import { useHealthStore, type ControllerStatus } from '../../store/health'

const STATUS_TEXT_CLASS: Record<ControllerStatus, string> = {
  checking: 'text-muted',
  online: 'text-success',
  offline: 'text-danger',
}

/**
 * Compact Controller status pill for the top bar. Reflects the shared health
 * store only — it never invents a state.
 */
export function ControllerStatusBadge() {
  const { t, locale } = useI18n()
  const status = useHealthStore((state) => state.status)
  const lastCheckedAt = useHealthStore((state) => state.lastCheckedAt)
  const meta = CONTROLLER_STATUS_META[status]
  const lastCheckedLabel = lastCheckedAt
    ? formatDateTime(lastCheckedAt, locale)
    : t('health.neverChecked')

  return (
    <Tooltip.Root>
      <Tooltip.Trigger asChild>
        <Link
          to="/"
          className="focus-ring inline-flex h-8 items-center gap-1.5 rounded-full border border-border bg-surface/80 px-2.5 text-xs font-medium transition-colors hover:border-border-strong hover:bg-surface sm:gap-2"
        >
          <span className={cn('h-2 w-2 shrink-0 rounded-full', meta.dotClass)} aria-hidden="true" />
          <span className="hidden text-muted sm:inline">{t('topbar.controller')}</span>
          <span className={cn('font-semibold', STATUS_TEXT_CLASS[status])} aria-live="polite">
            {t(meta.labelKey)}
          </span>
        </Link>
      </Tooltip.Trigger>
      <Tooltip.Portal>
        <Tooltip.Content
          side="bottom"
          align="end"
          sideOffset={8}
          className="z-50 max-w-72 rounded-xl border border-border bg-surface px-3.5 py-2.5 text-xs leading-5 text-muted shadow-2xl shadow-black/20 data-[state=delayed-open]:animate-fade-in data-[state=instant-open]:animate-fade-in"
        >
          <p className="font-medium text-foreground">
            {t('topbar.controller')} · {t(meta.labelKey)}
          </p>
          <p className="mt-1 break-all font-mono text-[11px] text-faint">{HEALTH_ENDPOINT}</p>
          <p className="mt-1 text-[11px] text-faint">
            {t('topbar.controllerTooltip', { time: lastCheckedLabel })}
          </p>
          <Tooltip.Arrow className="fill-surface" width={12} height={6} />
        </Tooltip.Content>
      </Tooltip.Portal>
    </Tooltip.Root>
  )
}
