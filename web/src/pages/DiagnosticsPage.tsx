import { Activity, ArrowDown, ArrowUp, Globe } from 'lucide-react'
import { useEffect, useState } from 'react'
import { PageHeader } from '../components/ui/PageHeader'
import { Panel } from '../components/ui/Panel'
import { Button } from '../components/ui/Button'
import { useI18n } from '../i18n/useI18n'
import { fetchInterfaces, type VirtualInterface } from '../lib/interfaces'
import { fetchNodes, type ProxyNode } from '../lib/nodes'
import { operation, type ExitInfo, type Traffic } from '../lib/operations'

function size(n: number | undefined) {
  if (n === undefined || !Number.isFinite(n)) return '—'
  let i = 0
  while (n >= 1024 && i < 4) {
    n /= 1024
    i++
  }
  return n.toFixed(i ? 1 : 0) + ' ' + ['B', 'KiB', 'MiB', 'GiB', 'TiB'][i]
}

function Chart({ value }: { value: Traffic }) {
  const { t, locale } = useI18n()
  const h = value.history
  const rates = h.slice(1).map((p, i) => {
    const dt = (p.at - h[i].at) / 1000
    return { at: p.at, up: (p.up - h[i].up) / dt, down: (p.down - h[i].down) / dt }
  })
  const latest = rates.at(-1)
  const total = h.at(-1)
  const ceiling = Math.max(1, ...rates.flatMap((p) => [p.up, p.down]))
  const line = (k: 'up' | 'down') =>
    rates
      .map(
        (p) =>
          ((p.at - rates[0].at) / Math.max(1, (latest?.at ?? 0) - rates[0].at)) * 800 +
          ',' +
          (127 - (120 * p[k]) / ceiling),
      )
      .join(' ')
  const time = (at: number) => new Date(at).toLocaleTimeString(locale)
  const con = value.connections
  return (
    <>
      <div className="grid grid-cols-2 gap-4 sm:grid-cols-3">
        {(['up', 'down'] as const).map((k) => (
          <div key={k}>
            <div
              className={
                'flex items-center gap-1 text-xs ' +
                (k === 'up' ? 'text-accent' : 'text-[var(--tf-chart-down,#7286db)]')
              }
            >
              {k === 'up' ? <ArrowUp size={14} /> : <ArrowDown size={14} />}
              {t(k === 'up' ? 'canvas.metricsup' : 'canvas.metricsdown')}
            </div>
            <div className="mt-1 text-lg font-semibold tabular-nums">
              {latest ? size(latest[k]) + '/s' : '—'}
            </div>
            <div className="text-xs text-muted">
              {t(k === 'up' ? 'canvas.totalUp' : 'canvas.totalDown')} {size(total?.[k])}
            </div>
          </div>
        ))}
        <div>
          <p className="text-xs text-muted">{t('canvas.currentOpen')}</p>
          <div className="mt-1 text-lg font-semibold tabular-nums">{con?.open ?? '—'}</div>
          <p className="text-xs text-muted">
            {con ? 'TCP ' + con.tcp + ' · UDP ' + con.udp : t('canvas.metricsunknown')}
          </p>
        </div>
      </div>
      {rates.length > 1 && latest ? (
        <div className="space-y-1">
          <small className="text-muted">{size(ceiling)}/s</small>
          <svg
            viewBox="0 0 800 135"
            role="img"
            aria-label={t('canvas.live')}
            className="h-32 w-full"
            preserveAspectRatio="none"
          >
            {[7, 47, 87, 127].map((y) => (
              <line key={y} x1="0" x2="800" y1={y} y2={y} stroke="var(--border)" strokeDasharray="4 4" />
            ))}
            {(['down', 'up'] as const).map((k) => (
              <polyline
                key={k}
                points={line(k)}
                fill="none"
                stroke={k === 'up' ? 'var(--accent)' : '#7286db'}
                strokeWidth="2.2"
                strokeLinejoin="round"
                vectorEffect="non-scaling-stroke"
              />
            ))}
          </svg>
          <div className="flex justify-between text-xs text-muted">
            <span>{time(rates[0].at)}</span>
            <span>{time(latest.at)}</span>
          </div>
        </div>
      ) : (
        <p className="text-sm text-muted">{t('canvas.noSample')}</p>
      )}
      <div className="flex flex-wrap items-center gap-2 border-t border-border pt-4 text-sm">
        <span className="text-muted">{t('canvas.rulesLive')}</span>
        {con && Object.keys(con.rules).length
          ? Object.entries(con.rules).map(([id, n]) => (
              <span key={id} className="rounded-md bg-accent-soft px-2 py-1 text-accent">
                {id === '$default' ? t('canvas.metricsfallback') : id} · {n}
              </span>
            ))
          : '—'}
      </div>
    </>
  )
}

