import {
  Activity,
  AlertCircle,
  AlertTriangle,
  ArrowDown,
  ArrowUp,
  ArrowUpRight,
  CheckCircle2,
  ChevronRight,
  Clock3,
  Cpu,
  Database,
  Download,
  Gauge,
  HardDrive,
  Info,
  Link2,
  MemoryStick,
  Network,
  Play,
  RefreshCw,
  Router,
  Square,
  Workflow,
  type LucideIcon,
} from 'lucide-react'
import { useState } from 'react'
import { Link } from 'react-router-dom'
import { FirstRunGuide } from '../components/overview/FirstRunGuide'
import { TrafficChart } from '../components/dashboard/TrafficChart'
import { Badge, type BadgeTone } from '../components/ui/Badge'
import { Button } from '../components/ui/Button'
import { IconTile, type IconTone } from '../components/ui/IconTile'
import { PageHeader } from '../components/ui/PageHeader'
import { Panel } from '../components/ui/Panel'
import { buttonStyles } from '../components/ui/buttonStyles'
import { useDashboard } from '../hooks/useDashboard'
import type { MessageKey } from '../i18n'
import { useI18n, type Translate } from '../i18n/useI18n'
import { cn } from '../lib/cn'
import { formatBytes, formatDateTime, formatRate } from '../lib/format'
import { startInterface, stopInterface } from '../lib/interfaces'
import {
  DASHBOARD_RANGES,
  type DashboardEvent,
  type DashboardInterface,
  type DashboardRange,
  type DashboardSummary,
  type SystemStatus,
} from '../lib/monitor'
import { useHealthStore } from '../store/health'

function formatDuration(total: number | null | undefined): string {
  if (total === null || total === undefined || !Number.isFinite(total)) return '—'
  const s = Math.max(0, Math.floor(total))
  const days = Math.floor(s / 86400)
  const hours = Math.floor((s % 86400) / 3600)
  const minutes = Math.floor((s % 3600) / 60)
  const seconds = s % 60
  if (days > 0) return `${days}d ${hours}h`
  if (hours > 0) return `${hours}h ${minutes}m`
  if (minutes > 0) return `${minutes}m ${seconds}s`
  return `${seconds}s`
}

function unavailable(t: Translate): string {
  return t('dashboard.unavailable')
}

function rateOrUnavailable(value: number | null | undefined, locale: string, t: Translate): string {
  return value === null || value === undefined ? unavailable(t) : formatRate(value, locale)
}

function exitLabel(item: DashboardInterface, t: Translate): string {
  if (item.currentExitId === 'action:direct') return t('dashboard.action.direct')
  if (item.currentExitId === 'action:reject') return t('dashboard.action.reject')
  if (item.currentExitId === 'action:original') return t('dashboard.action.original')
  return item.currentExit || unavailable(t)
}

function SummaryCard({
  icon: Icon,
  tone,
  label,
  value,
  detail,
  unavailableValue = false,
}: {
  icon: LucideIcon
  tone: IconTone
  label: string
  value: string
  detail: string
  unavailableValue?: boolean
}) {
  return (
    <div className="flex min-h-[110px] flex-col justify-between gap-2 rounded-2xl border border-border bg-surface/90 p-4 shadow-sm">
      <div className="flex items-center gap-2 text-xs font-medium text-muted">
        <IconTile icon={Icon} tone={tone} size="sm" />
        <span>{label}</span>
      </div>
      <div
        className={cn(
          'font-mono text-[22px] font-semibold leading-7 tracking-tight tabular-nums',
          unavailableValue ? 'font-sans text-base text-muted' : 'text-foreground',
        )}
      >
        {value}
      </div>
      <div className="text-[11px] leading-4 text-muted">{detail}</div>
    </div>
  )
}

