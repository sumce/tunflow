import { AlertTriangle, Cpu, Network, Pencil, Play, RefreshCw, Square, Trash2 } from 'lucide-react'
import { useCallback, useEffect, useState, type FormEvent } from 'react'
import { Badge } from '../components/ui/Badge'
import { Button } from '../components/ui/Button'
import { PageHeader } from '../components/ui/PageHeader'
import { Panel } from '../components/ui/Panel'
import { useI18n } from '../i18n/useI18n'
import { fetchCoreArtifacts, type CoreArtifact } from '../lib/core-downloads'
import {
  createInterface,
  deleteInterface,
  fetchCoreRuntime,
  fetchInterfaces,
  prepareCore,
  startInterface,
  stopInterface,
  updateInterface,
  type CoreRuntimeStatus,
  type InterfaceInput,
  type VirtualInterface,
} from '../lib/interfaces'

type FormState = {
  name: string
  sourceIp: string
  socks5Host: string
  socks5Port: string
  socks5Username: string
  socks5Password: string
}

const EMPTY_FORM: FormState = {
  name: 'lan-a',
  sourceIp: '',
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
  const [runtime, setRuntime] = useState<CoreRuntimeStatus | null>(null)
  const [artifacts, setArtifacts] = useState<CoreArtifact[]>([])
  const [form, setForm] = useState<FormState>(EMPTY_FORM)
  const [editing, setEditing] = useState<VirtualInterface | null>(null)
  const [loading, setLoading] = useState(true)
  const [busy, setBusy] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)

  const errorText = useCallback(
    (kind: string) => {
      switch (kind) {
        case 'invalid_request':
          return t('interfaces.errorKind.invalid_request')
        case 'forbidden':
          return t('interfaces.errorKind.forbidden')
        case 'interface_not_found':
          return t('interfaces.errorKind.interface_not_found')
        case 'interface_exists':
          return t('interfaces.errorKind.interface_exists')
        case 'core_not_prepared':
          return t('interfaces.errorKind.core_not_prepared')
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

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const [nextItems, nextRuntime, nextArtifacts] = await Promise.all([
        fetchInterfaces(),
        fetchCoreRuntime(),
        fetchCoreArtifacts(),
      ])
      setItems(nextItems)
      setRuntime(nextRuntime)
      setArtifacts(nextArtifacts)
      setError(null)
    } catch (err) {
      setError(t('interfaces.error.action', { kind: errorText(errorKind(err)) }))
    } finally {
      setLoading(false)
    }
  }, [errorText, t])

  useEffect(() => {
    let cancelled = false
    const initialLoad = async () => {
      try {
        const [nextItems, nextRuntime, nextArtifacts] = await Promise.all([
          fetchInterfaces(),
          fetchCoreRuntime(),
          fetchCoreArtifacts(),
        ])
        if (cancelled) return
        setItems(nextItems)
        setRuntime(nextRuntime)
        setArtifacts(nextArtifacts)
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

  const run = async (key: string, action: () => Promise<unknown>) => {
    setBusy(key)
    setError(null)
    try {
      await action()
    } catch (err) {
      setError(t('interfaces.error.action', { kind: errorText(errorKind(err)) }))
    } finally {
      setBusy(null)
      await load()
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
    const input: InterfaceInput = {
      name: form.name.trim(),
      sourceIp: form.sourceIp.trim(),
      socks5Host: form.socks5Host.trim(),
      socks5Port: Number(form.socks5Port),
      socks5Username: form.socks5Username,
      socks5Password: form.socks5Password,
    }
    void run('submit', async () => {
      if (editing) {
        await updateInterface(editing.id, input)
      } else {
        await createInterface(input)
      }
      setEditing(null)
      setForm(EMPTY_FORM)
    })
  }

  const beginEdit = (item: VirtualInterface) => {
    setEditing(item)
    setForm({
      name: item.name,
      sourceIp: item.sourceIp,
      socks5Host: item.socks5Host,
      socks5Port: String(item.socks5Port),
      socks5Username: '',
      socks5Password: '',
    })
  }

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

      <Panel className="border-warning/40 bg-warning-soft/30 p-4 sm:p-5">
        <div className="flex items-start gap-3">
          <AlertTriangle className="mt-0.5 h-5 w-5 shrink-0 text-warning" aria-hidden="true" />
          <p className="text-sm leading-6 text-foreground/90">{t('interfaces.mvp.notice')}</p>
        </div>
      </Panel>

      {error ? (
        <Panel role="alert" className="border-danger/40 bg-danger-soft/30 p-4 text-sm text-danger">
          {error}
        </Panel>
      ) : null}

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
            onClick={prepare}
            disabled={loading || busy !== null || artifacts.length === 0}
          >
            {busy === 'prepare' ? t('common.loading') : t('interfaces.core.prepare')}
          </Button>
        </div>
      </Panel>

      {items.length === 0 && !editing ? (
        <Panel className="p-5 text-sm text-muted">{t('interfaces.empty')}</Panel>
      ) : null}

      {items.map((item) => {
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
                    {item.sourceIp} → {item.socks5Host}:{item.socks5Port}
                  </p>
                </div>
              </div>
              <Badge tone={item.state === 'running' ? 'success' : item.state === 'error' ? 'danger' : 'neutral'}>
                {t(stateKey)}
              </Badge>
            </div>
            <dl className="mt-4 grid gap-2 text-sm sm:grid-cols-2">
              <div className="flex justify-between gap-3 border-b border-border/50 py-1.5">
                <dt className="text-muted">{t('interfaces.detail.device')}</dt>
                <dd className="font-mono text-xs">{item.device || '—'}</dd>
              </div>
              <div className="flex justify-between gap-3 border-b border-border/50 py-1.5">
                <dt className="text-muted">{t('interfaces.detail.core')}</dt>
                <dd className="font-mono text-xs">{item.coreVersion || '—'}</dd>
              </div>
              <div className="flex justify-between gap-3 border-b border-border/50 py-1.5">
                <dt className="text-muted">{t('interfaces.detail.credentials')}</dt>
                <dd>{item.hasCredentials ? t('interfaces.detail.hasCredentials') : t('interfaces.detail.noCredentials')}</dd>
              </div>
            </dl>
            {item.lastError ? (
              <p className="mt-3 text-sm text-danger">
                {t('interfaces.error.last', { error: item.lastError })}
              </p>
            ) : null}
            <div className="mt-4 flex flex-wrap gap-2">
              {item.state === 'running' ? (
                <Button
                  variant="secondary"
                  size="sm"
                  disabled={busy !== null}
                  onClick={() => void run(`stop:${item.id}`, () => stopInterface(item.id))}
                >
                  <Square className="h-3.5 w-3.5" aria-hidden="true" />
                  {t('interfaces.action.stop')}
                </Button>
              ) : (
                <Button
                  variant="primary"
                  size="sm"
                  disabled={busy !== null || !runtime?.ready}
                  onClick={() => void run(`start:${item.id}`, () => startInterface(item.id))}
                >
                  <Play className="h-3.5 w-3.5" aria-hidden="true" />
                  {t('interfaces.action.start')}
                </Button>
              )}
              <Button variant="ghost" size="sm" disabled={busy !== null} onClick={() => beginEdit(item)}>
                <Pencil className="h-3.5 w-3.5" aria-hidden="true" />
                {t('interfaces.action.edit')}
              </Button>
              <Button
                variant="ghost"
                size="sm"
                disabled={busy !== null}
                onClick={() => void run(`delete:${item.id}`, () => deleteInterface(item.id))}
              >
                <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                {t('interfaces.action.delete')}
              </Button>
            </div>
          </Panel>
        )
      })}

      {editing || items.length === 0 ? (
        <Panel className="p-5 sm:p-6">
          <h2 className="text-base font-semibold">
            {editing ? t('interfaces.form.editTitle') : t('interfaces.form.title')}
          </h2>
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
            <label className="flex flex-col gap-1.5 text-sm">
              <span>{t('interfaces.socksHost')}</span>
              <input
                className="rounded-lg border border-border bg-surface-2/60 px-3 py-2"
                placeholder="proxy.example.net"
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
