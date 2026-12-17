import {
  CircleCheck,
  CircleExclamationPoint,
  Info,
  LoaderCircle,
  RefreshCw,
  type LucideIcon,
} from 'lucide-react'
import type { ReactNode } from 'react'
import { useI18n } from '../../i18n/useI18n'
import { HEALTH_ENDPOINT } from '../../lib/api'
import { cn } from '../../lib/cn'
import { formatDateTime } from '../../lib/format'
import {
  CONTROLLER_STATUS_META,
  HEALTH_ERROR_KEYS,
  type ControllerStatusTone,
} from '../../lib/health-status'
import { useHealthStore, type ControllerStatus } from '../../store/health'
import { Badge } from '../ui/Badge'
import { Button } from '../ui/Button'
import { IconTile } from '../ui/IconTile'
import { Panel } from '../ui/Panel'

const STATUS_ICONS: Record<ControllerStatus, LucideIcon> = {
  checking: LoaderCircle,
  online: CircleCheck,
  offline: CircleExclamationPoint,
}

const STATUS_BOX_STYLES: Record<ControllerStatusTone, string> = {
  accent: 'border-accent/25 bg-accent-soft',
  success: 'border-success/25 bg-success-soft',
  danger: 'border-danger/25 bg-danger-soft',
}

type MetaProps = {
  label: string
  mono?: boolean
  children: ReactNode
}

function Meta({ label, mono = false, children }: MetaProps) {
  return (
    <div className="min-w-0 space-y-1">
      <dt className="text-[11px] font-medium uppercase tracking-wider text-faint">{label}</dt>
      <dd
        className={cn(
          'break-words text-[13px] leading-5 text-foreground',
          mono && 'font-mono text-xs leading-5',
        )}
      >
        {children}
      </dd>
    </div>
  )
}

/**
 * Overview card that visualizes the real Controller health response.
 * Online, connecting and offline states are derived only from the health
 * endpoint; no runtime metrics are fabricated.
 */
export function ControllerHealthCard() {
  const { t, locale } = useI18n()
  const status = useHealthStore((state) => state.status)
  const data = useHealthStore((state) => state.data)
  const error = useHealthStore((state) => state.error)
  const lastCheckedAt = useHealthStore((state) => state.lastCheckedAt)
  const isRefreshing = useHealthStore((state) => state.isRefreshing)
  const refresh = useHealthStore((state) => state.refresh)

  const meta = CONTROLLER_STATUS_META[status]
  const StatusIcon = STATUS_ICONS[status]
  const lastCheckedLabel = lastCheckedAt
    ? formatDateTime(lastCheckedAt, locale)
    : t('health.neverChecked')
  const errorText = error
    ? t(HEALTH_ERROR_KEYS[error.kind], {
        status: error.httpStatus ?? error.reportedStatus ?? '—',
      })
    : null

  return (
    <Panel className="relative overflow-hidden p-5 sm:p-6" aria-labelledby="controller-health-title">
      <div
        aria-hidden="true"
        className="pointer-events-none absolute -right-20 -top-24 h-64 w-64 rounded-full bg-accent/10 blur-3xl"
      />

      <div className="relative flex flex-col gap-5">
        <div className="flex flex-col gap-4 sm:flex-row sm:items-start sm:justify-between">
          <div className="space-y-2">
            <p className="eyebrow flex items-center gap-2">
              <span className="h-1.5 w-1.5 rounded-full bg-accent" aria-hidden="true" />
              {t('health.eyebrow')}
            </p>
            <h2
              id="controller-health-title"
              className="text-lg font-semibold tracking-tight text-foreground"
            >
              {t('health.title')}
            </h2>
            <p className="max-w-2xl text-sm leading-6 text-muted">{t('health.description')}</p>
          </div>

          <Button
            variant="secondary"
            size="sm"
            onClick={() => void refresh()}
            disabled={isRefreshing}
            aria-label={t('health.refreshAria')}
            aria-busy={isRefreshing}
            className="self-start"
          >
            <RefreshCw
              className={cn('h-3.5 w-3.5', isRefreshing && 'animate-spin')}
              aria-hidden="true"
            />
            {t('health.refresh')}
          </Button>
        </div>

        <div
          role="status"
          aria-live="polite"
          className={cn(
            'flex items-start gap-3.5 rounded-xl border p-4',
            STATUS_BOX_STYLES[meta.tone],
          )}
        >
          <IconTile
            icon={StatusIcon}
            tone={meta.tone}
            size="lg"
            iconClassName={status === 'checking' ? 'animate-spin' : undefined}
          />
          <div className="min-w-0 space-y-1">
            <p className="text-sm font-semibold tracking-tight text-foreground">
              {t(meta.titleKey)}
            </p>
            <p className="text-sm leading-6 text-muted">{t(meta.descriptionKey)}</p>

            {status === 'checking' ? (
              <p className="pt-1 font-mono text-[11px] leading-5 text-faint">
                GET {HEALTH_ENDPOINT}
              </p>
            ) : null}

            {status === 'offline' ? (
              <div className="space-y-1 pt-1.5 text-xs leading-5">
                {errorText ? <p className="font-medium text-danger">{errorText}</p> : null}
                <p className="text-faint">{t('health.offlineHint')}</p>
              </div>
            ) : null}
          </div>
        </div>

        <dl className="grid gap-x-6 gap-y-4 border-t border-border/70 pt-5 sm:grid-cols-2 lg:grid-cols-3">
          <Meta label={t('health.endpointLabel')} mono>
            {HEALTH_ENDPOINT}
          </Meta>
          <Meta label={t('health.nameLabel')} mono>
            {data?.name ?? '—'}
          </Meta>
          <Meta label={t('health.versionLabel')} mono>
            {data?.version ?? '—'}
          </Meta>
          <Meta label={t('health.serverTimeLabel')}>
            {data ? formatDateTime(data.time, locale) : '—'}
          </Meta>
          <Meta label={t('health.checkedAtLabel')}>{lastCheckedLabel}</Meta>
          <Meta label={t('health.statusLabel')}>
            <Badge tone={meta.tone}>
              <span className={cn('h-1.5 w-1.5 rounded-full', meta.dotClass)} aria-hidden="true" />
              {t(meta.labelKey)}
            </Badge>
          </Meta>
        </dl>

        <div className="flex flex-col gap-1.5 text-[11px] leading-5 text-faint">
          <p className="flex items-start gap-1.5">
            <Info className="mt-0.5 h-3.5 w-3.5 shrink-0" aria-hidden="true" />
            {t('health.dataSource')}
          </p>
          <p className="flex items-start gap-1.5">
            <RefreshCw className="mt-0.5 h-3.5 w-3.5 shrink-0" aria-hidden="true" />
            {t('health.pollingNote')}
          </p>
        </div>
      </div>
    </Panel>
  )
}