function SummaryCards({
  summary,
  locale,
  t,
}: {
  summary: DashboardSummary
  locale: string
  t: Translate
}) {
  const today = summary.todayUploadBytes + summary.todayDownloadBytes
  const total = summary.totalUploadBytes + summary.totalDownloadBytes
  const nodeUnknown = summary.untestedNodes
  return (
    <section aria-label={t('dashboard.summary.title')} className="grid grid-cols-2 gap-3 lg:grid-cols-4">
      <SummaryCard
        icon={ArrowDown}
        tone="indigo"
        label={t('dashboard.metric.download')}
        value={rateOrUnavailable(summary.downloadBytesPerSec, locale, t)}
        unavailableValue={summary.downloadBytesPerSec === null}
        detail={t('dashboard.metric.liveNow')}
      />
      <SummaryCard
        icon={ArrowUp}
        tone="accent"
        label={t('dashboard.metric.upload')}
        value={rateOrUnavailable(summary.uploadBytesPerSec, locale, t)}
        unavailableValue={summary.uploadBytesPerSec === null}
        detail={t('dashboard.metric.liveNow')}
      />
      <SummaryCard
        icon={Download}
        tone="indigo"
        label={t('dashboard.metric.today')}
        value={formatBytes(today, locale)}
        detail={t('dashboard.metric.todayDetail', { up: formatBytes(summary.todayUploadBytes, locale), down: formatBytes(summary.todayDownloadBytes, locale) })}
      />
      <SummaryCard
        icon={Database}
        tone="neutral"
        label={t('dashboard.metric.total')}
        value={formatBytes(total, locale)}
        detail={t('dashboard.metric.totalDetail', { up: formatBytes(summary.totalUploadBytes, locale), down: formatBytes(summary.totalDownloadBytes, locale) })}
      />
      <SummaryCard
        icon={Link2}
        tone="accent"
        label={t('dashboard.metric.connections')}
        value={summary.connections === null ? unavailable(t) : summary.connections.toLocaleString(locale)}
        unavailableValue={summary.connections === null}
        detail={t('dashboard.metric.connectionsHint')}
      />
      <SummaryCard
        icon={Network}
        tone="success"
        label={t('dashboard.metric.activeInterfaces')}
        value={`${summary.activeInterfaces} / ${summary.totalInterfaces}`}
        detail={t('dashboard.metric.activeInterfacesHint')}
      />
      <SummaryCard
        icon={CheckCircle2}
        tone="success"
        label={t('dashboard.metric.availableNodes')}
        value={summary.availableNodes === null ? unavailable(t) : summary.availableNodes.toLocaleString(locale)}
        unavailableValue={summary.availableNodes === null}
        detail={nodeUnknown === null ? t('dashboard.metric.nodesUnknown') : t('dashboard.metric.nodesUntested', { count: nodeUnknown })}
      />
      <SummaryCard
        icon={AlertTriangle}
        tone={summary.abnormalNodes ? 'danger' : 'warning'}
        label={t('dashboard.metric.abnormalNodes')}
        value={summary.abnormalNodes === null ? unavailable(t) : summary.abnormalNodes.toLocaleString(locale)}
        unavailableValue={summary.abnormalNodes === null}
        detail={t('dashboard.metric.abnormalHint')}
      />
    </section>
  )
}