function ExitProbe() {
  const { t } = useI18n()
  const [items, setItems] = useState<ProxyNode[]>([])
  const [selected, setSelected] = useState('')
  const [result, setResult] = useState<ExitInfo>()
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  useEffect(() => {
    let active = true
    fetchNodes()
      .then((v) => {
        if (active) setItems(v)
      })
      .catch(() => {
        if (active) setError('load')
      })
    return () => {
      active = false
    }
  }, [])
  async function run() {
    setBusy(true)
    setError('')
    setResult(undefined)
    try {
      setResult(await operation<ExitInfo>('nodes/' + encodeURIComponent(selected) + '/exit', 'POST', {}))
    } catch (e) {
      setError(e instanceof Error ? e.message : 'failed')
    } finally {
      setBusy(false)
    }
  }
  return (
    <Panel className="space-y-4 p-5 sm:p-6">
      <h2 className="flex items-center gap-2 font-semibold">
        <Globe size={18} className="text-accent" />
        {t('canvas.probeTitle')}
      </h2>
      <p className="text-sm text-muted">{t('canvas.probeInfo')}</p>
      <div className="flex flex-wrap gap-3">
        <select
          className="focus-ring h-10 min-w-0 grow rounded-lg border border-border-strong bg-surface px-3 text-sm"
          disabled={busy}
          value={selected}
          aria-label={t('canvas.chooseNode')}
          onChange={(e) => {
            setSelected(e.target.value)
            setResult(undefined)
            setError('')
          }}
        >
          <option value="">{t('canvas.chooseNode')}</option>
          {items.map((n) => (
            <option value={n.id} key={n.id}>
              {n.name} · {n.type}
            </option>
          ))}
        </select>
        <Button variant="primary" disabled={!selected || busy} onClick={() => void run()}>
          {busy ? t('common.loading') : t('canvas.probeStart')}
        </Button>
      </div>
      {result && (
        <p role="status" className="break-words text-sm">
          <strong className="font-mono">{result.ip}</strong> ·{' '}
          {[result.country, result.region].filter(Boolean).join(' / ')} · {result.elapsedMs} ms
        </p>
      )}
      {error && (
        <p role="alert" className="text-sm text-danger">
          {t(error === 'forbidden' ? 'canvas.opsDenied' : 'canvas.probeError')}
        </p>
      )}
    </Panel>
  )
}
export function DiagnosticsPage() {
  const { t } = useI18n()
  const [state, setState] = useState<{ list: VirtualInterface[]; traffic: Record<string, Traffic> }>()
  const [failed, setFailed] = useState(false)
  useEffect(() => {
    let live = true
    let timer: number
    async function poll() {
      try {
        if (!document.hidden) {
          const [list, traffic] = await Promise.all([
            fetchInterfaces(),
            operation<Record<string, Traffic>>('metrics'),
          ])
          if (live) {
            setState({ list, traffic })
            setFailed(false)
          }
        }
      } catch {
        if (live) setFailed(true)
      } finally {
        if (live) timer = window.setTimeout(() => void poll(), 2000)
      }
    }
    void poll()
    return () => {
      live = false
      window.clearTimeout(timer)
    }
  }, [])
  return (
    <div className="animate-fade-in space-y-6">
      <PageHeader
        eyebrow={t('nav.group.operations')}
        title={t('nav.diagnostics')}
        description={t('diagnostics.description')}
      />
      <ExitProbe />
      <div className="space-y-2">
        <h2 className="flex items-center gap-2 font-semibold">
          <Activity size={18} className="text-accent" />
          {t('canvas.live')}
        </h2>
        <p className="text-sm leading-relaxed text-muted">{t('canvas.historyHint')}</p>
      </div>
      {failed ? (
        <p role="alert" className="text-danger">
          {t('canvas.opsError')}
        </p>
      ) : !state ? (
        <p>{t('common.loading')}</p>
      ) : state.list.length === 0 ? (
        <Panel className="p-6 text-sm text-muted">{t('canvas.noLive')}</Panel>
      ) : (
        state.list.map((item) => {
          const v = state.traffic[item.id]
          return (
            <Panel key={item.id} className="space-y-5 p-5 sm:p-6">
              <div className="flex flex-wrap items-center justify-between gap-3">
                <h3 className="font-semibold">
                  {item.name}{' '}
                  <span className="font-mono text-xs font-normal text-muted">{item.device}</span>
                </h3>
                <p className="text-xs text-muted">
                  {v && (
                    <>
                      {v.version} · {t(v.dedicated ? 'canvas.liveSingle' : 'canvas.liveMulti')} ·{' '}
                    </>
                  )}
                  {t(
                    item.state === 'error'
                      ? 'interfaces.state.error'
                      : item.state === 'running'
                        ? 'interfaces.state.running'
                        : 'interfaces.state.stopped',
                  )}
                </p>
              </div>
              {v ? (
                <Chart value={v} />
              ) : item.state === 'running' ? (
                <p className="text-muted">{t('canvas.unknown')}</p>
              ) : null}
            </Panel>
          )
        })
      )}
    </div>
  )
}
