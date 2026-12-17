import {
  Check,
  CircleAlert,
  Download,
  LoaderCircle,
  RefreshCw,
  RotateCcw,
  X,
} from 'lucide-react'
import type { CoreDownloads } from '../../hooks/useCoreDownloads'
import { useI18n } from '../../i18n/useI18n'
import { cn } from '../../lib/cn'
import {
  CORE_DOWNLOAD_ERROR_KEYS,
  CORE_DOWNLOAD_STATE_META,
  coreTaskErrorKey,
} from '../../lib/core-download-status'
import {
  isCoreTaskActiveState,
  type CoreArtifact,
  type CoreDownloadTask,
} from '../../lib/core-downloads'
import { formatBytes, formatDateTime } from '../../lib/format'
import { Badge } from '../ui/Badge'
import { Button } from '../ui/Button'
import { IconTile } from '../ui/IconTile'
import { Panel } from '../ui/Panel'
import { Digest } from './Digest'
import { Field } from './Field'

function ErrorNotice({ children }: { children: string }) {
  return (
    <div
      role="alert"
      className="flex items-start gap-2 rounded-xl border border-danger/25 bg-danger-soft px-4 py-3 text-sm leading-6 text-danger"
    >
      <CircleAlert className="mt-0.5 h-4 w-4 shrink-0" aria-hidden="true" />
      <p className="min-w-0">{children}</p>
    </div>
  )
}

function progressPercent(task: CoreDownloadTask): number | null {
  if (task.bytesTotal === null) return null
  return Math.min(100, Math.max(0, Math.round((task.bytesDownloaded / task.bytesTotal) * 100)))
}

function TaskProgress({ task }: { task: CoreDownloadTask }) {
  const { t, locale } = useI18n()
  const downloaded = formatBytes(task.bytesDownloaded, locale)
  const total = task.bytesTotal === null ? null : formatBytes(task.bytesTotal, locale)
  const percent = progressPercent(task)
  const known = total !== null && percent !== null
  const valueText = known
    ? t('cores.downloads.progressAriaKnown', { percent, downloaded, total })
    : t('cores.downloads.progressAriaUnknown', { downloaded })

  return (
    <div className="mt-3 space-y-2">
      <div
        role="progressbar"
        aria-label={t('cores.downloads.progressLabel')}
        aria-valuemin={known ? 0 : undefined}
        aria-valuemax={known ? 100 : undefined}
        aria-valuenow={known ? percent : undefined}
        aria-valuetext={valueText}
        className="h-2 w-full overflow-hidden rounded-full bg-surface-3"
      >
        {known ? (
          <div
            className="h-full rounded-full bg-accent transition-[width] duration-500"
            style={{ width: `${percent}%` }}
          />
        ) : (
          <div className="h-full w-1/3 rounded-full bg-accent/70 motion-safe:animate-pulse" />
        )}
      </div>
      <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 text-xs text-muted">
        <span>
          {known
            ? t('cores.downloads.progressKnown', { downloaded, total })
            : t('cores.downloads.progressUnknown', { downloaded })}
        </span>
        {known ? (
          <span className="font-medium text-foreground">
            {t('cores.downloads.percent', { percent })}
          </span>
        ) : null}
      </div>
    </div>
  )
}

