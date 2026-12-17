import { Check, CircleAlert, Copy, Info } from 'lucide-react'
import { useEffect, useState, type ReactNode } from 'react'
import type { ReleaseState } from '../../hooks/useCoreRelease'
import { useI18n } from '../../i18n/useI18n'
import type { CoreRelease } from '../../lib/api'
import { formatBytes } from '../../lib/format'
import { Badge } from '../ui/Badge'
import { Button } from '../ui/Button'

function Digest({ sha256 }: { sha256: string }) {
  const { t } = useI18n()
  const [feedback, setFeedback] = useState<'idle' | 'copied' | 'failed'>('idle')

  useEffect(() => {
    if (feedback !== 'copied') return
    const timer = window.setTimeout(() => setFeedback('idle'), 2500)
    return () => window.clearTimeout(timer)
  }, [feedback])

  async function copy() {
    try {
      await navigator.clipboard.writeText(sha256)
      setFeedback('copied')
    } catch {
      // The Clipboard API may be unavailable on a router served over HTTP.
      setFeedback('failed')
    }
  }

  return (
    <div className="col-span-full grid min-w-0 grid-cols-[1fr_auto] items-center gap-x-3 gap-y-1 sm:grid-cols-[8rem_1fr_auto]">
      <dt className="text-xs font-medium text-muted">SHA-256</dt>
      <dd className="col-span-2 min-w-0 sm:col-span-1">
        <code className="select-all break-all font-mono text-[13px] leading-6">{sha256}</code>
      </dd>
      <dd className="col-start-2 row-start-1 sm:col-start-3">
        <Button
          size="sm"
          variant="ghost"
          aria-label={t('cores.copyAria')}
          onClick={() => void copy()}
          className="px-2"
        >
          {feedback === 'copied' ? (
            <Check className="h-4 w-4 text-success" aria-hidden="true" />
          ) : (
            <Copy className="h-4 w-4" aria-hidden="true" />
          )}
          {t(feedback === 'copied' ? 'cores.copied' : 'cores.copy')}
        </Button>
      </dd>
      <dd
        role="status"
        className={feedback === 'failed' ? 'col-span-full text-xs leading-5 text-danger' : 'sr-only'}
      >
        {feedback === 'failed' && t('cores.copyFailed')}
        {feedback === 'copied' && t('cores.copied')}
      </dd>
    </div>
  )
}

function Field({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="min-w-0 space-y-1">
      <dt className="text-xs font-medium text-muted">{label}</dt>
      <dd className="wrap-anywhere text-sm font-medium leading-6">{children}</dd>
    </div>
  )
}

function Asset({ release }: { release: CoreRelease }) {
  const { t, locale } = useI18n()
  return (
    <dl className="mt-5 grid grid-cols-2 gap-4 sm:grid-cols-4">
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
        <dd className="min-w-0 wrap-anywhere font-mono text-[13px] leading-6">{release.assetName}</dd>
      </div>
      <Digest sha256={release.sha256} />
    </dl>
  )
}

export function ReleaseDetails({ state }: { state: ReleaseState }) {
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
      {state.status === 'success' && <Asset release={state.release} />}
    </section>
  )
}
