import { Cpu, RefreshCw } from 'lucide-react'
import { useCallback, useEffect, useState } from 'react'
import { Button } from '../ui/Button'
import { Panel } from '../ui/Panel'
import { useI18n } from '../../i18n/useI18n'
import type { CoreArtifact } from '../../lib/core-downloads'
import {
  fetchCoreRuntime,
  prepareCore,
  type CoreRuntimeStatus,
} from '../../lib/interfaces'

function kindOf(error: unknown): string {
  return typeof error === 'object' && error !== null && 'kind' in error
    ? String((error as { kind: unknown }).kind)
    : 'network'
}

type RuntimePreparePanelProps = {
  artifacts: readonly CoreArtifact[]
  artifactsLoaded: boolean
  onRefreshArtifacts: () => void | Promise<void>
}

export function RuntimePreparePanel({
  artifacts,
  artifactsLoaded,
  onRefreshArtifacts,
}: RuntimePreparePanelProps) {
  const { t } = useI18n()
  const [runtime, setRuntime] = useState<CoreRuntimeStatus | null>(null)
  const [busy, setBusy] = useState(false)
  const [refreshing, setRefreshing] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const loadRuntime = useCallback(async () => {
    try {
      const nextRuntime = await fetchCoreRuntime()
      setRuntime(nextRuntime)
      setError(null)
    } catch (err) {
      const kind = kindOf(err)
      setError(
        kind === 'network'
          ? t('interfaces.errorKind.network')
          : kind === 'timeout'
            ? t('interfaces.errorKind.timeout')
            : kind === 'invalid_response'
              ? t('interfaces.errorKind.invalid_response')
              : t('interfaces.errorKind.internal_error'),
      )
    }
  }, [t])

  useEffect(() => {
    let cancelled = false
    const load = async () => {
      try {
        const nextRuntime = await fetchCoreRuntime()
        if (!cancelled) {
          setRuntime(nextRuntime)
          setError(null)
        }
      } catch (err) {
        if (!cancelled) {
          const kind = kindOf(err)
          setError(
            kind === 'network'
              ? t('interfaces.errorKind.network')
              : kind === 'timeout'
                ? t('interfaces.errorKind.timeout')
                : kind === 'invalid_response'
                  ? t('interfaces.errorKind.invalid_response')
                  : t('interfaces.errorKind.internal_error'),
          )
        }
      }
    }
    void load()
    return () => {
      cancelled = true
    }
  }, [t])

  const refresh = async () => {
    setRefreshing(true)
    setError(null)
    try {
      await Promise.all([loadRuntime(), onRefreshArtifacts()])
    } finally {
      setRefreshing(false)
    }
  }

  const prepare = async () => {
    const candidate = artifacts.find((item) => item.arch === runtime?.arch) ?? artifacts[0]
    if (!candidate) {
      setError(t('interfaces.core.noArtifact'))
      return
    }
    setBusy(true)
    setError(null)
    try {
      const next = await prepareCore(candidate.version)
      setRuntime(next)
    } catch (err) {
      setError(
        kindOf(err) === 'core_not_prepared'
          ? t('interfaces.errorKind.core_not_prepared')
          : t('interfaces.errorKind.internal_error'),
      )
    } finally {
      setBusy(false)
    }
  }

  return (
    <Panel className="p-5 sm:p-6">
      <div className="flex flex-col gap-4 sm:flex-row sm:items-center sm:justify-between">
        <div className="flex items-start gap-3">
          <Cpu className="mt-0.5 h-5 w-5 text-accent" aria-hidden="true" />
          <div>
            <h2 className="text-base font-semibold">{t('interfaces.core.title')}</h2>
            <p className="mt-1 text-sm text-muted">
              {runtime?.running
                ? t('interfaces.core.running', {
                    version: runtime.runningVersion,
                    count: runtime.runningInterfaces,
                  })
                : runtime?.ready
                  ? t('interfaces.core.ready', { version: runtime.version, arch: runtime.arch })
                  : t('interfaces.core.notReady')}
            </p>
            {runtime?.ready && !runtime.running ? (
              <p className="mt-1 text-xs text-muted">{t('interfaces.core.notRunning')}</p>
            ) : null}
            {runtime?.running ? (
              <p className="mt-1 text-xs text-muted">
                {t('interfaces.core.prepared', { version: runtime.version, arch: runtime.arch })}
              </p>
            ) : null}
            {!runtime?.ready ? (
              <p className="mt-1 text-xs text-muted">{t('interfaces.core.prepareHint')}</p>
            ) : null}
          </div>
        </div>
        <div className="flex flex-wrap gap-2">
          <Button
            variant="ghost"
            size="sm"
            onClick={() => void refresh()}
            disabled={busy || refreshing}
          >
            <RefreshCw
              className={refreshing ? 'h-4 w-4 animate-spin' : 'h-4 w-4'}
              aria-hidden="true"
            />
            {t('interfaces.core.refresh')}
          </Button>
          <Button
            variant="primary"
            onClick={() => void prepare()}
            disabled={busy || !artifactsLoaded || artifacts.length === 0}
          >
            {busy
              ? t('common.loading')
              : t(runtime?.ready ? 'interfaces.core.reprepare' : 'interfaces.core.prepare')}
          </Button>
        </div>
      </div>
      {error ? <p className="mt-3 text-sm text-danger">{error}</p> : null}
    </Panel>
  )
}
