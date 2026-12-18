import { Link } from 'react-router-dom'
import { AlertTriangle, Gauge, LoaderCircle, RefreshCw, Search, Trash2, Waypoints } from 'lucide-react'
import { useCallback, useEffect, useMemo, useState } from 'react'
import { NodeForm } from '../components/nodes/NodeForm'
import { Badge } from '../components/ui/Badge'
import { Button } from '../components/ui/Button'
import { PageHeader } from '../components/ui/PageHeader'
import { Panel } from '../components/ui/Panel'
import { useI18n } from '../i18n/useI18n'
import { formatDateTime } from '../lib/format'
import {
  createNode,
  deleteNode,
  fetchNodes,
  isDeletableNode,
  testNodeDelay,
  type CreateNodeInput,
  type ProxyNode,
} from '../lib/nodes'
import { fetchSubscriptions, type Subscription } from '../lib/subscriptions'

type DelayState =
  | { status: 'testing' }
  | { status: 'ok'; delayMs: number; testedAt: string }
  | { status: 'error'; kind: string }

function errorKind(error: unknown): string {
  return typeof error === 'object' && error !== null && 'kind' in error
    ? String((error as { kind: unknown }).kind)
    : 'network'
}

const INPUT_CLASS =
  'focus-ring h-10 w-full rounded-lg border border-border-strong bg-surface px-3 text-base placeholder:text-faint sm:text-sm'
const LABEL_CLASS = 'flex min-w-0 flex-col gap-1.5 text-sm'