function SystemPanel({ system, t, locale }: { system: SystemStatus; t: Translate; locale: string }) {
  const health = useHealthStore((state) => state.data)
  const healthStatus = useHealthStore((state) => state.status)
  const host = system.host
  const cpu = host.cpuPercent
  const memory = host.memoryPercent
  const mihomoTone: BadgeTone = system.mihomo.available && system.mihomo.running ? 'success' : system.mihomo.available ? 'warning' : 'neutral'
  const netifdTone: BadgeTone = system.netifd.loaded ? 'success' : system.netifd.compatibilityMode ? 'warning' : 'neutral'
  const netifdLabel = system.netifd.loaded
    ? t('dashboard.netifd.loaded')
    : system.netifd.compatibilityMode
      ? t('dashboard.netifd.compatibility')
      : t('dashboard.netifd.unavailable')
  const cpuText = cpu === undefined ? (host.available ? t('dashboard.metric.sampling') : unavailable(t)) : `${cpu.toFixed(1)}%`
  const memoryText = memory === undefined ? unavailable(t) : `${memory.toFixed(1)}%`
  return (
    <Panel className="flex flex-col p-4 sm:p-5">
      <div className="flex items-start justify-between gap-3">
        <div className="flex items-start gap-3">
          <IconTile icon={Gauge} tone="accent" size="md" />
          <div>
            <h2 className="text-base font-semibold tracking-tight text-foreground">{t('dashboard.system.title')}</h2>
            <p className="mt-1 text-xs leading-5 text-muted">{t('dashboard.system.description')}</p>
          </div>
        </div>
        <span className="whitespace-nowrap text-[11px] text-muted">{formatDateTime(system.collectedAt, locale)}</span>
      </div>

      <div className="mt-4 grid grid-cols-2 gap-3">
        <div className="rounded-xl border border-border/80 bg-surface-2/45 p-3">
          <div className="flex items-center gap-1.5 text-xs text-muted"><Cpu className="h-3.5 w-3.5 text-accent" aria-hidden="true" />{t('dashboard.system.cpu')}</div>
          <div className="mt-1 font-mono text-xl font-semibold tabular-nums">{cpuText}</div>
          <div className="mt-2 h-1.5 overflow-hidden rounded-full bg-surface-3" aria-hidden="true">
            <div className="h-full rounded-full bg-accent transition-[width] duration-500" style={{ width: `${Math.min(100, Math.max(0, cpu ?? 0))}%` }} />
          </div>
          <div className="mt-1.5 text-[11px] text-muted">{host.cpuCount ? t('dashboard.system.cores', { count: host.cpuCount }) : unavailable(t)}</div>
        </div>
        <div className="rounded-xl border border-border/80 bg-surface-2/45 p-3">
          <div className="flex items-center gap-1.5 text-xs text-muted"><MemoryStick className="h-3.5 w-3.5 text-indigo" aria-hidden="true" />{t('dashboard.system.memory')}</div>
          <div className="mt-1 font-mono text-xl font-semibold tabular-nums">{memoryText}</div>
          <div className="mt-2 h-1.5 overflow-hidden rounded-full bg-surface-3" aria-hidden="true">
            <div className="h-full rounded-full bg-indigo transition-[width] duration-500" style={{ width: `${Math.min(100, Math.max(0, memory ?? 0))}%` }} />
          </div>
          <div className="mt-1.5 text-[11px] text-muted">
            {host.memoryTotalBytes !== undefined && host.memoryUsedBytes !== undefined
              ? t('dashboard.system.memoryDetail', { used: formatBytes(host.memoryUsedBytes, locale), total: formatBytes(host.memoryTotalBytes, locale) })
              : unavailable(t)}
          </div>
        </div>
      </div>

      <dl className="mt-4 divide-y divide-border/60 border-y border-border/60 text-sm">
        <div className="flex items-center justify-between gap-3 py-2.5">
          <dt className="flex items-center gap-1.5 text-muted"><Clock3 className="h-3.5 w-3.5" aria-hidden="true" />{t('dashboard.system.uptime')}</dt>
          <dd className="font-mono text-xs tabular-nums">{formatDuration(host.uptimeSeconds)}</dd>
        </div>
        <div className="flex items-center justify-between gap-3 py-2.5">
          <dt className="flex items-center gap-1.5 text-muted"><Activity className="h-3.5 w-3.5" aria-hidden="true" />{t('dashboard.system.mihomo')}</dt>
          <dd className="flex flex-wrap items-center justify-end gap-1.5">
            <Badge tone={mihomoTone}>{system.mihomo.available ? (system.mihomo.running ? t('dashboard.system.running') : t('dashboard.system.stopped')) : unavailable(t)}</Badge>
            {system.mihomo.version ? <span className="font-mono text-xs">{system.mihomo.version}</span> : null}
          </dd>
        </div>
        <div className="flex items-center justify-between gap-3 py-2.5">
          <dt className="flex items-center gap-1.5 text-muted"><HardDrive className="h-3.5 w-3.5" aria-hidden="true" />{t('dashboard.system.controller')}</dt>
          <dd className="flex items-center gap-2">
            <Badge tone={healthStatus === 'online' ? 'success' : healthStatus === 'checking' ? 'neutral' : 'danger'}>
              {healthStatus === 'online' ? t('dashboard.system.online') : healthStatus === 'checking' ? t('dashboard.system.checking') : t('dashboard.system.offline')}
            </Badge>
            <span className="font-mono text-xs">{health?.version ?? unavailable(t)}</span>
          </dd>
        </div>
        <div className="flex items-center justify-between gap-3 py-2.5">
          <dt className="flex items-center gap-1.5 text-muted"><Router className="h-3.5 w-3.5" aria-hidden="true" />{t('dashboard.system.netifd')}</dt>
          <dd><Badge tone={netifdTone}>{netifdLabel}</Badge></dd>
        </div>
        {system.mihomo.runningInterfaces > 0 ? (
          <div className="flex items-center justify-between gap-3 py-2.5">
            <dt className="text-muted">{t('dashboard.system.runningInterfaces')}</dt>
            <dd className="font-mono text-xs">{system.mihomo.runningInterfaces}</dd>
          </div>
        ) : null}
      </dl>

      <div className="mt-auto pt-4 text-[11px] leading-5 text-muted">
        <div className="flex items-start gap-1.5">
          <Info className="mt-0.5 h-3.5 w-3.5 shrink-0" aria-hidden="true" />
          <span>{host.osName ? `${host.osName}${host.kernelVersion ? ` · ${host.kernelVersion}` : ''}` : t('dashboard.system.hostUnavailable')}</span>
        </div>
      </div>
    </Panel>
  )
}

