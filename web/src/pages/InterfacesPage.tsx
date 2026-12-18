import {
  Plus,
  Cpu,
  LoaderCircle,
  Network,
  Pencil,
  Play,
  RefreshCw,
  RotateCw,
  Square,
  Trash2,
  Waypoints,
} from 'lucide-react'
import { useCallback, useEffect, useState, type FormEvent } from 'react'
import { Link } from 'react-router-dom'
import { Badge } from '../components/ui/Badge'
import { Button } from '../components/ui/Button'
import { PageHeader } from '../components/ui/PageHeader'
import { Panel } from '../components/ui/Panel'
import { buttonStyles } from '../components/ui/buttonStyles'
import { InterfaceDiagnosticsPanel } from '../components/interfaces/InterfaceDiagnosticsPanel'
import { useI18n } from '../i18n/useI18n'
import { fetchCoreArtifacts, type CoreArtifact } from '../lib/core-downloads'
import {
  createInterface,
  deleteInterface,
  diagnoseInterface,
  fetchCoreRuntime,
  fetchInterfaces,
  prepareCore,
  restartInterface,
  startInterface,
  stopInterface,
  updateInterface,
  type CoreRuntimeStatus,
  type InterfaceDiagnostics,
  type InterfaceExitMode,
  type InterfaceInput,
  type VirtualInterface,
} from '../lib/interfaces'
import { fetchNodes, type ProxyNode } from '../lib/nodes'

type FormState = {
  name: string
  sourceIp: string
  exitMode: InterfaceExitMode
  nodeId: string
  socks5Host: string
  socks5Port: string
  socks5Username: string
  socks5Password: string
}

const EMPTY_FORM: FormState = {
  name: 'lan-a',
  sourceIp: '',
  exitMode: 'socks5',
  nodeId: '',
  socks5Host: '',
  socks5Port: '1080',
  socks5Username: '',
  socks5Password: '',
}

function errorKind(error: unknown): string {
  return typeof error === 'object' && error !== null && 'kind' in error
    ? String((error as { kind: unknown }).kind)
    : 'network'
}

