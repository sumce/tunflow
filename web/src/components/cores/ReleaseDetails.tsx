import { Check, CircleAlert, Download, Info, LoaderCircle } from 'lucide-react'
import type { ReleaseState } from '../../hooks/useCoreRelease'
import { useI18n } from '../../i18n/useI18n'
import { CORE_DOWNLOAD_STATE_META } from '../../lib/core-download-status'
import {
  findCoreArtifact,
  type CoreArtifact,
  type CoreDownloadRequest,
  type CoreDownloadTask,
} from '../../lib/core-downloads'
import type { CoreRelease } from '../../lib/api'
import { formatBytes } from '../../lib/format'
import { Badge } from '../ui/Badge'
import { Button } from '../ui/Button'
import { Digest } from './Digest'
import { Field } from './Field'

export type ReleaseDownloads = {
  starting: CoreDownloadRequest | null
  active: CoreDownloadTask | null
  artifacts: readonly CoreArtifact[]
  onDownload: (release: CoreRelease) => void
}

function Asset({ release, downloads }: { release: CoreRelease; downloads: ReleaseDownloads }) {
  const { t, locale } = useI18n()
  const artifact = findCoreArtifact(downloads.artifacts, release.version, release.arch)
  const matchingActive =
    downloads.active !== null &&
    downloads.active.version === release.version &&
    downloads.active.arch === release.arch
      ? downloads.active
      : null
  const submitting =
    downloads.starting !== null &&
    downloads.starting.version === release.version &&
    downloads.starting.arch === release.arch
  const blocked = downloads.starting !== null || matchingActive !== null

  return (
    <div className="mt-5 space-y-4">
      <dl className="grid grid-cols-2 gap-4 sm:grid-cols-4">
        <Field label={t('cores.release')}>
          <code>{release.version}</code>
        </Field>
        <Field label={t('cores.os')}>
          <span className="capitalize">{release.os}</span>
        </Field>
        <Field label={t('cores.cpu')}>
          <code>{release.arch}</code>
        </Field>
        <Field label={t('cores.size')}>
          {formatBytes(release.sizeBytes, locale)}
          <span className="ml-1.5 inline-block text-xs font-normal text-muted">
            ({t('cores.bytes', { count: release.sizeBytes.toLocaleString(locale) })})
          </span>
        </Field>
        <div className="col-span-full grid min-w-0 gap-x-3 gap-y-1 border-t border-border/70 pt-4 sm:grid-cols-[8rem_1fr] sm:items-baseline">
          <dt className="text-xs font-medium text-muted">{t('cores.asset')}</dt>
          <dd className="min-w-0 wrap-anywhere font-mono text-[13px] leading-6">
            {release.assetName}
          </dd>
        </div>
        <Digest sha256={release.sha256} />
      </dl>

      <div className="flex flex-wrap items-center gap-2 border-t border-border/70 pt-4">
        <Button
          variant="secondary"
          size="sm"
          onClick={() => downloads.onDownload(release)}
          disabled={blocked}
          aria-busy={submitting}
          aria-label={t('cores.downloadAria', { version: release.version, arch: release.arch })}
        >
          {submitting ? (
            <LoaderCircle className="h-3.5 w-3.5 animate-spin" aria-hidden="true" />
          ) : (
            <Download className="h-3.5 w-3.5" aria-hidden="true" />
          )}
          {t(submitting ? 'cores.downloadSubmitting' : 'cores.download')}
        </Button>
        {artifact ? (
          <Badge tone="success">
            <Check className="h-3.5 w-3.5" aria-hidden="true" />
            {t('cores.verified')}
          </Badge>
        ) : null}
        {matchingActive ? (
          <Badge tone={CORE_DOWNLOAD_STATE_META[matchingActive.state].tone}>
            {t(CORE_DOWNLOAD_STATE_META[matchingActive.state].labelKey)}
          </Badge>
        ) : null}
      </div>
    </div>
  )
}

export function ReleaseDetails({
  state,
  downloads,
}: {
  state: ReleaseState
  downloads: ReleaseDownloads
}) {
  const { t } = useI18n()
  const unavailable = state.status === 'error' && state.kind === 'not_found'

  return (
    <section aria-labelledby="release-heading" className="border-t border-border/70 py-5 sm:py-6">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        <h2 id="release-heading" className="text-base font-semibold tracking-tight">
          {t('cores.results')}
        </h2>
        <div role="status" aria-atomic="true" className="text-xs text-muted">
          {state.status === 'idle' && t('cores.idle')}
          {state.status === 'loading' && t('cores.checking')}
          {state.status === 'success' && (
            <Badge tone="success">
              <Check className="h-3.5 w-3.5" aria-hidden="true" />
              {t('cores.success')}
            </Badge>
          )}
          {state.status === 'error' && (
            <Badge tone={unavailable ? 'warning' : 'danger'}>
              {unavailable ? (
                <Info className="h-3.5 w-3.5" aria-hidden="true" />
              ) : (
                <CircleAlert className="h-3.5 w-3.5" aria-hidden="true" />
              )}
              {t(unavailable ? 'cores.unavailable' : 'cores.failed')}
            </Badge>
          )}
        </div>
      </div>
      {state.status === 'error' && (
        <p role="alert" className="mt-3 text-sm leading-6 text-muted">
          {t(`cores.error.${state.kind}`)}
        </p>
      )}
      {state.status === 'success' && <Asset release={state.release} downloads={downloads} />}
    </section>
  )
}