function TaskItem({
  task,
  downloads,
  highlight = false,
}: {
  task: CoreDownloadTask
  downloads: CoreDownloads
  highlight?: boolean
}) {
  const { t, locale } = useI18n()
  const meta = CORE_DOWNLOAD_STATE_META[task.state]
  const active = isCoreTaskActiveState(task.state)
  const canceling = downloads.cancelingId === task.id
  const retryable = task.state === 'failed' || task.state === 'canceled'
  const startingThis =
    downloads.starting !== null &&
    downloads.starting.version === task.version &&
    downloads.starting.arch === task.arch

  return (
    <li
      className={cn(
        'rounded-xl border p-4',
        highlight ? 'border-accent/25 bg-accent-soft/40' : 'border-border/70 bg-surface-2/40',
      )}
    >
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div className="min-w-0 space-y-1">
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
            <code className="font-mono text-sm font-medium text-foreground">{task.version}</code>
            <span className="text-xs text-muted">
              {task.os} / {task.arch}
            </span>
          </div>
          {task.assetName.length > 0 ? (
            <p className="wrap-anywhere font-mono text-[11px] leading-5 text-faint">
              {task.assetName}
            </p>
          ) : null}
          <p className="text-[11px] leading-5 text-faint">
            {t('cores.downloads.updatedAt', { time: formatDateTime(task.updatedAt, locale) })}
          </p>
        </div>
        <Badge tone={meta.tone}>{t(meta.labelKey)}</Badge>
      </div>

      {active ? <TaskProgress task={task} /> : null}

      {task.state === 'succeeded' ? (
        <p className="mt-3 flex items-center gap-1.5 text-xs font-medium leading-5 text-success">
          <Check className="h-3.5 w-3.5" aria-hidden="true" />
          {t('cores.verified')}
        </p>
      ) : null}

      {task.state === 'failed' ? (
        <p className="mt-3 text-sm leading-6 text-danger">
          {t(coreTaskErrorKey(task.errorCode))}
        </p>
      ) : null}

      {active || retryable ? (
        <div className="mt-3 flex flex-wrap items-center gap-2">
          {active ? (
            <Button
              variant="secondary"
              size="sm"
              onClick={() => void downloads.cancel(task.id)}
              disabled={downloads.cancelingId !== null}
              aria-busy={canceling}
              aria-label={t('cores.downloads.cancelAria', {
                version: task.version,
                arch: task.arch,
              })}
            >
              {canceling ? (
                <LoaderCircle className="h-3.5 w-3.5 animate-spin" aria-hidden="true" />
              ) : (
                <X className="h-3.5 w-3.5" aria-hidden="true" />
              )}
              {t(canceling ? 'cores.downloads.canceling' : 'cores.downloads.cancel')}
            </Button>
          ) : null}
          {retryable ? (
            <Button
              variant="secondary"
              size="sm"
              onClick={() => void downloads.retry(task)}
              disabled={downloads.starting !== null}
              aria-busy={startingThis}
              aria-label={t('cores.downloads.retryAria', {
                version: task.version,
                arch: task.arch,
              })}
            >
              {startingThis ? (
                <LoaderCircle className="h-3.5 w-3.5 animate-spin" aria-hidden="true" />
              ) : (
                <RotateCcw className="h-3.5 w-3.5" aria-hidden="true" />
              )}
              {t('cores.downloads.retry')}
            </Button>
          ) : null}
        </div>
      ) : null}
    </li>
  )
}

function ArtifactItem({ artifact }: { artifact: CoreArtifact }) {
  const { t, locale } = useI18n()
  return (
    <li className="rounded-xl border border-border/70 bg-surface-2/40 p-4">
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
          <code className="font-mono text-sm font-medium text-foreground">{artifact.version}</code>
          <span className="text-xs text-muted">
            {artifact.os} / {artifact.arch}
          </span>
        </div>
        <Badge tone="success">
          <Check className="h-3.5 w-3.5" aria-hidden="true" />
          {t('cores.verified')}
        </Badge>
      </div>
      <dl className="mt-4 space-y-4">
        <div className="grid grid-cols-2 gap-4 sm:grid-cols-4">
          <Field label={t('cores.release')}>
            <code>{artifact.version}</code>
          </Field>
          <Field label={t('cores.downloads.platform')}>
            <span>{artifact.os} /</span> <code>{artifact.arch}</code>
          </Field>
          <Field label={t('cores.size')}>
            {formatBytes(artifact.sizeBytes, locale)}
            <span className="ml-1.5 inline-block text-xs font-normal text-muted">
              ({t('cores.bytes', { count: artifact.sizeBytes.toLocaleString(locale) })})
            </span>
          </Field>
          <Field label={t('cores.downloads.downloadedAt')}>
            {formatDateTime(artifact.downloadedAt, locale)}
          </Field>
        </div>
        <div className="grid min-w-0 gap-x-3 gap-y-1 sm:grid-cols-[8rem_1fr] sm:items-baseline">
          <dt className="text-xs font-medium text-muted">{t('cores.asset')}</dt>
          <dd className="min-w-0 wrap-anywhere font-mono text-[13px] leading-6">
            {artifact.assetName}
          </dd>
        </div>
        <Digest sha256={artifact.sha256} />
      </dl>
    </li>
  )
}

