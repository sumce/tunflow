import {
  Activity,
  AlertTriangle,
  Download,
  Gauge,
  History,
  LoaderCircle,
  Plus,
  RefreshCw,
  Search,
  Trash2,
  Waypoints,
  X,
} from 'lucide-react'
import { useCallback, useEffect, useMemo, useState } from 'react'
import { Link } from 'react-router-dom'
import { NodeForm } from '../components/nodes/NodeForm'
import { Badge, type BadgeTone } from '../components/ui/Badge'
import { Button } from '../components/ui/Button'
import { PageHeader } from '../components/ui/PageHeader'
import { Panel } from '../components/ui/Panel'
import type { MessageKey } from '../i18n'
import { useI18n } from '../i18n/useI18n'
import { formatBytes, formatDateTime, formatRate } from '../lib/format'
import {
  createNode,
  deleteNode,
  fetchNodes,
  isDeletableNode,
  type CreateNodeInput,
  type ProxyNode,
} from '../lib/nodes'
import {
  cancelNodeTest,
  fetchNodeTests,
  isActiveQualityTask,
  latestNodeQuality,
  startNodeTest,
  type QualityKind,
  type QualityTask,
} from '../lib/quality'
import { fetchSubscriptions, type Subscription } from '../lib/subscriptions'

type SortKey = 'default' | 'latency' | 'speed' | 'name'
type Health = 'healthy' | 'unhealthy' | 'testing' | 'unknown'

const SPEED_TEST_MAX_BYTES = 4 * 1024 * 1024
const HEALTH_LABEL: Record<Health, MessageKey> = {
  healthy: 'nodes.quality.healthy',
  unhealthy: 'nodes.quality.unhealthy',
  testing: 'nodes.quality.testing',
  unknown: 'nodes.quality.unknown',
}
const INPUT_CLASS =
  'focus-ring h-10 w-full rounded-lg border border-border-strong bg-surface px-3 text-base placeholder:text-faint sm:text-sm'
const LABEL_CLASS = 'flex min-w-0 flex-col gap-1.5 text-sm'

function errorKind(error: unknown): string {
  return typeof error === 'object' && error !== null && 'kind' in error
    ? String((error as { kind: unknown }).kind)
    : 'network'
}

function upsertTask(list: QualityTask[], task: QualityTask): QualityTask[] {
  const next = list.filter((item) => item.id !== task.id)
  // Keep the newest observation first. Active tasks get a stable priority by
  // creation time so the same polling snapshot does not reorder cards.
  return [task, ...next].sort((a, b) => {
    const activeDifference = Number(isActiveQualityTask(b)) - Number(isActiveQualityTask(a))
    if (activeDifference) return activeDifference
    return Date.parse(b.createdAt) - Date.parse(a.createdAt)
  })
}

function latestFinished(pair: { delay?: QualityTask; speed?: QualityTask } | undefined): QualityTask | undefined {
  if (!pair) return undefined
  return [pair.delay, pair.speed]
    .filter((task): task is QualityTask => Boolean(task))
    .sort((a, b) => Date.parse(b.finishedAt ?? b.updatedAt) - Date.parse(a.finishedAt ?? a.updatedAt))[0]
}