function InterfaceCard({
  item,
  locale,
  t,
  busy,
  onLifecycle,
}: {
  item: DashboardInterface
  locale: string
  t: Translate
  busy: boolean
  onLifecycle: (item: DashboardInterface, action: 'start' | 'stop') => void
}) {
  const running = item.state === 'running'
  const statusLabel = running ? t('dashboard.interface.running') : item.state === 'error' ? t('dashboard.interface.error') : t('dashboard.interface.stopped')
  const statusTone: BadgeTone = running ? 'success' : item.state === 'error' ? 'danger' : 'neutral'
  const connections = item.connections?.open
  const exitKnown = item.currentExit || item.currentExitId
  return (
    <article className="flex flex-col rounded-xl border border-border bg-surface p-4 shadow-sm">
      <div className="flex items-start justify-between gap-3">
        <div className="min-w-0">
          <div className="flex flex-wrap items-center gap-2">
            <h3 className="truncate text-sm font-semibold tracking-tight text-foreground">{item.name}</h3>
            <Badge tone={statusTone}>{statusLabel}</Badge>
          </div>
          <p className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-0.5 font-mono text-[11px] text-muted">
            {item.logicalName ? <span>{item.logicalName}</span> : null}
            {item.device ? <span>{item.device}</span> : null}
            <span className={item.state === 'error' ? 'text-danger' : ''}>{item.lastError ? t('dashboard.interface.needsAttention') : ''}</span>
          </p>
        </div>
        <div className="flex shrink-0 items-center gap-1">
          <Button
            size="sm"
            variant={running ? 'secondary' : 'primary'}
            disabled={busy}
            onClick={() => onLifecycle(item, running ? 'stop' : 'start')}
          >
            {running ? <Square className="h-3 w-3" aria-hidden="true" /> : <Play className="h-3 w-3" aria-hidden="true" />}
            {running ? t('dashboard.interface.stop') : t('dashboard.interface.start')}
          </Button>
        </div>
      </div>

      <div className="mt-3 flex min-h-10 flex-wrap items-center gap-x-2 gap-y-1 rounded-lg bg-surface-2/55 px-3 py-2 text-xs">
        <span className="shrink-0 text-muted">{t('dashboard.interface.exit')}</span>
        <span className={cn('inline-flex min-w-0 items-center gap-1.5 font-medium', exitKnown ? 'text-foreground' : 'text-muted')}>
          <ArrowUpRight className={cn('h-3.5 w-3.5 shrink-0', running && exitKnown ? 'text-accent' : 'opacity-50')} aria-hidden="true" />
          <span className="truncate">{exitLabel(item, t)}</span>
        </span>
        <span className="ml-auto font-mono text-[10px] text-muted">{item.exitMode === 'policy' ? t('dashboard.interface.modePolicy') : item.exitMode === 'node' ? t('dashboard.interface.modeNode') : t('dashboard.interface.modeSocks')}</span>
      </div>

      <dl className="mt-3 grid grid-cols-2 gap-x-4 gap-y-2 text-xs sm:grid-cols-4">
        <div><dt className="flex items-center gap-1 text-muted"><ArrowDown className="h-3 w-3 text-indigo" aria-hidden="true" />{t('dashboard.interface.download')}</dt><dd className="mt-0.5 font-mono font-medium tabular-nums">{running ? rateOrUnavailable(item.downloadBytesPerSec, locale, t) : t('dashboard.interface.noLive')}</dd></div>
        <div><dt className="flex items-center gap-1 text-muted"><ArrowUp className="h-3 w-3 text-accent" aria-hidden="true" />{t('dashboard.interface.upload')}</dt><dd className="mt-0.5 font-mono font-medium tabular-nums">{running ? rateOrUnavailable(item.uploadBytesPerSec, locale, t) : t('dashboard.interface.noLive')}</dd></div>
        <div><dt className="flex items-center gap-1 text-muted"><Link2 className="h-3 w-3" aria-hidden="true" />{t('dashboard.interface.connections')}</dt><dd className="mt-0.5 font-mono font-medium tabular-nums">{running ? (connections == null ? unavailable(t) : connections.toLocaleString(locale)) : '0'}</dd></div>
        <div><dt className="flex items-center gap-1 text-muted"><Clock3 className="h-3 w-3" aria-hidden="true" />{t('dashboard.interface.uptime')}</dt><dd className="mt-0.5 font-mono font-medium tabular-nums">{running ? formatDuration(item.uptimeSeconds) : '—'}</dd></div>
      </dl>

      <dl className="mt-3 grid grid-cols-2 gap-x-4 gap-y-1 font-mono text-[11px] text-muted">
        <div className="flex justify-between gap-2 border-t border-border/60 pt-2"><dt>IPv4</dt><dd className="text-foreground">{item.tunIPv4 || unavailable(t)}</dd></div>
        <div className="flex justify-between gap-2 border-t border-border/60 pt-2"><dt>MTU</dt><dd className="text-foreground">{item.tunMTU ?? '—'}</dd></div>
        <div className="flex justify-between gap-2"><dt>IPv6</dt><dd className="truncate text-foreground">{item.tunIPv6 || '—'}</dd></div>
        <div className="flex justify-between gap-2"><dt>{t('dashboard.interface.revision')}</dt><dd className="text-foreground">v{item.revision}</dd></div>
      </dl>

      <div className="mt-3 flex flex-wrap items-center gap-1 border-t border-border/60 pt-2">
        {item.exitMode === 'policy' ? (
          <Link to={`/topology?interface=${encodeURIComponent(item.id)}`} className={buttonStyles({ variant: 'ghost', size: 'sm', className: 'h-7 px-2 text-[11px]' })}>
            <Workflow className="h-3.5 w-3.5" aria-hidden="true" />{t('dashboard.interface.orchestrate')}
          </Link>
        ) : null}
        <Link to={`/diagnostics?interface=${encodeURIComponent(item.id)}`} className={buttonStyles({ variant: 'ghost', size: 'sm', className: 'h-7 px-2 text-[11px]' })}>
          <Activity className="h-3.5 w-3.5" aria-hidden="true" />{t('dashboard.interface.diagnose')}
        </Link>
        <Link to="/interfaces" className={buttonStyles({ variant: 'ghost', size: 'sm', className: 'ml-auto h-7 px-2 text-[11px]' })}>
          {t('dashboard.interface.manage')}<ChevronRight className="h-3.5 w-3.5" aria-hidden="true" />
        </Link>
      </div>
      {item.lastError ? <p className="mt-2 rounded-md bg-danger-soft px-2.5 py-1.5 text-[11px] leading-5 text-danger" role="status">{item.lastError}</p> : null}
    </article>
  )
}

