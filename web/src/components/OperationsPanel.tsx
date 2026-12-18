import { useEffect, useState } from 'react'
import { CalendarClock } from 'lucide-react'
import { Panel } from './ui/Panel'
import { Button } from './ui/Button'
import { useI18n } from '../i18n/useI18n'
import { fetchCoreArtifacts } from '../lib/core-downloads'
import { fetchSubscriptions, type Subscription } from '../lib/subscriptions'
import { operation, type Operations, type Schedules } from '../lib/operations'

const field =
  'focus-ring h-10 min-w-0 rounded-lg border border-border-strong bg-surface px-3 text-base sm:text-sm'
export function OperationsPanel() {
  const { t, locale } = useI18n()
  const [state, setState] = useState<Operations>()
  const [versions, setVersions] = useState<string[]>([])
  const [items, setItems] = useState<Subscription[]>([])
  const [choice, setChoice] = useState('')
  const [form, setForm] = useState<Schedules>()
  const [busy, setBusy] = useState(false)
  const [feedback, setFeedback] = useState('')
  const [error, setError] = useState('')
  useEffect(() => {
    let live = true
    Promise.all([operation<Operations>('operations'), fetchSubscriptions(), fetchCoreArtifacts()])
      .then(([op, list, artifacts]) => {
        if (!live) return
        const sources = list.filter((s) => s.kind === 'url')
        const refreshMinutes = Object.fromEntries(
          sources
            .filter((s) => op.config.refreshMinutes[s.id])
            .map((s) => [s.id, op.config.refreshMinutes[s.id]]),
        )
        setState(op)
        setForm({ ...op.config, refreshMinutes })
        setItems(sources)
        const verified = artifacts.filter((a) => a.arch === op.arch).map((a) => a.version)
        setVersions(verified)
        setChoice(verified.find((v) => v !== op.core.selected) ?? verified[0] ?? '')
      })
      .catch(() => {
        if (live) setError('load')
      })
    return () => {
      live = false
    }
  }, [])
  const submit = async (mode: 'activate' | 'save' | 'rollback') => {
    if (!form) return
    const save = mode === 'save'
    if (
      save &&
      Object.values(form.refreshMinutes).some((n) => n < 5 || n > 43200 || !Number.isInteger(n))
    ) {
      setError('interval')
      return
    }
    if (
      (!save || (form.autoActivate && !state?.config.autoActivate)) &&
      !window.confirm(t('canvas.switchInfo'))
    )
      return
    setBusy(true)
    setFeedback('')
    setError('')
    try {
      const result = save
        ? await operation<Operations>('operations', 'PUT', form)
        : await operation<Operations>(
            'core/activate',
            'POST',
            mode === 'activate' ? { version: choice } : { rollback: true },
          )
      setState(result)
      if (save) setForm(result.config)
      setFeedback(t(save ? 'canvas.opsDone' : 'canvas.opsChanged'))
    } catch (e) {
      setError(e instanceof Error ? e.message : 'failed')
    } finally {
      setBusy(false)
    }
  }
  const status = state?.latest.status
  const date = (v: string) => new Date(v).toLocaleString(locale)
  const alert = (code: string) =>
    t(
      code === 'interval'
        ? 'canvas.opsInterval'
        : code === 'forbidden'
          ? 'canvas.opsDenied'
          : code === 'isolation_change'
            ? 'canvas.opsStopped'
            : code === 'apply_failed_restored' || code === 'restored'
              ? 'canvas.opsRestored'
              : code === 'rollback_failed'
                ? 'canvas.opsCritical'
                : 'canvas.opsError',
    )
  return (
    <Panel className="space-y-5 p-5 sm:p-6">
      <div className="flex items-center gap-2">
        <CalendarClock size={18} className="text-accent" />
        <h2 className="text-base font-semibold">{t('canvas.ops')}</h2>
      </div>
      {form && state ? (
        <fieldset disabled={busy} className="grid min-w-0 gap-6 text-sm lg:grid-cols-2">
          <div className="min-w-0 space-y-4">
            <p className="leading-relaxed text-muted">{t('canvas.opsHint')}</p>
            {items.length === 0 ? (
              <p className="text-muted">{t('canvas.emptyURL')}</p>
            ) : (
              <div className="space-y-2">
                <p className="font-medium">{t('canvas.period')}</p>
                {items.map((s) => {
                  const info = state.schedule[s.id]
                  return (
                    <label key={s.id} className="flex items-center justify-between gap-2">
                      <span className="min-w-0 break-words">
                        {s.name}
                        {info && (
                          <small className="block text-muted">
                            {t('canvas.opsNext')} {date(info.next)}{' '}
                            {info.failures > 0 && t('canvas.opsRetry') + ' ' + info.failures}
                          </small>
                        )}
                      </span>
                      <input
                        type="number"
                        min={0}
                        max={43200}
                        className={field + ' w-24 shrink-0'}
                        value={form.refreshMinutes[s.id] ?? 0}
                        onChange={(e) => {
                          const refreshMinutes = { ...form.refreshMinutes }
                          const value = Number(e.target.value)
                          if (value) refreshMinutes[s.id] = value
                          else delete refreshMinutes[s.id]
                          setForm({ ...form, refreshMinutes })
                        }}
                      />
                    </label>
                  )
                })}
              </div>
            )}
            <label className="flex items-center justify-between gap-2 font-medium">
              {t('canvas.hours')}
              <input
                type="number"
                min={0}
                max={720}
                className={field + ' w-24 shrink-0'}
                value={form.coreIntervalHours}
                onChange={(e) => {
                  const hours = Number(e.target.value)
                  setForm({
                    ...form,
                    coreIntervalHours: hours,
                    autoDownload: hours > 0 && form.autoDownload,
                    autoActivate: hours > 0 && form.autoActivate,
                  })
                }}
              />
            </label>
            <div className="flex flex-wrap gap-x-5 gap-y-2">
              <label className="flex items-center gap-2">
                <input
                  type="checkbox"
                  disabled={!form.coreIntervalHours}
                  checked={form.autoDownload}
                  onChange={(e) =>
                    setForm({
                      ...form,
                      autoDownload: e.target.checked,
                      autoActivate: e.target.checked && form.autoActivate,
                    })
                  }
                />
                {t('canvas.autoGet')}
              </label>
              <label className="flex items-center gap-2">
                <input
                  type="checkbox"
                  disabled={!form.autoDownload}
                  checked={form.autoActivate}
                  onChange={(e) => setForm({ ...form, autoActivate: e.target.checked })}
                />
                {t('canvas.autoUse')}
              </label>
            </div>
            <Button variant="primary" onClick={() => void submit('save')}>
              {t('canvas.opsSave')}
            </Button>
            {status && (
              <p className="text-xs text-muted">
                {date(state.latest.at)} · {state.latest.version} ·{' '}
                {status === 'checked'
                  ? t('canvas.opsFresh')
                  : status === 'downloaded'
                    ? t('canvas.opsGet')
                    : status === 'activated'
                      ? t('canvas.opsChanged')
                      : status === 'restored' || status === 'rollback_failed'
                        ? alert(status)
                        : t('canvas.opsFail')}
              </p>
            )}
          </div>
          <div className="min-w-0 space-y-4 border-t border-border pt-5 lg:border-t-0 lg:border-l lg:pt-0 lg:pl-6">
            <div className="flex flex-wrap justify-between gap-2">
              <span className="font-medium">
                {t('canvas.selectedCore')} · {state.arch}
              </span>
              <span className="font-mono">{state.core.selected || '—'}</span>
            </div>
            <p className="leading-relaxed text-muted">{t('canvas.switchInfo')}</p>
            {versions.length ? (
              <div className="flex flex-wrap gap-2">
                <select
                  aria-label={t('canvas.coreList')}
                  className={field + ' grow'}
                  value={choice}
                  onChange={(e) => setChoice(e.target.value)}
                >
                  {versions.map((v) => (
                    <option key={v}>{v}</option>
                  ))}
                </select>
                <Button
                  onClick={() => void submit('activate')}
                  disabled={
                    !choice ||
                    (choice === state.core.selected &&
                      Object.values(state.core.running).every((v) => v === choice))
                  }
                >
                  {t('canvas.activate')}
                </Button>
              </div>
            ) : (
              <p className="text-muted">{t('canvas.opsIdle')}</p>
            )}
            {state.core.previous && (
              <Button onClick={() => void submit('rollback')}>
                {t('canvas.previousCore')} {state.core.previous}
              </Button>
            )}
          </div>
        </fieldset>
      ) : (
        !error && <p>{t('common.loading')}</p>
      )}
      {error && (
        <p role="alert" className="text-sm text-danger">
          {alert(error)}
        </p>
      )}
      {feedback && (
        <p role="status" className="text-sm text-accent">
          {feedback}
        </p>
      )}
    </Panel>
  )
}