export function InterfacesPage() {
  const { t } = useI18n()
  const [items, setItems] = useState<VirtualInterface[]>([])
  const [nodes, setNodes] = useState<ProxyNode[]>([])
  const [runtime, setRuntime] = useState<CoreRuntimeStatus | null>(null)
  const [artifacts, setArtifacts] = useState<CoreArtifact[]>([])
  const [form, setForm] = useState<FormState>(EMPTY_FORM)
  const [legacy, setLegacy] = useState(false)
  const [editing, setEditing] = useState<VirtualInterface | null>(null)
  const [loading, setLoading] = useState(true)
  const [busy, setBusy] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [diagnostics, setDiagnostics] = useState<InterfaceDiagnostics | null>(null)

  const errorText = useCallback(
    (kind: string) => {
      switch (kind) {
        case 'invalid_policy':
        case 'native_not_ready':
          return t(`canvas.${kind}`)
        case 'invalid_tun_address':
          return t('interfaces.address.invalid')
        case 'tun_address_in_use':
          return t('interfaces.address.conflict')
        case 'invalid_request':
          return t('interfaces.errorKind.invalid_request')
        case 'forbidden':
          return t('interfaces.errorKind.forbidden')
        case 'interface_not_found':
          return t('interfaces.errorKind.interface_not_found')
        case 'interface_exists':
          return t('interfaces.errorKind.interface_exists')
        case 'node_not_found':
          return t('interfaces.errorKind.node_not_found')
        case 'node_in_use':
          return t('interfaces.errorKind.node_in_use')
        case 'core_not_prepared':
          return t('interfaces.errorKind.core_not_prepared')
        case 'exit_unavailable':
          return t('interfaces.errorKind.exit_unavailable')
        case 'apply_failed_restored':
          return t('interfaces.errorKind.apply_failed_restored')
        case 'rollback_failed':
          return t('interfaces.errorKind.rollback_failed')
        case 'internal_error':
          return t('interfaces.errorKind.internal_error')
        case 'timeout':
          return t('interfaces.errorKind.timeout')
        case 'invalid_response':
          return t('interfaces.errorKind.invalid_response')
        case 'http':
          return t('interfaces.errorKind.http')
        default:
          return t('interfaces.errorKind.network')
      }
    },
    [t],
  )

  const load = useCallback(async (showSpinner = true) => {
    if (showSpinner) setLoading(true)
    setDiagnostics(null)
    try {
      const [nextItems, nextRuntime, nextArtifacts, nextNodes] = await Promise.all([
        fetchInterfaces(),
        fetchCoreRuntime(),
        fetchCoreArtifacts(),
        fetchNodes(),
      ])
      setItems(nextItems)
      setRuntime(nextRuntime)
      setArtifacts(nextArtifacts)
      setNodes(nextNodes)
      setError(null)
    } catch (err) {
      setError(t('interfaces.error.action', { kind: errorText(errorKind(err)) }))
    } finally {
      if (showSpinner) setLoading(false)
    }
  }, [errorText, t])

  useEffect(() => {
    let cancelled = false
    const initialLoad = async () => {
      try {
        const [nextItems, nextRuntime, nextArtifacts, nextNodes] = await Promise.all([
          fetchInterfaces(),
          fetchCoreRuntime(),
          fetchCoreArtifacts(),
          fetchNodes(),
        ])
        if (cancelled) return
        setItems(nextItems)
        setRuntime(nextRuntime)
        setArtifacts(nextArtifacts)
        setNodes(nextNodes)
        setError(null)
      } catch (err) {
        if (!cancelled) {
          setError(t('interfaces.error.action', { kind: errorText(errorKind(err)) }))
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

  const diagnose = async (id: string) => {
    setBusy(`diagnose:${id}`)
    setError(null)
    try {
      setDiagnostics(await diagnoseInterface(id))
    } catch (err) {
      setDiagnostics(null)
      setError(t('interfaces.error.action', { kind: errorText(errorKind(err)) }))
    } finally {
      setBusy(null)
    }
  }

  const run = async (
    key: string,
    action: () => Promise<unknown>,
    diagnoseAfter = false,
  ) => {
    setBusy(key)
    setError(null)
    setDiagnostics(null)
    let failure: string | null = null
    let result: unknown
    try {
      result = await action()
    } catch (err) {
      failure = t('interfaces.error.action', { kind: errorText(errorKind(err)) })
    }
    setBusy(null)
    // Reload the real list after every mutation; keep the action error visible
    // even when the reload itself succeeds.
    await load(false)
    if (failure) {
      setError(failure)
      return
    }
    if (diagnoseAfter) {
      const id =
        typeof result === 'object' && result !== null && 'id' in result
          ? String((result as { id: unknown }).id)
          : null
      if (id) void diagnose(id)
    }
  }

  const prepare = () => {
    const candidate = artifacts.find((item) => item.arch === runtime?.arch) ?? artifacts[0]
    if (!candidate) {
      setError(t('interfaces.core.noArtifact'))
      return
    }
    void run('prepare', async () => {
      await prepareCore(candidate.version)
    })
  }

  const submit = (event: FormEvent) => {
    event.preventDefault()
    if (form.exitMode === 'node' && form.nodeId.length === 0) {
      setError(t('interfaces.form.nodeRequired'))
      return
    }
    const input: InterfaceInput = {
      name: form.name.trim(),
      sourceIp: form.sourceIp.trim(),
      exitMode: form.exitMode,
    }
    if (form.exitMode === 'node') {
      input.nodeId = form.nodeId
    } else {
      input.socks5Host = form.socks5Host.trim()
      input.socks5Port = Number(form.socks5Port)
      input.socks5Username = form.socks5Username
      input.socks5Password = form.socks5Password
    }
    void run('submit', async () => {
      const result = editing
        ? await updateInterface(editing.id, input)
        : await createInterface(input)
      setEditing(null)
      setLegacy(false)
      setForm(EMPTY_FORM)
      return result
    }, editing?.state === 'running')
  }

  const beginEdit = (item: VirtualInterface) => {
    setEditing(item)
    setForm({
      name: item.name,
      sourceIp: item.sourceIp,
      exitMode: item.exitMode,
      nodeId: item.nodeId,
      socks5Host: item.socks5Host,
      socks5Port: item.socks5Port > 0 ? String(item.socks5Port) : '1080',
      socks5Username: '',
      socks5Password: '',
    })
  }

  const selectedNode = form.exitMode === 'node' ? nodes.find((node) => node.id === form.nodeId) : undefined

  return (
    <div className="animate-fade-in space-y-6 sm:space-y-8">
      <PageHeader
        title={t('nav.interfaces')}
        description={t('interfaces.description')}
        actions={
          <Button variant="ghost" size="sm" onClick={() => void load()} disabled={loading || busy !== null}>
            <RefreshCw className="h-4 w-4" aria-hidden="true" />
            {t('interfaces.action.refresh')}
          </Button>
        }
      />

      <div className="flex flex-wrap items-center gap-2">
        <Link className={buttonStyles({ variant: 'primary' })} to="/topology?create=1">
          <Plus size={16} />{t('canvas.new')}
        </Link>
        {!items.some(item => item.exitMode !== 'policy') && (
          <Button variant="ghost" onClick={() => setLegacy(!legacy)}>{t('canvas.legacy')}</Button>
        )}
      </div>

      {error ? (
        <Panel role="alert" className="border-danger/40 bg-danger-soft/30 p-4 text-sm text-danger">
          {error}
        </Panel>
      ) : null}

      {!loading && !error && nodes.length === 0 ? (
        <Panel className="border-warning/40 bg-warning-soft/30 p-4 sm:p-5">
          <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
            <div className="flex items-start gap-3">
              <Waypoints className="mt-0.5 h-5 w-5 shrink-0 text-warning" aria-hidden="true" />
              <p className="text-sm leading-6 text-foreground/90">
                {t('interfaces.nodes.emptyHint')}
              </p>
            </div>
            <Link to="/nodes" className={buttonStyles({ variant: 'secondary', size: 'sm' })}>
              <Waypoints className="h-4 w-4" aria-hidden="true" />
              {t('interfaces.nodes.emptyAction')}
            </Link>
          </div>
        </Panel>
      ) : null}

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
                <p className="mt-1 text-xs text-muted">
                  {t('interfaces.core.notRunning')}
                </p>
              ) : null}
              {!runtime?.ready ? (
                <p className="mt-1 text-xs text-muted">{t('interfaces.core.prepareHint')}</p>
              ) : null}
            </div>
          </div>
          {!runtime?.ready ? (
            <Button
              variant="primary"
              onClick={prepare}
              disabled={loading || busy !== null || artifacts.length === 0}
            >
              {busy === 'prepare' ? t('common.loading') : t('interfaces.core.prepare')}
            </Button>
          ) : null}
        </div>
      </Panel>

      {loading && items.length === 0 ? (
        <Panel role="status" aria-live="polite" className="flex items-center gap-2 p-5 text-sm text-muted">
          <LoaderCircle className="h-4 w-4 animate-spin text-accent" aria-hidden="true" />
          {t('interfaces.loading')}
        </Panel>
      ) : null}

      {!loading && !error && items.length === 0 && !editing ? (
        <Panel className="p-5 text-sm text-muted">{t('interfaces.empty')}</Panel>
      ) : null}

      {items.map((item) => {
        const exitNode = nodes.find((node) => node.id === item.nodeId)
        const exitNodeName = item.nodeName || exitNode?.name || item.nodeId || '—'
        const stateKey =
          item.state === 'running'
            ? 'interfaces.state.running'
            : item.state === 'error'
              ? 'interfaces.state.error'
              : 'interfaces.state.stopped'
        return (
          <Panel key={item.id} className="p-5 sm:p-6">
            <div className="flex flex-wrap items-start justify-between gap-3">
              <div className="flex items-start gap-3">
                <Network className="mt-0.5 h-5 w-5 text-accent" aria-hidden="true" />
                <div>
                  <h2 className="text-base font-semibold">{item.name}</h2>
                  <p className="mt-1 text-sm text-muted">
                    {item.exitMode === 'policy'
                      ? [item.logicalName, t('canvas.rules', { count: item.ruleCount ?? 0 }), item.revision ? 'v'+item.revision : t('canvas.unapplied')].join(' · ')
                      : item.exitMode === 'node'
                      ? `${item.sourceIp} → ${exitNodeName}`
                      : `${item.sourceIp} → ${item.socks5Host}:${item.socks5Port}`}
                  </p>
                </div>
              </div>
              <Badge tone={item.state === 'running' ? 'success' : item.state === 'error' ? 'danger' : 'neutral'}>
                {t(stateKey)}
              </Badge>
            </div>
            <dl className="mt-4 grid gap-x-6 gap-y-2 text-sm sm:grid-cols-2">
              <div className="flex justify-between gap-3 border-b border-border/50 py-1.5">
                <dt className="text-muted">{t('interfaces.detail.exitMode')}</dt>
                <dd>
                  {t(
                    item.exitMode === 'policy' ? 'canvas.policy' : item.exitMode === 'node'
                      ? 'interfaces.exitMode.node'
                      : 'interfaces.exitMode.socks5',
                  )}
                </dd>
              </div>
              {item.exitMode !== 'socks5' ? (
                <div className="flex justify-between gap-3 border-b border-border/50 py-1.5">
                  <dt className="text-muted">{t(item.exitMode === 'policy' ? 'canvas.default' : 'interfaces.detail.node')}</dt>
                  <dd className="wrap-anywhere text-right font-medium">{exitNodeName}</dd>
                </div>
              ) : (
                <div className="flex justify-between gap-3 border-b border-border/50 py-1.5">
                  <dt className="text-muted">{t('interfaces.detail.credentials')}</dt>
                  <dd>
                    {item.hasCredentials
                      ? t('interfaces.detail.hasCredentials')
                      : t('interfaces.detail.noCredentials')}
                  </dd>
                </div>
              )}
              <div className="flex justify-between gap-3 border-b border-border/50 py-1.5">
                <dt className="text-muted">{t('interfaces.detail.device')}</dt>
                <dd className="font-mono text-xs">{item.device || '—'}</dd>
              </div>
              <div className="flex justify-between gap-3 border-b border-border/50 py-1.5">
                <dt className="text-muted">{t('interfaces.detail.core')}</dt>
                <dd className="font-mono text-xs">{item.coreVersion || '—'}</dd>
              </div>
              {item.exitMode === 'policy' && (
                <>
                  <div className="flex flex-wrap justify-between gap-2 border-b border-border/50 py-1.5">
                    <dt className="text-muted">
                      {item.state === 'stopped' ? t('interfaces.address.reserved') : 'TUN IPv4'}
                    </dt>
                    <dd className="wrap-anywhere font-mono text-xs">
                      {item.state === 'stopped'
                        ? item.configuredIPv4 || '—'
                        : item.tunIPv4 || t('interfaces.address.pending')}
                    </dd>
                  </div>
                  {item.tunIPv6 && (
                    <div className="flex flex-wrap justify-between gap-2 border-b border-border/50 py-1.5">
                      <dt className="text-muted">TUN IPv6</dt>
                      <dd className="wrap-anywhere font-mono text-xs">{item.tunIPv6}</dd>
                    </div>
                  )}
                  {item.tunMTU && (
                    <div className="flex justify-between gap-3 border-b border-border/50 py-1.5">
                      <dt className="text-muted">MTU</dt>
                      <dd className="font-mono text-xs">{item.tunMTU}</dd>
                    </div>
                  )}
                </>
              )}
            </dl>
            {item.exitMode === 'policy' && item.state === 'running' && item.netifdProtocol !== 'tunflow' && (
              <p className="mt-3 text-xs text-warning">
                {t(item.netifdProtocol === 'none' ? 'interfaces.address.compat' : 'interfaces.address.unknown')}
              </p>
            )}
            {item.lastError ? (
              <p className="mt-3 text-sm text-danger">
                {t('interfaces.error.last', { error: item.lastError })}
              </p>
            ) : null}
            {item.state !== 'stopped' ? (
              <InterfaceDiagnosticsPanel
                native={item.exitMode === 'policy'}
                diagnostics={diagnostics?.interfaceId === item.id ? diagnostics : null}
                busy={busy === `diagnose:${item.id}`}
                onDiagnose={() => void diagnose(item.id)}
              />
            ) : null}
            <div className="mt-4 flex flex-wrap gap-2">
              {item.state !== 'stopped' ? (
                <Button
                  variant="secondary"
                  size="sm"
                  disabled={busy !== null}
                  onClick={() => void run(`stop:${item.id}`, () => stopInterface(item.id))}
                >
                  <Square className="h-3.5 w-3.5" aria-hidden="true" />
                  {t('interfaces.action.stop')}
                </Button>
              ) : null}
              {item.state !== 'running' ? (
                <Button
                  variant="primary"
                  size="sm"
                  disabled={busy !== null || !runtime?.ready || (item.exitMode === 'policy' && !item.revision)}
                  onClick={() =>
                    void run(`start:${item.id}`, () => startInterface(item.id), true)
                  }
                >
                  <Play className="h-3.5 w-3.5" aria-hidden="true" />
                  {t('interfaces.action.start')}
                </Button>
              ) : null}
              {item.state === 'running' ? (
                <Button
                  variant="secondary"
                  size="sm"
                  disabled={busy !== null}
                  onClick={() =>
                    void run(
                      `restart:${item.id}`,
                      () => restartInterface(item.id),
                      true,
                    )
                  }
                >
                  <RotateCw className="h-3.5 w-3.5" aria-hidden="true" />
                  {t('interfaces.action.restart')}
                </Button>
              ) : null}
              {item.exitMode === 'policy' ? (
                <Link className={buttonStyles({ variant: 'secondary', size: 'sm' })} to={'/topology?interface=' + item.id}>
                  <Pencil size={14} />{t('canvas.open')}
                </Link>
              ) : <Button variant="ghost" size="sm" disabled={busy !== null} onClick={() => beginEdit(item)}>
                <Pencil className="h-3.5 w-3.5" aria-hidden="true" />
                {t('interfaces.action.edit')}
              </Button>}
              <Button
                variant="ghost"
                size="sm"
                disabled={busy !== null}
                onClick={() => window.confirm(t('canvas.confirmDelete')) && void run(`delete:${item.id}`, () => deleteInterface(item.id))}
              >
                <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                {t('interfaces.action.delete')}
              </Button>
            </div>
          </Panel>
        )
      })}

      {editing || legacy ? (
        <Panel className="p-5 sm:p-6">
          <h2 className="text-base font-semibold">
            {editing ? t('interfaces.form.editTitle') : t('interfaces.form.title')}
          </h2>
          {editing?.state === 'running' ? (
            <p className="mt-2 text-sm leading-6 text-muted">
              {t('interfaces.form.runningNote')}
            </p>
          ) : null}
          <form className="mt-4 grid gap-4 sm:grid-cols-2" onSubmit={submit}>
            <label className="flex flex-col gap-1.5 text-sm">
              <span>{t('interfaces.name')}</span>
              <input
                className="rounded-lg border border-border bg-surface-2/60 px-3 py-2"
                value={form.name}
                onChange={(event) => setForm({ ...form, name: event.target.value })}
                disabled={busy !== null}
                required
              />
            </label>
            <label className="flex flex-col gap-1.5 text-sm">
              <span>{t('interfaces.sourceIp')}</span>
              <input
                className="rounded-lg border border-border bg-surface-2/60 px-3 py-2 font-mono"
                placeholder="192.168.1.50"
                value={form.sourceIp}
                onChange={(event) => setForm({ ...form, sourceIp: event.target.value })}
                disabled={busy !== null}
                required
              />
              <span className="text-xs text-muted">{t('interfaces.sourceHint')}</span>
            </label>
            <label className="flex flex-col gap-1.5 text-sm sm:col-span-2">
              <span>{t('interfaces.form.exitMode')}</span>
              <select
                className="focus-ring rounded-lg border border-border-strong bg-surface px-3 py-2"
                value={form.exitMode}
                onChange={(event) =>
                  setForm({ ...form, exitMode: event.target.value as InterfaceExitMode })
                }
                disabled={busy !== null}
              >
                <option value="socks5">{t('interfaces.exitMode.socks5')}</option>
                <option value="node" disabled={nodes.length === 0}>
                  {t('interfaces.exitMode.node')}
                </option>
              </select>
              <span className="text-xs leading-5 text-muted">
                {form.exitMode === 'node'
                  ? t('interfaces.form.nodeHint')
                  : t('interfaces.form.socksHint')}
              </span>
            </label>
            {form.exitMode === 'node' ? (
              <>
                <label className="flex flex-col gap-1.5 text-sm sm:col-span-2">
                  <span>{t('interfaces.form.node')}</span>
                  <select
                    className="focus-ring rounded-lg border border-border-strong bg-surface px-3 py-2"
                    value={form.nodeId}
                    onChange={(event) => setForm({ ...form, nodeId: event.target.value })}
                    disabled={busy !== null}
                    required
                  >
                    <option value="" disabled>
                      {t('interfaces.form.nodePlaceholder')}
                    </option>
                    {nodes.map((node) => (
                      <option key={node.id} value={node.id}>
                        {`${node.name} · ${node.type} · ${node.server}:${node.port}`}
                      </option>
                    ))}
                  </select>
                </label>
                {selectedNode ? (
                  <div className="min-w-0 rounded-xl border border-border/70 bg-surface-2/40 p-3.5 text-sm sm:col-span-2">
                    <p className="text-xs font-medium text-muted">
                      {t('interfaces.form.selectedNode')}
                    </p>
                    <p className="mt-1 flex flex-wrap items-center gap-2">
                      <span className="wrap-anywhere font-medium">{selectedNode.name}</span>
                      <span className="wrap-anywhere font-mono text-xs text-muted">
                        {selectedNode.type} · {selectedNode.server}:{selectedNode.port}
                      </span>
                    </p>
                  </div>
                ) : null}
              </>
            ) : (
              <>
                <label className="flex flex-col gap-1.5 text-sm">
                  <span>{t('interfaces.socksHost')}</span>
                  <input
                    className="rounded-lg border border-border bg-surface-2/60 px-3 py-2"
                    placeholder="proxy.example.invalid"
                    value={form.socks5Host}
                    onChange={(event) => setForm({ ...form, socks5Host: event.target.value })}
                    disabled={busy !== null}
                    required
                  />
                </label>
                <label className="flex flex-col gap-1.5 text-sm">
                  <span>{t('interfaces.socksPort')}</span>
                  <input
                    type="number"
                    min={1}
                    max={65535}
                    className="rounded-lg border border-border bg-surface-2/60 px-3 py-2"
                    value={form.socks5Port}
                    onChange={(event) => setForm({ ...form, socks5Port: event.target.value })}
                    disabled={busy !== null}
                    required
                  />
                </label>
                <label className="flex flex-col gap-1.5 text-sm">
                  <span>{t('interfaces.socksUsername')}</span>
                  <input
                    className="rounded-lg border border-border bg-surface-2/60 px-3 py-2"
                    autoComplete="off"
                    value={form.socks5Username}
                    onChange={(event) => setForm({ ...form, socks5Username: event.target.value })}
                    disabled={busy !== null}
                  />
                </label>
                <label className="flex flex-col gap-1.5 text-sm">
                  <span>{t('interfaces.socksPassword')}</span>
                  <input
                    type="password"
                    className="rounded-lg border border-border bg-surface-2/60 px-3 py-2"
                    autoComplete="new-password"
                    value={form.socks5Password}
                    onChange={(event) => setForm({ ...form, socks5Password: event.target.value })}
                    disabled={busy !== null}
                  />
                  {editing?.hasCredentials ? (
                    <span className="text-xs text-muted">{t('interfaces.credentialsSaved')}</span>
                  ) : null}
                </label>
              </>
            )}
            <div className="flex flex-wrap gap-2 sm:col-span-2">
              <Button type="submit" variant="primary" disabled={busy !== null || !runtime?.ready}>
                {busy === 'submit' ? t('common.loading') : editing ? t('interfaces.form.save') : t('interfaces.form.submit')}
              </Button>
              {editing ? (
                <Button
                  variant="ghost"
                  disabled={busy !== null}
                  onClick={() => {
                    setEditing(null)
                    setForm(EMPTY_FORM)
                  }}
                >
                  {t('interfaces.form.cancel')}
                </Button>
              ) : null}
            </div>
          </form>
        </Panel>
      ) : null}
    </div>
  )
}