function eventTitle(event: DashboardEvent, t: Translate): string {
  const name = event.targetName || event.targetId || ''
  switch (event.type) {
    case 'interface_error':
      return t('dashboard.event.interfaceError', { name })
    case 'subscription_error':
      return t('dashboard.event.subscriptionError', { name })
    case 'policy_apply_failed':
      return t('dashboard.event.policyFailed', { name })
    case 'node_unreachable':
      return t('dashboard.event.nodeUnreachable', { name })
    case 'node_probe_failed':
      return t('dashboard.event.nodeProbeFailed', { name })
    case 'node_probe_timeout':
      return t('dashboard.event.nodeProbeTimeout', { name })
    default:
      return name ? t('dashboard.event.genericNamed', { name }) : t('dashboard.event.generic')
  }
}

function eventHref(event: DashboardEvent): string {
  if (event.type === 'policy_apply_failed') return event.targetId ? `/topology?interface=${encodeURIComponent(event.targetId)}` : '/topology'
  if (event.targetKind === 'subscription') return '/subscriptions'
  if (event.targetKind === 'node') return '/nodes'
  if (event.targetKind === 'interface') return event.targetId ? `/interfaces?interface=${encodeURIComponent(event.targetId)}` : '/interfaces'
  return '/diagnostics'
}