/** Download task and verified-artifact panel for the core management page. */
export function DownloadTasks({ downloads }: { downloads: CoreDownloads }) {
  const { t } = useI18n()
  const {
    initialized,
    listLoading,
    listError,
    active,
    recent,
    artifacts,
    artifactsLoaded,
    artifactsError,
    actionError,
    refresh,
  } = downloads

  const statusTask = active ?? recent[0] ?? null
  const statusText = statusTask
    ? t('cores.downloads.statusLine', {
        version: statusTask.version,
        arch: statusTask.arch,
        state: t(CORE_DOWNLOAD_STATE_META[statusTask.state].labelKey),
      })
    : t('cores.downloads.empty')

  return (
    <Panel aria-labelledby="core-downloads-title">
      <div className="flex flex-wrap items-center justify-between gap-3 border-b border-border/70 px-4 py-5 sm:px-6">
        <div className="flex items-center gap-3">
          <IconTile icon={Download} />
          <h2 id="core-downloads-title" className="text-lg font-semibold tracking-tight">
            {t('cores.downloads.title')}
          </h2>
        </div>
        <Button
          variant="secondary"
          size="sm"
          onClick={() => void refresh()}
          disabled={listLoading}
          aria-busy={listLoading}
          aria-label={t('cores.downloads.refreshAria')}
        >
          <RefreshCw
            className={cn('h-3.5 w-3.5', listLoading && 'animate-spin')}
            aria-hidden="true"
          />
          {t('cores.downloads.refresh')}
        </Button>
      </div>

      <div className="space-y-5 px-4 py-5 sm:px-6">
        <p className="text-sm leading-6 text-muted">{t('cores.downloads.description')}</p>

        <p role="status" aria-live="polite" aria-atomic="true" className="sr-only">
          {statusText}
        </p>

        {actionError ? <ErrorNotice>{t(CORE_DOWNLOAD_ERROR_KEYS[actionError])}</ErrorNotice> : null}

        {!initialized && listLoading ? (
          <p role="status" className="flex items-center gap-2 text-sm text-muted">
            <LoaderCircle className="h-4 w-4 animate-spin" aria-hidden="true" />
            {t('cores.downloads.loading')}
          </p>
        ) : null}

        {listError ? <ErrorNotice>{t(CORE_DOWNLOAD_ERROR_KEYS[listError])}</ErrorNotice> : null}

        {initialized && !listError && active === null && recent.length === 0 ? (
          <p className="text-sm text-muted">{t('cores.downloads.empty')}</p>
        ) : null}

        {active !== null ? (
          <section aria-labelledby="core-download-active-heading" className="space-y-2">
            <h3
              id="core-download-active-heading"
              className="text-sm font-semibold tracking-tight text-foreground"
            >
              {t('cores.downloads.active')}
            </h3>
            <ul className="space-y-2">
              <TaskItem task={active} downloads={downloads} highlight />
            </ul>
          </section>
        ) : null}

        {recent.length > 0 ? (
          <section aria-labelledby="core-download-recent-heading" className="space-y-2">
            <h3
              id="core-download-recent-heading"
              className="text-sm font-semibold tracking-tight text-foreground"
            >
              {t('cores.downloads.recent')}
            </h3>
            <ul className="space-y-2">
              {recent.map((task) => (
                <TaskItem key={task.id} task={task} downloads={downloads} />
              ))}
            </ul>
          </section>
        ) : null}

        <section
          aria-labelledby="core-artifacts-heading"
          className="space-y-3 border-t border-border/70 pt-5"
        >
          <div className="space-y-1">
            <h3
              id="core-artifacts-heading"
              className="text-sm font-semibold tracking-tight text-foreground"
            >
              {t('cores.downloads.artifacts.title')}
            </h3>
            <p className="text-xs leading-5 text-muted">
              {t('cores.downloads.artifacts.description')}
            </p>
          </div>

          {artifactsError ? (
            <ErrorNotice>{t(CORE_DOWNLOAD_ERROR_KEYS[artifactsError])}</ErrorNotice>
          ) : null}

          {!artifactsLoaded && !artifactsError ? (
            <p role="status" className="flex items-center gap-2 text-sm text-muted">
              <LoaderCircle className="h-4 w-4 animate-spin" aria-hidden="true" />
              {t('cores.downloads.artifacts.loading')}
            </p>
          ) : null}

          {artifactsLoaded && !artifactsError && artifacts.length === 0 ? (
            <p className="text-sm text-muted">{t('cores.downloads.artifacts.empty')}</p>
          ) : null}

          {artifacts.length > 0 ? (
            <ul className="space-y-3">
              {artifacts.map((artifact) => (
                <ArtifactItem
                  key={`${artifact.version}/${artifact.arch}`}
                  artifact={artifact}
                />
              ))}
            </ul>
          ) : null}
        </section>
      </div>
    </Panel>
  )
}
