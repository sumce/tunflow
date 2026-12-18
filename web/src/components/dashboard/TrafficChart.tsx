import { useMemo, useState, type KeyboardEvent as ReactKeyboardEvent, type PointerEvent as ReactPointerEvent } from 'react'
import type { Translate } from '../../i18n/useI18n'
import { formatRate } from '../../lib/format'
import type { DashboardRange, TrafficSeries } from '../../lib/monitor'

const W = 840
const H = 250
const LEFT = 64
const RIGHT = 16
const TOP = 16
const BOTTOM = 30
const PLOT_W = W - LEFT - RIGHT
const PLOT_H = H - TOP - BOTTOM

function clock(at: number, range: DashboardRange, locale: string): string {
  const options: Intl.DateTimeFormatOptions =
    range === '24h'
      ? { month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit' }
      : range === '1h'
        ? { hour: '2-digit', minute: '2-digit' }
        : { hour: '2-digit', minute: '2-digit', second: '2-digit' }
  return new Intl.DateTimeFormat(locale, options).format(new Date(at))
}

function path(points: { x: number; y: number }[]): string {
  return points.map((point, index) => `${index === 0 ? 'M' : 'L'}${point.x.toFixed(2)},${point.y.toFixed(2)}`).join(' ')
}

export function TrafficChart({
  series,
  locale,
  range,
  t,
}: {
  series: TrafficSeries
  locale: string
  range: DashboardRange
  t: Translate
}) {
  const points = series.points
  const [hover, setHover] = useState<number | null>(null)
  const view = useMemo(() => {
    if (points.length === 0) return null
    const firstAt = points[0].at
    const lastAt = points[points.length - 1].at
    const span = Math.max(1, lastAt - firstAt)
    const peak = Math.max(1, ...points.flatMap((point) => [point.uploadBytesPerSec, point.downloadBytesPerSec]))
    const x = (at: number) => LEFT + ((at - firstAt) / span) * PLOT_W
    const y = (value: number) => TOP + PLOT_H - (value / peak) * PLOT_H
    const mapped = points.map((point) => ({
      point,
      x: x(point.at),
      upY: y(point.uploadBytesPerSec),
      downY: y(point.downloadBytesPerSec),
    }))
    return { firstAt, lastAt, peak, mapped }
  }, [points])

  if (!view) {
    return (
      <div className="flex min-h-56 flex-col items-center justify-center gap-2 rounded-xl border border-dashed border-border bg-surface-2/30 px-6 text-center">
        <p className="text-sm font-medium text-foreground">{t('dashboard.chart.empty')}</p>
        <p className="max-w-md text-xs leading-5 text-muted">{t('dashboard.chart.emptyHint')}</p>
      </div>
    )
  }

  const hoverItem = hover === null ? null : view.mapped[hover]
  const pick = (event: ReactPointerEvent<SVGSVGElement>) => {
    const rect = event.currentTarget.getBoundingClientRect()
    if (!rect.width) return
    const target = ((event.clientX - rect.left) / rect.width) * W
    let best = 0
    let distance = Number.POSITIVE_INFINITY
    for (let i = 0; i < view.mapped.length; i++) {
      const delta = Math.abs(view.mapped[i].x - target)
      if (delta < distance) {
        best = i
        distance = delta
      }
    }
    setHover(best)
  }
  const move = (event: ReactKeyboardEvent<SVGSVGElement>) => {
    if (event.key !== 'ArrowLeft' && event.key !== 'ArrowRight') return
    event.preventDefault()
    const next = (hover ?? (event.key === 'ArrowLeft' ? 0 : view.mapped.length - 1)) + (event.key === 'ArrowLeft' ? -1 : 1)
    setHover(Math.min(view.mapped.length - 1, Math.max(0, next)))
  }
  const ticks = [0, 0.25, 0.5, 0.75, 1]
  const latest = points[points.length - 1]
  const hoverLeft = hoverItem ? `${(hoverItem.x / W) * 100}%` : '0%'

  return (
    <div className="space-y-2">
      <div className="relative overflow-hidden" onPointerLeave={() => setHover(null)}>
        <svg
          viewBox={`0 0 ${W} ${H}`}
          preserveAspectRatio="none"
          className="block h-56 w-full touch-pan-y text-foreground outline-none sm:h-64"
          role="img"
          tabIndex={0}
          aria-label={t('dashboard.chart.aria', {
            download: formatRate(latest.downloadBytesPerSec, locale),
            upload: formatRate(latest.uploadBytesPerSec, locale),
          })}
          onPointerMove={pick}
          onPointerDown={pick}
          onKeyDown={move}
          onBlur={() => setHover(null)}
        >
          {ticks.map((ratio) => {
            const y = TOP + PLOT_H * (1 - ratio)
            return (
              <g key={ratio}>
                <line x1={LEFT} x2={W - RIGHT} y1={y} y2={y} stroke="var(--border)" strokeDasharray="3 5" vectorEffect="non-scaling-stroke" />
                <text x={LEFT - 8} y={y + 4} textAnchor="end" fontSize="11" fill="var(--muted)" style={{ fontVariantNumeric: 'tabular-nums' }}>
                  {formatRate(view.peak * ratio, locale)}
                </text>
              </g>
            )
          })}
          <line x1={LEFT} x2={LEFT} y1={TOP} y2={H - BOTTOM} stroke="var(--border-strong)" vectorEffect="non-scaling-stroke" />
          <line x1={LEFT} x2={W - RIGHT} y1={H - BOTTOM} y2={H - BOTTOM} stroke="var(--border-strong)" vectorEffect="non-scaling-stroke" />
          <path
            d={path(view.mapped.map((item) => ({ x: item.x, y: item.upY })))}
            fill="none"
            stroke="var(--accent)"
            strokeWidth="2.2"
            strokeLinejoin="round"
            strokeLinecap="round"
            vectorEffect="non-scaling-stroke"
          />
          <path
            d={path(view.mapped.map((item) => ({ x: item.x, y: item.downY })))}
            fill="none"
            stroke="var(--indigo)"
            strokeWidth="2.2"
            strokeLinejoin="round"
            strokeLinecap="round"
            vectorEffect="non-scaling-stroke"
          />
          {hoverItem && (
            <line
              x1={hoverItem.x}
              x2={hoverItem.x}
              y1={TOP}
              y2={H - BOTTOM}
              stroke="var(--foreground)"
              strokeOpacity="0.38"
              strokeWidth="1"
              vectorEffect="non-scaling-stroke"
            />
          )}
          <text x={LEFT} y={H - 8} fontSize="11" fill="var(--muted)">
            {clock(view.firstAt, range, locale)}
          </text>
          <text x={W - RIGHT} y={H - 8} textAnchor="end" fontSize="11" fill="var(--muted)">
            {clock(view.lastAt, range, locale)}
          </text>
        </svg>
        {hoverItem && (
          <>
            <span
              aria-hidden="true"
              className="pointer-events-none absolute h-2.5 w-2.5 -translate-x-1/2 -translate-y-1/2 rounded-full border-2 border-surface bg-accent"
              style={{ left: hoverLeft, top: `${(hoverItem.upY / H) * 100}%` }}
            />
            <span
              aria-hidden="true"
              className="pointer-events-none absolute h-2.5 w-2.5 -translate-x-1/2 -translate-y-1/2 rounded-full border-2 border-surface bg-indigo"
              style={{ left: hoverLeft, top: `${(hoverItem.downY / H) * 100}%` }}
            />
            <div
              role="tooltip"
              className="pointer-events-none absolute z-10 w-max max-w-[230px] -translate-x-1/2 rounded-lg border border-border-strong bg-surface px-3 py-2 text-xs shadow-lg"
              style={{ left: `clamp(110px, ${hoverLeft}, calc(100% - 110px))`, top: 8 }}
            >
              <div className="mb-1.5 font-medium text-foreground">{clock(hoverItem.point.at, range, locale)}</div>
              <div className="flex items-center justify-between gap-4 text-muted">
                <span className="inline-flex items-center gap-1.5">
                  <span className="h-0.5 w-3 rounded bg-accent" aria-hidden="true" />
                  {t('dashboard.metric.upload')}
                </span>
                <span className="font-mono tabular-nums text-foreground">{formatRate(hoverItem.point.uploadBytesPerSec, locale)}</span>
              </div>
              <div className="mt-1 flex items-center justify-between gap-4 text-muted">
                <span className="inline-flex items-center gap-1.5">
                  <span className="h-0.5 w-3 rounded bg-indigo" aria-hidden="true" />
                  {t('dashboard.metric.download')}
                </span>
                <span className="font-mono tabular-nums text-foreground">{formatRate(hoverItem.point.downloadBytesPerSec, locale)}</span>
              </div>
            </div>
          </>
        )}
      </div>
      <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-muted">
        <div className="flex items-center gap-4">
          <span className="inline-flex items-center gap-1.5"><span className="h-0.5 w-4 rounded bg-accent" aria-hidden="true" />{t('dashboard.metric.upload')} <span className="font-mono tabular-nums text-foreground">{formatRate(latest.uploadBytesPerSec, locale)}</span></span>
          <span className="inline-flex items-center gap-1.5"><span className="h-0.5 w-4 rounded bg-indigo" aria-hidden="true" />{t('dashboard.metric.download')} <span className="font-mono tabular-nums text-foreground">{formatRate(latest.downloadBytesPerSec, locale)}</span></span>
        </div>
        <span>{t('dashboard.chart.hoverHint')}</span>
      </div>
    </div>
  )
}