function EventsPanel({ events, t, locale }: { events: DashboardEvent[]; t: Translate; locale: string }) {
  return (
    <Panel className="flex flex-col p-4 sm:p-5">
      <div className="flex items-start justify-between gap-3">
        <div className="flex items-start gap-3">
          <IconTile icon={AlertCircle} tone={events.length ? 'warning' : 'accent'} size="md" />
          <div>
            <h2 className="text-base font-semibold tracking-tight text-foreground">{t('dashboard.events.title')}</h2>
            <p className="mt-1 text-xs leading-5 text-muted">{t('dashboard.events.description')}</p>
          </div>
        </div>
        <Badge tone={events.length ? 'warning' : 'success'}>{events.length ? t('dashboard.events.count', { count: events.length }) : t('dashboard.events.none')}</Badge>
      </div>
      {events.length === 0 ? (
        <div className="mt-4 flex flex-1 flex-col items-center justify-center gap-2 rounded-xl border border-dashed border-border bg-surface-2/25 px-4 py-8 text-center">
          <CheckCircle2 className="h-6 w-6 text-success" aria-hidden="true" />
          <p className="text-sm font-medium text-foreground">{t('dashboard.events.empty')}</p>
          <p className="max-w-xs text-xs leading-5 text-muted">{t('dashboard.events.emptyHint')}</p>
        </div>
      ) : (
        <ul className="mt-4 divide-y divide-border/60 border-t border-border/60">
          {events.map((event) => {
            const error = event.severity === 'error'
            return (
              <li key={event.id} className="flex items-start gap-2.5 py-3">
                <span className={cn('mt-0.5 rounded-md p-1', error ? 'bg-danger-soft text-danger' : 'bg-warning-soft text-warning')}>
                  {error ? <AlertCircle className="h-3.5 w-3.5" aria-hidden="true" /> : <AlertTriangle className="h-3.5 w-3.5" aria-hidden="true" />}
                </span>
                <div className="min-w-0 flex-1">
                  <p className="text-xs font-medium leading-5 text-foreground">{eventTitle(event, t)}</p>
                  <p className="mt-0.5 text-[11px] text-muted">{formatDateTime(event.at, locale)}</p>
                </div>
                <Link to={eventHref(event)} className="shrink-0 rounded-md px-1.5 py-1 text-[11px] font-medium text-accent-strong hover:bg-accent-soft focus-ring">
                  {t('dashboard.events.handle')}
                </Link>
              </li>
            )
          })}
        </ul>
      )}
    </Panel>
  )
}

function LoadingView({ t }: { t: Translate }) {
  return (
    <div className="grid gap-3" role="status" aria-live="polite">
      <span className="sr-only">{t('dashboard.loading')}</span>
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        {Array.from({ length: 8 }, (_, index) => <div key={index} className="h-[110px] animate-pulse rounded-2xl border border-border bg-surface/70" />)}
      </div>
      <div className="grid gap-3 xl:grid-cols-[minmax(0,1fr)_360px]">
        <div className="h-[340px] animate-pulse rounded-2xl border border-border bg-surface/70" />
        <div className="h-[340px] animate-pulse rounded-2xl border border-border bg-surface/70" />
      </div>
    </div>
  )
}