export function NodesPage() {
  const { locale, t } = useI18n()
  const [nodes, setNodes] = useState<ProxyNode[]>([])
  const [subscriptions, setSubscriptions] = useState<Subscription[]>([])
  const [loading, setLoading] = useState(true)
  const [busy, setBusy] = useState<string | null>(null)
  const [queueing, setQueueing] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [search, setSearch] = useState('')
  const [protocolFilter, setProtocolFilter] = useState('')
  const [sourceFilter, setSourceFilter] = useState('')
  const [sortBy, setSortBy] = useState<SortKey>('default')
  const [formKey, setFormKey] = useState(0)
  const [showForm, setShowForm] = useState(false)
  const [tasks, setTasks] = useState<QualityTask[]>([])
  const [selectedIds, setSelectedIds] = useState<Set<string>>(() => new Set())
  const [qualityUnavailable, setQualityUnavailable] = useState(false)

  const errorText = useCallback(
    (kind: string) => {
      switch (kind) {
        case 'invalid_request':
          return t('nodes.errorKind.invalid_request')
        case 'forbidden':
          return t('nodes.errorKind.forbidden')
        case 'not_found':
          return t('nodes.errorKind.not_found')
        case 'node_not_found':
          return t('nodes.errorKind.node_not_found')
        case 'task_not_found':
          return t('nodes.errorKind.task_not_found')
        case 'node_in_use':
          return t('nodes.errorKind.node_in_use')
        case 'node_managed':
          return t('nodes.errorKind.node_managed')
        case 'core_not_prepared':
          return t('nodes.errorKind.core_not_prepared')
        case 'delay_timeout':
          return t('nodes.errorKind.delay_timeout')
        case 'delay_unavailable':
          return t('nodes.errorKind.delay_unavailable')
        case 'delay_failed':
          return t('nodes.errorKind.delay_failed')
        case 'speed_timeout':
          return t('nodes.errorKind.speed_timeout')
        case 'speed_unavailable':
          return t('nodes.errorKind.speed_unavailable')
        case 'speed_failed':
          return t('nodes.errorKind.speed_failed')
        case 'quality_unavailable':
          return t('nodes.errorKind.quality_unavailable')
        case 'canceled':
          return t('nodes.quality.canceled')
        case 'interrupted':
          return t('nodes.errorKind.interrupted')
        case 'internal_error':
          return t('nodes.errorKind.internal_error')
        case 'timeout':
          return t('nodes.errorKind.timeout')
        case 'invalid_json':
          return t('nodes.errorKind.invalid_json')
        case 'invalid_response':
          return t('nodes.errorKind.invalid_response')
        case 'http':
          return t('nodes.errorKind.http')
        case 'network':
          return t('nodes.errorKind.network')
        default:
          return t('nodes.errorKind.http')
      }
    },
    [t],
  )

  const refreshQuality = useCallback(async () => {
    try {
      const next = await fetchNodeTests({ limit: 200 })
      setTasks(next)
      setQualityUnavailable(false)
    } catch (caught) {
      if (errorKind(caught) === 'quality_unavailable') setQualityUnavailable(true)
    }
  }, [])

  const load = useCallback(
    async (showSpinner = true) => {
      if (showSpinner) setLoading(true)
      try {
        const [nextNodes, nextSubscriptions] = await Promise.all([fetchNodes(), fetchSubscriptions()])
        setNodes(nextNodes)
        setSubscriptions(nextSubscriptions)
        setProtocolFilter((current) =>
          current && !nextNodes.some((node) => node.type === current) ? '' : current,
        )
        setSourceFilter((current) =>
          current && current !== 'manual' && !nextSubscriptions.some((item) => item.id === current) ? '' : current,
        )
        setError(null)
        await refreshQuality()
      } catch (err) {
        setError(t('nodes.error.action', { kind: errorText(errorKind(err)) }))
      } finally {
        if (showSpinner) setLoading(false)
      }
    },
    [errorText, refreshQuality, t],
  )

  useEffect(() => {
    const timer = window.setTimeout(() => void load(true), 0)
    return () => window.clearTimeout(timer)
  }, [load])

  const activeTasks = useMemo(() => tasks.filter(isActiveQualityTask), [tasks])
  const hasActive = activeTasks.length > 0
  useEffect(() => {
    if (!hasActive) return
    const timer = window.setInterval(() => void refreshQuality(), 800)
    return () => window.clearInterval(timer)
  }, [hasActive, refreshQuality])

  const latestByNode = useMemo(() => latestNodeQuality(tasks), [tasks])
  const activeByNode = useMemo(() => {
    const out = new Map<string, { delay?: QualityTask; speed?: QualityTask }>()
    for (const task of activeTasks) {
      const pair = out.get(task.nodeId) ?? {}
      if (task.kind === 'delay') pair.delay = task
      else pair.speed = task
      out.set(task.nodeId, pair)
    }
    return out
  }, [activeTasks])
  const historyByNode = useMemo(() => {
    const out = new Map<string, QualityTask[]>()
    for (const task of tasks) out.set(task.nodeId, [...(out.get(task.nodeId) ?? []), task])
    return out
  }, [tasks])

  const submitNode = async (input: CreateNodeInput) => {
    setBusy('create')
    setError(null)
    let failure: string | null = null
    try {
      await createNode(input)
    } catch (err) {
      failure = t('nodes.error.action', { kind: errorText(errorKind(err)) })
    }
    setBusy(null)
    await load(false)
    if (failure) {
      setError(failure)
      return
    }
    // Remount the form so credentials and advanced JSON leave React state.
    setFormKey((value) => value + 1)
    setShowForm(false)
  }

  const removeNode = (node: ProxyNode) => {
    if (!isDeletableNode(node)) return
    if (!window.confirm(t('nodes.confirm.delete', { name: node.name }))) return
    setBusy(`delete:${node.id}`)
    setError(null)
    deleteNode(node.id)
      .catch((err) => setError(t('nodes.error.action', { kind: errorText(errorKind(err)) })))
      .finally(() => {
        setBusy(null)
        setSelectedIds((current) => {
          const next = new Set(current)
          next.delete(node.id)
          return next
        })
        void load(false)
      })
  }

  const queueTests = async (nodeIds: string[], kind: QualityKind) => {
    if (!nodeIds.length || queueing) return
    setQueueing(true)
    setError(null)
    let failures = 0
    for (const id of nodeIds) {
      try {
        const { task } = await startNodeTest(id, kind)
        setTasks((current) => upsertTask(current, task))
      } catch (caught) {
        failures++
        if (errorKind(caught) === 'quality_unavailable') setQualityUnavailable(true)
      }
    }
    await refreshQuality()
    setQueueing(false)
    if (failures) setError(t('nodes.quality.someQueueFailed', { count: failures }))
  }

  const cancelTask = async (task: QualityTask) => {
    setError(null)
    try {
      const next = await cancelNodeTest(task.id)
      setTasks((current) => upsertTask(current, next))
      await refreshQuality()
    } catch (caught) {
      setError(t('nodes.quality.cancelFailed', { kind: errorText(errorKind(caught)) }))
    }
  }

  const cancelAll = async () => {
    for (const task of activeTasks) await cancelTask(task)
  }

  const toggleSelection = (id: string) => {
    setSelectedIds((current) => {
      const next = new Set(current)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })
  }

  const protocols = useMemo(() => Array.from(new Set(nodes.map((node) => node.type))).sort(), [nodes])

  const filtered = useMemo(() => {
    const query = search.trim().toLowerCase()
    const rows = nodes.filter((node) => {
      if (query) {
        const matchesName = node.name.toLowerCase().includes(query)
        const matchesServer = node.server.toLowerCase().includes(query)
        if (!matchesName && !matchesServer) return false
      }
      if (protocolFilter && node.type !== protocolFilter) return false
      if (sourceFilter === 'manual') {
        if (!node.sources.some((source) => source.kind === 'manual')) return false
      } else if (sourceFilter) {
        if (!node.sources.some((source) => source.kind === 'subscription' && source.subscriptionId === sourceFilter)) return false
      }
      return true
    })
    if (sortBy === 'default') return rows
    const score = (node: ProxyNode) => latestByNode.get(node.id)
    return [...rows].sort((a, b) => {
      if (sortBy === 'name') return a.name.localeCompare(b.name, locale)
      const aQuality = score(a)
      const bQuality = score(b)
      if (sortBy === 'latency') {
        const av = aQuality?.delay?.state === 'succeeded' ? aQuality.delay.latencyMs : Number.POSITIVE_INFINITY
        const bv = bQuality?.delay?.state === 'succeeded' ? bQuality.delay.latencyMs : Number.POSITIVE_INFINITY
        return av - bv || a.name.localeCompare(b.name, locale)
      }
      const av = aQuality?.speed?.state === 'succeeded' ? aQuality.speed.downloadBytesPerSecond : -1
      const bv = bQuality?.speed?.state === 'succeeded' ? bQuality.speed.downloadBytesPerSecond : -1
      return bv - av || a.name.localeCompare(b.name, locale)
    })
  }, [latestByNode, locale, nodes, protocolFilter, search, sortBy, sourceFilter])

  const filtersActive = search.trim().length > 0 || protocolFilter !== '' || sourceFilter !== '' || sortBy !== 'default'
  const clearFilters = () => {
    setSearch('')
    setProtocolFilter('')
    setSourceFilter('')
    setSortBy('default')
  }
  const selectedNodeIds = [...selectedIds].filter((id) => nodes.some((node) => node.id === id))
  const selectedCount = selectedNodeIds.length
  const allFilteredSelected = filtered.length > 0 && filtered.every((node) => selectedIds.has(node.id))

  const batchSpeed = () => {
    if (!selectedCount) return
    const total = selectedCount * SPEED_TEST_MAX_BYTES
    if (!window.confirm(t('nodes.quality.speedConfirm', { count: selectedCount, total: formatBytes(total, locale) }))) return
    void queueTests(selectedNodeIds, 'speed')
  }

  return (
    <div className="animate-fade-in space-y-6 sm:space-y-8">
      <PageHeader
        title={t('nav.nodes')}
        description={t('nodes.description')}
        actions={
          <>
            <Button variant="primary" size="sm" onClick={() => setShowForm((value) => !value)} aria-expanded={showForm}>
              {showForm ? <X className="h-4 w-4" aria-hidden="true" /> : <Plus className="h-4 w-4" aria-hidden="true" />}
              {t(showForm ? 'nodes.action.closeForm' : 'nodes.action.add')}
            </Button>
            <Button variant="ghost" size="sm" onClick={() => void load()} disabled={loading || busy !== null}>
              <RefreshCw className="h-4 w-4" aria-hidden="true" />
              {t('nodes.action.refresh')}
            </Button>
          </>
        }
      />

      <Link className="focus-ring inline-flex text-sm font-medium text-accent hover:underline" to="/diagnostics">{t('canvas.probeTitle')} →</Link>

      {error ? (
        <Panel role="alert" className="border-danger/40 bg-danger-soft/30 p-4 text-sm text-danger">
          {error}
        </Panel>
      ) : null}
      {qualityUnavailable ? (
        <Panel role="status" className="p-4 text-sm text-muted">{t('nodes.quality.unavailable')}</Panel>
      ) : null}

      {showForm ? (
        <Panel className="p-5 sm:p-6">
          <div className="flex items-start gap-3">
            <Waypoints className="mt-0.5 h-5 w-5 shrink-0 text-accent" aria-hidden="true" />
            <div>
              <h2 className="text-base font-semibold">{t('nodes.form.title')}</h2>
              <p className="mt-1 text-sm leading-6 text-muted">{t('nodes.form.description')}</p>
            </div>
          </div>
          <NodeForm key={formKey} busy={busy !== null} submitting={busy === 'create'} onSubmit={submitNode} />
        </Panel>
      ) : null}

      <Panel className="p-4 sm:p-5">
        <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-[minmax(0,1.5fr)_minmax(0,.8fr)_minmax(0,1fr)_minmax(0,.9fr)_auto] lg:items-end">
          <label className={LABEL_CLASS}>
            <span>{t('nodes.filter.search')}</span>
            <div className="relative">
              <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-faint" aria-hidden="true" />
              <input
                className="focus-ring h-10 w-full rounded-lg border border-border-strong bg-surface pl-9 pr-3 text-base placeholder:text-faint sm:text-sm"
                value={search}
                onChange={(event) => setSearch(event.target.value)}
                placeholder={t('nodes.filter.searchPlaceholder')}
                autoComplete="off"
                spellCheck={false}
              />
            </div>
          </label>

          <label className={LABEL_CLASS}>
            <span>{t('nodes.filter.protocol')}</span>
            <select className={INPUT_CLASS} value={protocolFilter} onChange={(event) => setProtocolFilter(event.target.value)}>
              <option value="">{t('nodes.filter.protocolAll')}</option>
              {protocols.map((protocol) => <option key={protocol} value={protocol}>{protocol}</option>)}
            </select>
          </label>

          <label className={LABEL_CLASS}>
            <span>{t('nodes.filter.source')}</span>
            <select className={INPUT_CLASS} value={sourceFilter} onChange={(event) => setSourceFilter(event.target.value)}>
              <option value="">{t('nodes.filter.sourceAll')}</option>
              <option value="manual">{t('nodes.filter.sourceManual')}</option>
              {subscriptions.map((subscription) => <option key={subscription.id} value={subscription.id}>{subscription.name}</option>)}
            </select>
          </label>

          <label className={LABEL_CLASS}>
            <span>{t('nodes.filter.sort')}</span>
            <select className={INPUT_CLASS} value={sortBy} onChange={(event) => setSortBy(event.target.value as SortKey)}>
              <option value="default">{t('nodes.sort.default')}</option>
              <option value="latency">{t('nodes.sort.latency')}</option>
              <option value="speed">{t('nodes.sort.speed')}</option>
              <option value="name">{t('nodes.sort.name')}</option>
            </select>
          </label>

          <div className="flex sm:col-span-2 lg:col-span-1 lg:justify-end">
            {filtersActive ? <Button variant="ghost" size="sm" onClick={clearFilters}>{t('nodes.filter.clear')}</Button> : null}
          </div>
        </div>

        <div className="mt-4 flex flex-wrap items-center gap-2 border-t border-border/60 pt-3 text-xs">
          <span className="text-muted">{t('nodes.selection.label', { count: selectedCount, total: nodes.length })}</span>
          <Button variant="ghost" size="sm" disabled={!filtered.length || allFilteredSelected} onClick={() => setSelectedIds(new Set([...selectedIds, ...filtered.map((node) => node.id)]))}>{t('nodes.selection.selectFiltered')}</Button>
          {selectedCount ? <Button variant="ghost" size="sm" onClick={() => setSelectedIds(new Set())}>{t('nodes.selection.clear')}</Button> : null}
          <span className="mx-1 hidden h-4 border-l border-border sm:block" aria-hidden="true" />
          <Button variant="secondary" size="sm" disabled={!selectedCount || queueing || qualityUnavailable} onClick={() => void queueTests(selectedNodeIds, 'delay')}>
            <Gauge className="h-3.5 w-3.5" aria-hidden="true" />{t('nodes.action.batchDelay', { count: selectedCount })}
          </Button>
          <Button variant="secondary" size="sm" disabled={!selectedCount || queueing || qualityUnavailable} onClick={batchSpeed}>
            <Download className="h-3.5 w-3.5" aria-hidden="true" />{t('nodes.action.batchSpeed', { count: selectedCount })}
          </Button>
        </div>
      </Panel>

      <div className="flex flex-wrap items-center justify-between gap-3">
        {!loading ? <p className="text-sm text-muted">{t('nodes.count', { shown: filtered.length, total: nodes.length })}</p> : <span />}
        {hasActive ? (
          <div className="flex flex-wrap items-center gap-2 rounded-lg border border-accent/30 bg-accent-soft/60 px-3 py-2 text-xs text-accent-strong">
            <LoaderCircle className="h-3.5 w-3.5 animate-spin" aria-hidden="true" />
            <span>{t('nodes.quality.activeSummary', { count: activeTasks.length })}</span>
            <button className="underline underline-offset-2 focus-ring" onClick={() => void cancelAll()}>{t('nodes.action.cancelActive')}</button>
          </div>
        ) : null}
      </div>

      {loading && nodes.length === 0 ? (
        <Panel role="status" aria-live="polite" className="flex items-center gap-2 p-5 text-sm text-muted">
          <LoaderCircle className="h-4 w-4 animate-spin text-accent" aria-hidden="true" />
          {t('nodes.loading')}
        </Panel>
      ) : null}

      {!loading && !error && nodes.length === 0 ? (
        <Panel className="flex flex-col items-start gap-3 p-5 text-sm text-muted">
          <span>{t('nodes.empty')}</span>
          {!showForm ? <Button variant="primary" size="sm" onClick={() => setShowForm(true)}><Plus className="h-3.5 w-3.5" aria-hidden="true" />{t('nodes.action.add')}</Button> : null}
        </Panel>
      ) : null}

      {!loading && nodes.length > 0 && filtered.length === 0 ? <Panel className="p-5 text-sm text-muted">{t('nodes.emptyFiltered')}</Panel> : null}

      {filtered.map((node) => {
        const completed = latestByNode.get(node.id)
        const running = activeByNode.get(node.id)
        const history = historyByNode.get(node.id) ?? []
        const newest = latestFinished(completed)
        const health: Health = running?.delay || running?.speed ? 'testing' : !newest ? 'unknown' : newest.state === 'succeeded' ? 'healthy' : 'unhealthy'
        const healthLabel = t(HEALTH_LABEL[health])
        const healthTone: BadgeTone = health === 'healthy' ? 'success' : health === 'unhealthy' ? 'danger' : health === 'testing' ? 'accent' : 'neutral'
        const deletable = isDeletableNode(node)
        const deleting = busy === `delete:${node.id}`
        const delayTask = running?.delay
        const speedTask = running?.speed
        const speedPercent = speedTask ? Math.min(100, Math.round((speedTask.progressBytes * 100) / SPEED_TEST_MAX_BYTES)) : 0
        const lastTested = newest?.finishedAt ?? newest?.updatedAt
        return (
          <Panel key={node.id} className="p-5 sm:p-6">
            <div className="flex flex-col gap-4 lg:flex-row lg:items-start lg:justify-between">
              <div className="flex min-w-0 items-start gap-3">
                <input type="checkbox" className="mt-1 h-4 w-4 accent-[var(--accent)]" aria-label={t('nodes.selection.selectNode', { name: node.name })} checked={selectedIds.has(node.id)} onChange={() => toggleSelection(node.id)} />
                <div className="min-w-0">
                  <div className="flex flex-wrap items-center gap-2">
                    <h2 className="wrap-anywhere text-base font-semibold">{node.name}</h2>
                    <Badge tone={healthTone}>{health === 'testing' ? <LoaderCircle className="h-3 w-3 animate-spin" aria-hidden="true" /> : null}{healthLabel}</Badge>
                    <Badge tone="accent">{node.type}</Badge>
                    {node.manual ? <Badge tone="neutral">{t('nodes.detail.manual')}</Badge> : null}
                    {node.detached ? <Badge tone="warning">{t('nodes.detail.detachedBadge')}</Badge> : null}
                  </div>
                  <p className="wrap-anywhere mt-1 font-mono text-xs text-muted sm:text-sm">{node.server}:{node.port}</p>
                  <p className="mt-1 text-[11px] text-muted">{lastTested ? t('nodes.quality.lastTested', { time: formatDateTime(lastTested, locale) }) : t('nodes.quality.never')}</p>
                </div>
              </div>

              <div className="flex flex-wrap items-center gap-2">
                <Button variant="secondary" size="sm" disabled={busy !== null || queueing || Boolean(delayTask) || qualityUnavailable} aria-busy={Boolean(delayTask)} onClick={() => void queueTests([node.id], 'delay')}>
                  {delayTask ? <LoaderCircle className="h-3.5 w-3.5 animate-spin" aria-hidden="true" /> : <Gauge className="h-3.5 w-3.5" aria-hidden="true" />}
                  {t(delayTask ? 'nodes.action.testingDelay' : 'nodes.action.testDelay')}
                </Button>
                <Button variant="secondary" size="sm" disabled={busy !== null || queueing || Boolean(speedTask) || qualityUnavailable} aria-busy={Boolean(speedTask)} onClick={() => void queueTests([node.id], 'speed')}>
                  {speedTask ? <LoaderCircle className="h-3.5 w-3.5 animate-spin" aria-hidden="true" /> : <Download className="h-3.5 w-3.5" aria-hidden="true" />}
                  {speedTask ? t('nodes.action.testingSpeed', { percent: speedPercent }) : t('nodes.action.testSpeed')}
                </Button>
                {deletable ? (
                  <Button variant="ghost" size="sm" disabled={busy !== null} onClick={() => removeNode(node)}>
                    {deleting ? <LoaderCircle className="h-3.5 w-3.5 animate-spin" aria-hidden="true" /> : <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />}
                    {t('nodes.action.delete')}
                  </Button>
                ) : null}
              </div>
            </div>

            {(delayTask || speedTask) ? (
              <div role="status" className="mt-4 flex flex-wrap items-center gap-2 rounded-lg border border-accent/30 bg-accent-soft/55 px-3 py-2 text-xs text-accent-strong">
                <Activity className="h-3.5 w-3.5" aria-hidden="true" />
                {delayTask ? <span>{t(delayTask.state === 'queued' ? 'nodes.quality.queued' : 'nodes.delay.testing')}</span> : null}
                {speedTask ? (
                  <span>
                    {t(speedTask.state === 'queued' ? 'nodes.quality.queued' : 'nodes.quality.speedProgress', { done: formatBytes(speedTask.progressBytes, locale), total: formatBytes(SPEED_TEST_MAX_BYTES, locale), percent: speedPercent })}
                    {speedTask.state === 'running' ? <span className="ml-2 inline-block h-1.5 w-24 overflow-hidden rounded-full bg-surface-3 align-middle"><span className="block h-full rounded-full bg-accent transition-[width] duration-500" style={{ width: `${speedPercent}%` }} /></span> : null}
                  </span>
                ) : null}
                {speedTask ? <button className="focus-ring rounded px-1 underline underline-offset-2" onClick={() => void cancelTask(speedTask)}>{t('nodes.action.cancel')}</button> : null}
                {delayTask ? <button className="focus-ring rounded px-1 underline underline-offset-2" onClick={() => void cancelTask(delayTask)}>{t('nodes.action.cancel')}</button> : null}
              </div>
            ) : null}

            {(completed?.delay || completed?.speed) ? (
              <dl className="mt-4 grid gap-2 rounded-xl border border-border/70 bg-surface-2/35 p-3 text-xs sm:grid-cols-2">
                {completed.delay ? (
                  <div className="flex min-w-0 flex-col gap-1">
                    <dt className="text-muted">{t('nodes.quality.latency')}</dt>
                    {completed.delay.state === 'succeeded' ? (
                      <dd className="flex flex-wrap items-baseline gap-2"><span className="font-mono text-base font-semibold text-foreground">{completed.delay.latencyMs} ms</span><span className="text-muted">{formatDateTime(completed.delay.finishedAt ?? completed.delay.updatedAt, locale)}</span></dd>
                    ) : (
                      <dd role="status" className="text-danger">{t('nodes.delay.failed', { kind: errorText(completed.delay.errorCode) })}</dd>
                    )}
                  </div>
                ) : <div className="text-muted"><dt>{t('nodes.quality.latency')}</dt><dd className="mt-1">{t('nodes.quality.noDelay')}</dd></div>}
                {completed.speed ? (
                  <div className="flex min-w-0 flex-col gap-1">
                    <dt className="text-muted">{t('nodes.quality.speed')}</dt>
                    {completed.speed.state === 'succeeded' ? (
                      <>
                        <dd className="font-mono text-base font-semibold text-foreground">{formatRate(completed.speed.downloadBytesPerSecond, locale)}</dd>
                        <dd className="text-muted">{t('nodes.quality.speedDetail', { bytes: formatBytes(completed.speed.progressBytes, locale), ttfb: completed.speed.ttfbMs, elapsed: completed.speed.elapsedMs })}</dd>
                      </>
                    ) : (
                      <dd role="status" className="text-danger">{t('nodes.quality.speedFailed', { kind: errorText(completed.speed.errorCode) })}</dd>
                    )}
                  </div>
                ) : <div className="text-muted"><dt>{t('nodes.quality.speed')}</dt><dd className="mt-1">{t('nodes.quality.noSpeed')}</dd></div>}
              </dl>
            ) : null}

            <div className="mt-4 flex flex-wrap items-center gap-2">
              <span className="text-xs text-muted">{t('nodes.detail.sources')}</span>
              {node.sources.length === 0 ? <span className="text-xs text-faint">—</span> : node.sources.map((source, index) => (
                <Badge key={`${source.kind}:${source.subscriptionId}:${index}`} tone={source.kind === 'manual' ? 'neutral' : 'indigo'}>
                  {source.kind === 'manual' ? t('nodes.source.manual') : source.subscriptionName}
                </Badge>
              ))}
            </div>

            {history.some((task) => !isActiveQualityTask(task)) ? (
              <details className="mt-3 rounded-lg border border-border/60 bg-surface-2/25 px-3 py-2 text-xs text-muted">
                <summary className="flex cursor-pointer items-center gap-1.5 font-medium focus-ring">
                  <History className="h-3.5 w-3.5" aria-hidden="true" />
                  {t('nodes.quality.historyCount', { count: history.filter((task) => !isActiveQualityTask(task)).length })}
                </summary>
                <ul className="mt-2 divide-y divide-border/60">
                  {history.filter((task) => !isActiveQualityTask(task)).slice(0, 8).map((task) => (
                    <li key={task.id} className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 py-1.5">
                      <span>{t(task.kind === 'delay' ? 'nodes.quality.latency' : 'nodes.quality.speed')}</span>
                      <span className={task.state === 'succeeded' ? 'text-foreground' : task.state === 'canceled' ? '' : 'text-danger'}>
                        {task.state === 'succeeded'
                          ? task.kind === 'delay' ? `${task.latencyMs} ms` : formatRate(task.downloadBytesPerSecond, locale)
                          : task.state === 'canceled' ? t('nodes.quality.canceled') : errorText(task.errorCode)}
                      </span>
                      <span className="font-mono text-[11px]">{formatDateTime(task.finishedAt ?? task.updatedAt, locale)}</span>
                    </li>
                  ))}
                </ul>
              </details>
            ) : null}

            {node.detached ? (
              <p className="mt-3 flex items-start gap-2 rounded-lg border border-warning/30 bg-warning-soft/30 p-3 text-sm leading-6 text-warning">
                <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" aria-hidden="true" />
                {t('nodes.detail.detached')}
              </p>
            ) : null}

            {!deletable ? <p className="mt-3 text-xs leading-5 text-faint">{t('nodes.detail.deleteHint')}</p> : null}
          </Panel>
        )
      })}
    </div>
  )
}
