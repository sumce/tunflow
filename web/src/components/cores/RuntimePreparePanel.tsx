import { Cpu } from 'lucide-react'
import { useEffect, useState } from 'react'
import { Button } from '../ui/Button'
import { Panel } from '../ui/Panel'
import { useI18n } from '../../i18n/useI18n'
import { fetchCoreArtifacts, type CoreArtifact } from '../../lib/core-downloads'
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

export function RuntimePreparePanel() {
  const { t } = useI18n()
  const [runtime, setRuntime] = useState<CoreRuntimeStatus | null>(null)
  const [artifacts, setArtifacts] = useState<CoreArtifact[]>([])
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    let cancelled = false
    const load = async () => {
      try {
        const [nextRuntime, nextArtifacts] = await Promise.all([
          fetchCoreRuntime(),
          fetchCoreArtifacts(),
        ])
        if (cancelled) return
        setRuntime(nextRuntime)
        setArtifacts(nextArtifacts)
      } catch {
        if (!cancelled) setError(t('interfaces.errorKind.network'))
      }
    }
    void load()
    return () => {
      cancelled = true
    }
  }, [t])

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
              {runtime?.ready
                ? t('interfaces.core.ready', { version: runtime.version, arch: runtime.arch })
                : t('interfaces.core.notReady')}
            </p>
            {!runtime?.ready ? (
              <p className="mt-1 text-xs text-muted">{t('interfaces.core.prepareHint')}</p>
            ) : null}
          </div>
        </div>
        <Button
          variant="primary"
          onClick={() => void prepare()}
          disabled={busy || artifacts.length === 0}
        >
          {busy ? t('common.loading') : t('interfaces.core.prepare')}
        </Button>
      </div>
      {error ? <p className="mt-3 text-sm text-danger">{error}</p> : null}
    </Panel>
  )
}