function dashboardErrorText(error: unknown, t: Translate): string {
  if (error && typeof error === 'object' && 'kind' in error) {
    const kind = String((error as { kind: unknown }).kind)
    if (kind === 'timeout') return t('dashboard.error.timeout')
    if (kind === 'http') return t('dashboard.error.http')
    if (kind === 'invalid') return t('dashboard.error.invalid')
  }
  return t('dashboard.error.network')
}

export function OverviewPage() {
  const { t, locale } = useI18n()
  const [range, setRange] = useState<DashboardRange>('1m')
  const [interfaceId, setInterfaceId] = useState('all')
  const [busyId, setBusyId] = useState('')
  const [actionError, setActionError] = useState('')
  const { data, error, loading, reload } = useDashboard(range, interfaceId)
  const controllerStatus = useHealthStore((state) => state.status)

  const runLifecycle = async (item: DashboardInterface, action: 'start' | 'stop') => {
    setBusyId(item.id)
    setActionError('')
    try {
      if (action === 'start') await startInterface(item.id)
      else await stopInterface(item.id)
      reload()
    } catch (caught) {
      const kind = caught && typeof caught === 'object' && 'kind' in caught ? String((caught as { kind: unknown }).kind) : ''
      setActionError(
        kind === 'forbidden'
          ? t('dashboard.error.readOnly')
          : kind === 'http' || kind === 'network' || kind === 'timeout'
            ? dashboardErrorText(caught, t)
            : t('dashboard.error.action'),
      )
    } finally {
      setBusyId('')
    }
  }

  return (
    <div className="animate-fade-in space-y-5 pb-8">
      <PageHeader
        eyebrow={t('dashboard.eyebrow')}
        title={t('dashboard.title')}
        description={t('dashboard.description')}
        actions={
          <>
            {data ? (
              <span className="text-[11px] leading-5 text-muted">
                {formatDateTime(data.generatedAt, locale)}
              </span>
            ) : null}
            <Button variant="secondary" size="sm" onClick={reload} aria-label={t('dashboard.refresh')}>
              <RefreshCw className="h-3.5 w-3.5" aria-hidden="true" />
              {t('dashboard.refresh')}
            </Button>
          </>
        }
      />

      {actionError ? (
        <div role="alert" className="flex items-center justify-between gap-3 rounded-xl border border-danger/30 bg-danger-soft px-3.5 py-2.5 text-xs text-danger">
          <span>{actionError}</span>
          <button className="underline underline-offset-2 focus-ring" onClick={() => setActionError('')}>{t('dashboard.dismiss')}</button>
        </div>
      ) : null}

      {loading && !data ? (
        <LoadingView t={t} />
      ) : !data ? (
        <Panel role="alert" className="flex flex-col items-center gap-3 px-5 py-10 text-center">
          <AlertCircle className="h-6 w-6 text-warning" aria-hidden="true" />
          <h2 className="text-sm font-semibold text-foreground">{t('dashboard.error.title')}</h2>
          <p className="max-w-md text-sm leading-6 text-muted">{dashboardErrorText(error, t)}</p>
          <Button variant="primary" size="sm" onClick={reload}><RefreshCw className="h-3.5 w-3.5" aria-hidden="true" />{t('dashboard.retry')}</Button>
        </Panel>
      ) : (
        <>
          {error ? (
            <div role="status" className="flex items-center gap-2 rounded-xl border border-warning/30 bg-warning-soft px-3.5 py-2 text-xs text-warning">
              <AlertTriangle className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
              {t('dashboard.stale', { time: formatDateTime(data.generatedAt, locale) })}
            </div>
          ) : null}

          <SummaryCards summary={data.summary} locale={locale} t={t} />

          <div className="grid gap-4 xl:grid-cols-[minmax(0,1fr)_360px]">
            <Panel className="min-w-0 p-4 sm:p-5">
              <div className="flex flex-col gap-3 lg:flex-row lg:items-start lg:justify-between">
                <div>
                  <h2 className="flex items-center gap-2 text-base font-semibold tracking-tight text-foreground">
                    <Network className="h-4 w-4 text-accent" aria-hidden="true" />{t('dashboard.chart.title')}
                  </h2>
                  <p className="mt-1 text-xs leading-5 text-muted">{t('dashboard.chart.description')}</p>
                </div>
                <div className="flex flex-wrap items-center gap-2">
                  <div className="flex rounded-lg border border-border bg-surface-2/60 p-0.5" role="group" aria-label={t('dashboard.chart.rangeLabel')}>
                    {DASHBOARD_RANGES.map((value) => (
                      <button
                        key={value}
                        type="button"
                        aria-pressed={range === value}
                        onClick={() => setRange(value)}
                        className={cn('focus-ring rounded-md px-2.5 py-1 text-[11px] font-medium transition-colors', range === value ? 'bg-surface text-foreground shadow-sm' : 'text-muted hover:text-foreground')}
                      >
                        {t(`dashboard.chart.range.${value}` as MessageKey)}
                      </button>
                    ))}
                  </div>
                  <label className="sr-only" htmlFor="dashboard-interface-filter">{t('dashboard.chart.interfaceLabel')}</label>
                  <select
                    id="dashboard-interface-filter"
                    value={interfaceId}
                    onChange={(event) => setInterfaceId(event.target.value)}
                    className="focus-ring h-8 min-w-[120px] rounded-lg border border-border bg-surface px-2.5 text-xs text-foreground"
                  >
                    <option value="all">{t('dashboard.chart.allInterfaces')}</option>
                    {data.interfaces.map((item) => <option key={item.id} value={item.id}>{item.name}</option>)}
                  </select>
                </div>
              </div>
              <div className="mt-3">
                <TrafficChart series={data.traffic} range={range} locale={locale} t={t} />
              </div>
              <div className="mt-3 flex flex-wrap items-center justify-between gap-2 text-[11px] leading-5 text-muted">
                <span>{t('dashboard.chart.retention')}</span>
                {data.traffic.coverage.partial ? <Badge tone="warning">{t('dashboard.chart.partial')}</Badge> : <Badge tone="success">{t('dashboard.chart.complete')}</Badge>}
              </div>
            </Panel>

            <SystemPanel system={data.system} t={t} locale={locale} />
          </div>

          <div className="grid gap-4 xl:grid-cols-3">
            <section aria-labelledby="dashboard-interfaces-title" className="min-w-0 xl:col-span-2">
              <div className="mb-3 flex items-end justify-between gap-3">
                <div>
                  <h2 id="dashboard-interfaces-title" className="text-base font-semibold tracking-tight text-foreground">{t('dashboard.interfaces.title')}</h2>
                  <p className="mt-1 text-xs leading-5 text-muted">{t('dashboard.interfaces.description')}</p>
                </div>
                <Link to="/interfaces" className="inline-flex items-center gap-1 text-xs font-medium text-accent-strong hover:underline focus-ring">
                  {t('dashboard.interfaces.manageAll')}<ChevronRight className="h-3.5 w-3.5" aria-hidden="true" />
                </Link>
              </div>
              {data.interfaces.length === 0 ? (
                <Panel className="flex flex-col items-center gap-2 px-5 py-8 text-center">
                  <Network className="h-6 w-6 text-muted" aria-hidden="true" />
                  <p className="text-sm font-medium text-foreground">{t('dashboard.interfaces.empty')}</p>
                  <p className="max-w-md text-xs leading-5 text-muted">{t('dashboard.interfaces.emptyHint')}</p>
                  <Link to="/topology?create=1" className={buttonStyles({ variant: 'primary', size: 'sm' })}>{t('dashboard.interfaces.create')}</Link>
                </Panel>
              ) : (
                <div className="grid gap-3 2xl:grid-cols-2">
                  {data.interfaces.map((item) => (
                    <InterfaceCard key={item.id} item={item} locale={locale} t={t} busy={busyId === item.id || controllerStatus === 'offline'} onLifecycle={(target, action) => void runLifecycle(target, action)} />
                  ))}
                </div>
              )}
            </section>

            <div className="min-w-0">
              <EventsPanel events={data.events} t={t} locale={locale} />
            </div>
          </div>

          {data.summary.totalInterfaces === 0 ? <FirstRunGuide /> : null}
        </>
      )}
    </div>
  )
}