export function NodesPage() {
  const { locale, t } = useI18n()
  const [nodes, setNodes] = useState<ProxyNode[]>([])
  const [subscriptions, setSubscriptions] = useState<Subscription[]>([])
  const [loading, setLoading] = useState(true)
  const [busy, setBusy] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [search, setSearch] = useState('')
  const [protocolFilter, setProtocolFilter] = useState('')
  const [sourceFilter, setSourceFilter] = useState('')
  const [formKey, setFormKey] = useState(0)
  const [delayTests, setDelayTests] = useState<Record<string, DelayState>>({})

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

  const load = useCallback(
    async (showSpinner = true) => {
      if (showSpinner) setLoading(true)
      try {
        const [nextNodes, nextSubscriptions] = await Promise.all([
          fetchNodes(),
          fetchSubscriptions(),
        ])
        setNodes(nextNodes)
        setSubscriptions(nextSubscriptions)
        setProtocolFilter((current) =>
          current && !nextNodes.some((node) => node.type === current) ? '' : current,
        )
        setSourceFilter((current) =>
          current && current !== 'manual' && !nextSubscriptions.some((item) => item.id === current)
            ? ''
            : current,
        )
        setError(null)
      } catch (err) {
        setError(t('nodes.error.action', { kind: errorText(errorKind(err)) }))
      } finally {
        if (showSpinner) setLoading(false)
      }
    },
    [errorText, t],
  )

  useEffect(() => {
    let cancelled = false
    const initialLoad = async () => {
      try {
        const [nextNodes, nextSubscriptions] = await Promise.all([
          fetchNodes(),
          fetchSubscriptions(),
        ])
        if (cancelled) return
        setNodes(nextNodes)
        setSubscriptions(nextSubscriptions)
        setError(null)
      } catch (err) {
        if (!cancelled) {
          setError(t('nodes.error.action', { kind: errorText(errorKind(err)) }))
        }
      } finally {
        if (!cancelled) setLoading(false)
      }
    }
    void initialLoad()
    return () => {
      cancelled = true
    }
  }, [errorText, t])

  const run = async (key: string, action: () => Promise<unknown>) => {
    setBusy(key)
    setError(null)
    let failure: string | null = null
    try {
      await action()
    } catch (err) {
      failure = t('nodes.error.action', { kind: errorText(errorKind(err)) })
    }
    setBusy(null)
    await load(false)
    if (failure) setError(failure)
  }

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
  }

  const removeNode = (node: ProxyNode) => {
    if (!isDeletableNode(node)) return
    if (!window.confirm(t('nodes.confirm.delete', { name: node.name }))) return
    void run(`delete:${node.id}`, async () => {
      await deleteNode(node.id)
      setDelayTests((current) => {
        const next = { ...current }
        delete next[node.id]
        return next
      })
    })
  }

  const runDelayTest = async (node: ProxyNode) => {
    setDelayTests((current) => ({ ...current, [node.id]: { status: 'testing' } }))
    try {
      const result = await testNodeDelay(node.id)
      setDelayTests((current) => ({
        ...current,
        [node.id]: { status: 'ok', delayMs: result.delayMs, testedAt: result.testedAt },
      }))
    } catch (err) {
      setDelayTests((current) => ({
        ...current,
        [node.id]: { status: 'error', kind: errorKind(err) },
      }))
    }
  }

  const protocols = useMemo(
    () => Array.from(new Set(nodes.map((node) => node.type))).sort(),
    [nodes],
  )

  const filtered = useMemo(() => {
    const query = search.trim().toLowerCase()
    return nodes.filter((node) => {
      if (query) {
        const matchesName = node.name.toLowerCase().includes(query)
        const matchesServer = node.server.toLowerCase().includes(query)
        if (!matchesName && !matchesServer) return false
      }
      if (protocolFilter && node.type !== protocolFilter) return false
      if (sourceFilter === 'manual') {
        if (!node.sources.some((source) => source.kind === 'manual')) return false
      } else if (sourceFilter) {
        if (
          !node.sources.some(
            (source) => source.kind === 'subscription' && source.subscriptionId === sourceFilter,
          )
        ) {
          return false
        }
      }
      return true
    })
  }, [nodes, protocolFilter, search, sourceFilter])

  const filtersActive = search.trim().length > 0 || protocolFilter !== '' || sourceFilter !== ''
  const clearFilters = () => {
    setSearch('')
    setProtocolFilter('')
    setSourceFilter('')
  }

  return (
    <div className="animate-fade-in space-y-6 sm:space-y-8">
      <PageHeader
        title={t('nav.nodes')}
        description={t('nodes.description')}
        actions={
          <Button
            variant="ghost"
            size="sm"
            onClick={() => void load()}
            disabled={loading || busy !== null}
          >
            <RefreshCw className="h-4 w-4" aria-hidden="true" />
            {t('nodes.action.refresh')}
          </Button>
        }
      />
      <Link className="focus-ring inline-flex text-sm font-medium text-accent hover:underline" to="/diagnostics">{t('canvas.probeTitle')} →</Link>

      {error ? (
        <Panel role="alert" className="border-danger/40 bg-danger-soft/30 p-4 text-sm text-danger">
          {error}
        </Panel>
      ) : null}

      <Panel className="p-5 sm:p-6">
        <div className="flex items-start gap-3">
          <Waypoints className="mt-0.5 h-5 w-5 shrink-0 text-accent" aria-hidden="true" />
          <div>
            <h2 className="text-base font-semibold">{t('nodes.form.title')}</h2>
            <p className="mt-1 text-sm leading-6 text-muted">{t('nodes.form.description')}</p>
          </div>
        </div>
        <NodeForm
          key={formKey}
          busy={busy !== null}
          submitting={busy === 'create'}
          onSubmit={submitNode}
        />
      </Panel>

      <Panel className="p-4 sm:p-5">
        <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)_minmax(0,1fr)_auto] lg:items-end">
          <label className={LABEL_CLASS}>
            <span>{t('nodes.filter.search')}</span>
            <div className="relative">
              <Search
                className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-faint"
                aria-hidden="true"
              />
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
            <select
              className={INPUT_CLASS}
              value={protocolFilter}
              onChange={(event) => setProtocolFilter(event.target.value)}
            >
              <option value="">{t('nodes.filter.protocolAll')}</option>
              {protocols.map((protocol) => (
                <option key={protocol} value={protocol}>
                  {protocol}
                </option>
              ))}
            </select>
          </label>

          <label className={LABEL_CLASS}>
            <span>{t('nodes.filter.source')}</span>
            <select
              className={INPUT_CLASS}
              value={sourceFilter}
              onChange={(event) => setSourceFilter(event.target.value)}
            >
              <option value="">{t('nodes.filter.sourceAll')}</option>
              <option value="manual">{t('nodes.filter.sourceManual')}</option>
              {subscriptions.map((subscription) => (
                <option key={subscription.id} value={subscription.id}>
                  {subscription.name}
                </option>
              ))}
            </select>
          </label>

          <div className="flex sm:col-span-2 lg:col-span-1 lg:justify-end">
            {filtersActive ? (
              <Button variant="ghost" size="sm" onClick={clearFilters}>
                {t('nodes.filter.clear')}
              </Button>
            ) : null}
          </div>
        </div>
      </Panel>

      {!loading ? (
        <p className="text-sm text-muted">
          {t('nodes.count', { shown: filtered.length, total: nodes.length })}
        </p>
      ) : null}

      {loading && nodes.length === 0 ? (
        <Panel role="status" aria-live="polite" className="flex items-center gap-2 p-5 text-sm text-muted">
          <LoaderCircle className="h-4 w-4 animate-spin text-accent" aria-hidden="true" />
          {t('nodes.loading')}
        </Panel>
      ) : null}

      {!loading && !error && nodes.length === 0 ? (
        <Panel className="p-5 text-sm text-muted">{t('nodes.empty')}</Panel>
      ) : null}

      {!loading && nodes.length > 0 && filtered.length === 0 ? (
        <Panel className="p-5 text-sm text-muted">{t('nodes.emptyFiltered')}</Panel>
      ) : null}

      {filtered.map((node) => {
        const delay = delayTests[node.id]
        const deletable = isDeletableNode(node)
        const deleting = busy === `delete:${node.id}`
        return (
          <Panel key={node.id} className="p-5 sm:p-6">
            <div className="flex flex-col gap-4 lg:flex-row lg:items-start lg:justify-between">
              <div className="min-w-0">
                <div className="flex flex-wrap items-center gap-2">
                  <h2 className="wrap-anywhere text-base font-semibold">{node.name}</h2>
                  <Badge tone="accent">{node.type}</Badge>
                  {node.manual ? <Badge tone="neutral">{t('nodes.detail.manual')}</Badge> : null}
                  {node.detached ? (
                    <Badge tone="warning">{t('nodes.detail.detachedBadge')}</Badge>
                  ) : null}
                </div>
                <p className="wrap-anywhere mt-1 font-mono text-xs text-muted sm:text-sm">
                  {node.server}:{node.port}
                </p>
              </div>

              <div className="flex flex-wrap items-center gap-2">
                <Button
                  variant="secondary"
                  size="sm"
                  disabled={busy !== null || delay?.status === 'testing'}
                  aria-busy={delay?.status === 'testing'}
                  onClick={() => void runDelayTest(node)}
                >
                  {delay?.status === 'testing' ? (
                    <LoaderCircle className="h-3.5 w-3.5 animate-spin" aria-hidden="true" />
                  ) : (
                    <Gauge className="h-3.5 w-3.5" aria-hidden="true" />
                  )}
                  {t(delay?.status === 'testing' ? 'nodes.action.testingDelay' : 'nodes.action.testDelay')}
                </Button>
                {deletable ? (
                  <Button
                    variant="ghost"
                    size="sm"
                    disabled={busy !== null}
                    onClick={() => removeNode(node)}
                  >
                    {deleting ? (
                      <LoaderCircle className="h-3.5 w-3.5 animate-spin" aria-hidden="true" />
                    ) : (
                      <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                    )}
                    {t('nodes.action.delete')}
                  </Button>
                ) : null}
              </div>
            </div>

            {delay ? (
              <div role="status" className="mt-3 flex flex-wrap items-center gap-2 text-sm">
                {delay.status === 'testing' ? (
                  <span className="text-muted">{t('nodes.delay.testing')}</span>
                ) : null}
                {delay.status === 'ok' ? (
                  <>
                    <Badge tone="accent">{t('nodes.delay.ms', { ms: delay.delayMs })}</Badge>
                    <span className="text-xs text-muted">
                      {t('nodes.delay.testedAt', {
                        time: formatDateTime(delay.testedAt, locale),
                      })}
                    </span>
                  </>
                ) : null}
                {delay.status === 'error' ? (
                  <span className="text-danger">
                    {t('nodes.delay.failed', { kind: errorText(delay.kind) })}
                  </span>
                ) : null}
              </div>
            ) : null}

            <div className="mt-4 flex flex-wrap items-center gap-2">
              <span className="text-xs text-muted">{t('nodes.detail.sources')}</span>
              {node.sources.length === 0 ? (
                <span className="text-xs text-faint">—</span>
              ) : (
                node.sources.map((source, index) => (
                  <Badge
                    key={`${source.kind}:${source.subscriptionId}:${index}`}
                    tone={source.kind === 'manual' ? 'neutral' : 'indigo'}
                  >
                    {source.kind === 'manual' ? t('nodes.source.manual') : source.subscriptionName}
                  </Badge>
                ))
              )}
            </div>

            {node.detached ? (
              <p className="mt-3 flex items-start gap-2 rounded-lg border border-warning/30 bg-warning-soft/30 p-3 text-sm leading-6 text-warning">
                <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" aria-hidden="true" />
                {t('nodes.detail.detached')}
              </p>
            ) : null}

            {!deletable ? (
              <p className="mt-3 text-xs leading-5 text-faint">{t('nodes.detail.deleteHint')}</p>
            ) : null}
          </Panel>
        )
      })}
    </div>
  )
}
