import { Link } from 'react-router-dom'
import {
  AlertTriangle,
  FileText,
  LoaderCircle,
  Pencil,
  Plus,
  RefreshCw,
  Rss,
  Trash2,
} from 'lucide-react'
import { useCallback, useEffect, useState, type ChangeEvent, type FormEvent } from 'react'
import { Badge } from '../components/ui/Badge'
import { Button } from '../components/ui/Button'
import { PageHeader } from '../components/ui/PageHeader'
import { Panel } from '../components/ui/Panel'
import { useI18n } from '../i18n/useI18n'
import { formatDateTime } from '../lib/format'
import {
  createSubscription,
  deleteSubscription,
  fetchSubscriptions,
  isSubscriptionUrl,
  refreshSubscription,
  subscriptionSourcePreview,
  updateSubscription,
  type CreateSubscriptionInput,
  type Subscription,
  type SubscriptionKind,
  type UpdateSubscriptionInput,
} from '../lib/subscriptions'

type FormState = {
  name: string
  kind: SubscriptionKind
  url: string
  content: string
  fileName: string
}

const EMPTY_FORM: FormState = {
  name: '',
  kind: 'url',
  url: '',
  content: '',
  fileName: '',
}

const INPUT_CLASS =
  'focus-ring h-10 w-full rounded-lg border border-border-strong bg-surface px-3 text-base placeholder:text-faint disabled:opacity-60 sm:text-sm'
const LABEL_CLASS = 'flex min-w-0 flex-col gap-1.5 text-sm'

function errorKind(error: unknown): string {
  return typeof error === 'object' && error !== null && 'kind' in error
    ? String((error as { kind: unknown }).kind)
    : 'network'
}

export function SubscriptionsPage() {
  const { locale, t } = useI18n()
  const [items, setItems] = useState<Subscription[]>([])
  const [loading, setLoading] = useState(true)
  const [busy, setBusy] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [formError, setFormError] = useState<string | null>(null)
  const [form, setForm] = useState<FormState>(EMPTY_FORM)
  const [editing, setEditing] = useState<Subscription | null>(null)
  const [fileInputKey, setFileInputKey] = useState(0)

  const errorText = useCallback(
    (kind: string) => {
      switch (kind) {
        case 'invalid_request':
          return t('subscriptions.errorKind.invalid_request')
        case 'forbidden':
          return t('subscriptions.errorKind.forbidden')
        case 'subscription_not_found':
          return t('subscriptions.errorKind.subscription_not_found')
        case 'not_found':
          return t('subscriptions.errorKind.not_found')
        case 'subscription_in_use':
          return t('subscriptions.errorKind.subscription_in_use')
        case 'subscription_refresh_failed':
          return t('subscriptions.errorKind.subscription_refresh_failed')
        case 'internal_error':
          return t('subscriptions.errorKind.internal_error')
        case 'timeout':
          return t('subscriptions.errorKind.timeout')
        case 'invalid_json':
          return t('subscriptions.errorKind.invalid_json')
        case 'invalid_response':
          return t('subscriptions.errorKind.invalid_response')
        case 'http':
          return t('subscriptions.errorKind.http')
        case 'network':
          return t('subscriptions.errorKind.network')
        default:
          return t('subscriptions.errorKind.http')
      }
    },
    [t],
  )

  const load = useCallback(
    async (showSpinner = true) => {
      if (showSpinner) setLoading(true)
      try {
        const next = await fetchSubscriptions()
        setItems(next)
        setError(null)
      } catch (err) {
        setError(t('subscriptions.error.action', { kind: errorText(errorKind(err)) }))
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
        const next = await fetchSubscriptions()
        if (cancelled) return
        setItems(next)
        setError(null)
      } catch (err) {
        if (!cancelled) {
          setError(t('subscriptions.error.action', { kind: errorText(errorKind(err)) }))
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
    setFormError(null)
    let failure: string | null = null
    try {
      await action()
    } catch (err) {
      failure = t('subscriptions.error.action', { kind: errorText(errorKind(err)) })
    }
    setBusy(null)
    // Always reload after a mutation so failed imports/refreshes expose the
    // updated status and lastError, and keep the action error visible.
    await load(false)
    if (failure) setError(failure)
  }

  const resetForm = () => {
    setForm(EMPTY_FORM)
    setEditing(null)
    setFormError(null)
    setFileInputKey((value) => value + 1)
  }

  const updateForm = (patch: Partial<FormState>) => {
    setForm((current) => ({ ...current, ...patch }))
    setFormError(null)
  }

  const beginEdit = (item: Subscription) => {
    setEditing(item)
    setForm({ name: item.name, kind: item.kind, url: '', content: '', fileName: '' })
    setFormError(null)
    setError(null)
    setFileInputKey((value) => value + 1)
  }

  const handleFile = async (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0]
    if (!file) {
      updateForm({ fileName: '' })
      return
    }
    setFormError(null)
    try {
      const text = await file.text()
      setForm((current) => ({ ...current, content: text, fileName: file.name }))
    } catch {
      setFormError(t('subscriptions.form.error.fileRead'))
    }
  }

  const validateCreate = (): CreateSubscriptionInput | null => {
    const name = form.name.trim()
    if (name.length === 0) {
      setFormError(t('subscriptions.form.error.nameRequired'))
      return null
    }
    if (form.kind === 'url') {
      if (form.url.trim().length === 0) {
        setFormError(t('subscriptions.form.error.urlRequired'))
        return null
      }
      if (!isSubscriptionUrl(form.url)) {
        setFormError(t('subscriptions.form.error.urlInvalid'))
        return null
      }
      return { name, kind: 'url', url: form.url.trim() }
    }
    if (form.content.trim().length === 0) {
      setFormError(t('subscriptions.form.error.contentRequired'))
      return null
    }
    return { name, kind: 'yaml', content: form.content }
  }

  const validateUpdate = (target: Subscription): UpdateSubscriptionInput | null => {
    const name = form.name.trim()
    if (name.length === 0) {
      setFormError(t('subscriptions.form.error.nameRequired'))
      return null
    }
    const input: UpdateSubscriptionInput = { name }
    if (target.kind === 'url') {
      if (form.url.trim().length > 0) {
        if (!isSubscriptionUrl(form.url)) {
          setFormError(t('subscriptions.form.error.urlInvalid'))
          return null
        }
        input.url = form.url.trim()
      }
    } else if (form.content.trim().length > 0) {
      input.content = form.content
    }
    return input
  }

  const submit = (event: FormEvent) => {
    event.preventDefault()
    setFormError(null)

    if (editing) {
      const target = editing
      const input = validateUpdate(target)
      if (!input) return
      void run('submit', async () => {
        await updateSubscription(target.id, input)
        resetForm()
      })
      return
    }

    const input = validateCreate()
    if (!input) return
    void run('submit', async () => {
      await createSubscription(input)
      resetForm()
    })
  }

  const importNow = (item: Subscription) => {
    void run(`refresh:${item.id}`, async () => {
      await refreshSubscription(item.id)
    })
  }

  const remove = (item: Subscription) => {
    if (!window.confirm(t('subscriptions.confirm.delete', { name: item.name }))) return
    void run(`delete:${item.id}`, async () => {
      await deleteSubscription(item.id)
      if (editing?.id === item.id) resetForm()
    })
  }

  const sourceLabel = (item: Subscription) =>
    item.kind === 'yaml'
      ? t('subscriptions.source.localYaml')
      : subscriptionSourcePreview(item) || t('subscriptions.source.urlFallback')

  return (
    <div className="animate-fade-in space-y-6 sm:space-y-8">
      <PageHeader
        title={t('nav.subscriptions')}
        description={t('subscriptions.description')}
        actions={
          <Button
            variant="ghost"
            size="sm"
            onClick={() => void load()}
            disabled={loading || busy !== null}
          >
            <RefreshCw
              className={loading ? 'h-4 w-4 animate-spin' : 'h-4 w-4'}
              aria-hidden="true"
            />
            {t('subscriptions.action.refresh')}
          </Button>
        }
      />
      <Link className="focus-ring inline-flex text-sm font-medium text-accent hover:underline" to="/settings">{t('canvas.ops')} →</Link>

      {error ? (
        <Panel role="alert" className="border-danger/40 bg-danger-soft/30 p-4 text-sm text-danger">
          {error}
        </Panel>
      ) : null}

      <Panel className="p-5 sm:p-6">
        <div className="flex items-start gap-3">
          {editing ? (
            <Pencil className="mt-0.5 h-5 w-5 shrink-0 text-accent" aria-hidden="true" />
          ) : (
            <Plus className="mt-0.5 h-5 w-5 shrink-0 text-accent" aria-hidden="true" />
          )}
          <div>
            <h2 className="text-base font-semibold">
              {editing ? t('subscriptions.form.editTitle') : t('subscriptions.form.title')}
            </h2>
            <p className="mt-1 text-sm leading-6 text-muted">{t('subscriptions.form.importHint')}</p>
          </div>
        </div>

        {formError ? (
          <p role="alert" className="mt-3 text-sm text-danger">
            {formError}
          </p>
        ) : null}

        <form className="mt-4 grid gap-4 sm:grid-cols-2" noValidate onSubmit={submit}>
          <label className={LABEL_CLASS}>
            <span>{t('subscriptions.form.name')}</span>
            <input
              className={INPUT_CLASS}
              value={form.name}
              onChange={(event) => updateForm({ name: event.target.value })}
              disabled={busy !== null}
              autoComplete="off"
              required
            />
          </label>

          {editing ? (
            <div className={LABEL_CLASS}>
              <span>{t('subscriptions.form.kind')}</span>
              <div className="flex h-10 items-center">
                <Badge tone="neutral">
                  {t(editing.kind === 'url' ? 'subscriptions.kind.url' : 'subscriptions.kind.yaml')}
                </Badge>
              </div>
              <span className="text-xs leading-5 text-muted">
                {t('subscriptions.form.kindLocked')}
              </span>
            </div>
          ) : (
            <label className={LABEL_CLASS}>
              <span>{t('subscriptions.form.kind')}</span>
              <select
                className={INPUT_CLASS}
                value={form.kind}
                onChange={(event) =>
                  updateForm({
                    kind: event.target.value as SubscriptionKind,
                    url: '',
                    content: '',
                    fileName: '',
                  })
                }
                disabled={busy !== null}
              >
                <option value="url">{t('subscriptions.kind.url')}</option>
                <option value="yaml">{t('subscriptions.kind.yaml')}</option>
              </select>
              <span className="text-xs leading-5 text-muted">
                {t('subscriptions.form.kindHint')}
              </span>
            </label>
          )}

          {editing ? (
            <div className="min-w-0 rounded-xl border border-border/70 bg-surface-2/40 p-3.5 sm:col-span-2">
              <p className="text-xs font-medium text-muted">
                {t('subscriptions.form.storedSource')}
              </p>
              <p className="wrap-anywhere mt-1 font-mono text-xs text-foreground/90">
                {sourceLabel(editing)}
              </p>
            </div>
          ) : null}

          {form.kind === 'url' ? (
            <label className={`${LABEL_CLASS} sm:col-span-2`}>
              <span>
                {editing ? t('subscriptions.form.urlReplace') : t('subscriptions.form.url')}
              </span>
              <input
                type="url"
                className={INPUT_CLASS}
                value={form.url}
                onChange={(event) => updateForm({ url: event.target.value })}
                placeholder="https://example.invalid/subscription"
                autoComplete="off"
                autoCapitalize="none"
                spellCheck={false}
                disabled={busy !== null}
                required={!editing}
              />
              <span className="text-xs leading-5 text-muted">
                {editing
                  ? t('subscriptions.form.urlReplaceHint')
                  : t('subscriptions.form.urlHint')}
              </span>
            </label>
          ) : (
            <div className="grid min-w-0 gap-4 sm:col-span-2 sm:grid-cols-2">
              <label className={LABEL_CLASS}>
                <span>
                  {editing
                    ? t('subscriptions.form.yamlReplace')
                    : t('subscriptions.form.yamlPaste')}
                </span>
                <textarea
                  className="focus-ring min-h-36 w-full rounded-lg border border-border-strong bg-surface px-3 py-2 font-mono text-xs leading-5 placeholder:text-faint disabled:opacity-60"
                  value={form.content}
                  onChange={(event) => updateForm({ content: event.target.value })}
                  placeholder="proxies: []"
                  spellCheck={false}
                  disabled={busy !== null}
                  required={!editing}
                />
                <span className="text-xs leading-5 text-muted">
                  {editing
                    ? t('subscriptions.form.yamlReplaceHint')
                    : t('subscriptions.form.contentHint')}
                </span>
              </label>

              <div className={LABEL_CLASS}>
                <span>{t('subscriptions.form.yamlFile')}</span>
                <input
                  key={fileInputKey}
                  type="file"
                  accept=".yaml,.yml,.txt,text/yaml,text/plain"
                  className="focus-ring w-full rounded-lg border border-border-strong bg-surface px-3 py-2 text-sm text-muted file:mr-3 file:rounded-md file:border-0 file:bg-surface-2 file:px-2.5 file:py-1 file:text-xs file:font-medium file:text-foreground disabled:opacity-60"
                  onChange={(event) => void handleFile(event)}
                  disabled={busy !== null}
                />
                <span className="text-xs leading-5 text-muted">
                  {t('subscriptions.form.yamlFileHint')}
                </span>
                {form.fileName ? (
                  <span className="flex items-center gap-1.5 text-xs text-muted">
                    <FileText className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
                    {t('subscriptions.form.selectedFile', { name: form.fileName })}
                  </span>
                ) : null}
              </div>
            </div>
          )}

          <div className="flex flex-wrap gap-2 sm:col-span-2">
            <Button
              type="submit"
              variant="primary"
              disabled={busy !== null}
              aria-busy={busy === 'submit'}
            >
              {busy === 'submit' ? (
                <LoaderCircle className="h-4 w-4 animate-spin" aria-hidden="true" />
              ) : editing ? (
                <Pencil className="h-4 w-4" aria-hidden="true" />
              ) : (
                <Plus className="h-4 w-4" aria-hidden="true" />
              )}
              {busy === 'submit'
                ? t('subscriptions.form.submitting')
                : editing
                  ? t('subscriptions.form.save')
                  : t('subscriptions.form.submit')}
            </Button>
            {editing ? (
              <Button variant="ghost" disabled={busy !== null} onClick={resetForm}>
                {t('subscriptions.form.cancel')}
              </Button>
            ) : null}
          </div>
        </form>
      </Panel>

      {loading && items.length === 0 ? (
        <Panel role="status" aria-live="polite" className="flex items-center gap-2 p-5 text-sm text-muted">
          <LoaderCircle className="h-4 w-4 animate-spin text-accent" aria-hidden="true" />
          {t('subscriptions.loading')}
        </Panel>
      ) : null}

      {!loading && !error && items.length === 0 ? (
        <Panel className="p-5 text-sm text-muted">{t('subscriptions.empty')}</Panel>
      ) : null}

      {items.map((item) => {
        const refreshing = busy === `refresh:${item.id}`
        const deleting = busy === `delete:${item.id}`
        const statusTone = item.status === 'ok' ? 'success' : item.status === 'error' ? 'danger' : 'neutral'
        const statusLabel =
          item.status === 'ok'
            ? t('subscriptions.status.ok')
            : item.status === 'error'
              ? t('subscriptions.status.error')
              : t('subscriptions.status.never')
        return (
          <Panel key={item.id} className="p-5 sm:p-6">
            <div className="flex flex-col gap-4 lg:flex-row lg:items-start lg:justify-between">
              <div className="flex min-w-0 items-start gap-3">
                <Rss className="mt-0.5 h-5 w-5 shrink-0 text-accent" aria-hidden="true" />
                <div className="min-w-0">
                  <div className="flex flex-wrap items-center gap-2">
                    <h2 className="wrap-anywhere text-base font-semibold">{item.name}</h2>
                    <Badge tone={statusTone}>{statusLabel}</Badge>
                    <Badge tone="neutral">
                      {t(
                        item.kind === 'url'
                          ? 'subscriptions.kind.url'
                          : 'subscriptions.kind.yaml',
                      )}
                    </Badge>
                  </div>
                  <p className="wrap-anywhere mt-1 text-sm text-muted">{sourceLabel(item)}</p>
                </div>
              </div>

              <div className="flex flex-wrap items-center gap-2">
                <Button
                  variant="secondary"
                  size="sm"
                  disabled={busy !== null}
                  aria-busy={refreshing}
                  onClick={() => importNow(item)}
                >
                  {refreshing ? (
                    <LoaderCircle className="h-3.5 w-3.5 animate-spin" aria-hidden="true" />
                  ) : (
                    <RefreshCw className="h-3.5 w-3.5" aria-hidden="true" />
                  )}
                  {t(
                    refreshing
                      ? 'subscriptions.action.importing'
                      : 'subscriptions.action.import',
                  )}
                </Button>
                <Button
                  variant="ghost"
                  size="sm"
                  disabled={busy !== null}
                  onClick={() => beginEdit(item)}
                >
                  <Pencil className="h-3.5 w-3.5" aria-hidden="true" />
                  {t('subscriptions.action.edit')}
                </Button>
                <Button
                  variant="ghost"
                  size="sm"
                  disabled={busy !== null}
                  onClick={() => remove(item)}
                >
                  {deleting ? (
                    <LoaderCircle className="h-3.5 w-3.5 animate-spin" aria-hidden="true" />
                  ) : (
                    <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                  )}
                  {t('subscriptions.action.delete')}
                </Button>
              </div>
            </div>

            <dl className="mt-4 grid gap-2 text-sm sm:grid-cols-2">
              <div className="flex justify-between gap-3 border-b border-border/50 py-1.5">
                <dt className="text-muted">{t('subscriptions.detail.nodes')}</dt>
                <dd className="font-medium">{item.nodeCount}</dd>
              </div>
              {item.skippedCount > 0 ? (
                <div className="flex justify-between gap-3 border-b border-border/50 py-1.5">
                  <dt className="text-muted">{t('subscriptions.detail.skipped')}</dt>
                  <dd className="font-medium">{item.skippedCount}</dd>
                </div>
              ) : null}
              <div className="flex justify-between gap-3 border-b border-border/50 py-1.5">
                <dt className="text-muted">{t('subscriptions.detail.lastSuccess')}</dt>
                <dd className="text-right">
                  {item.lastSuccessAt
                    ? formatDateTime(item.lastSuccessAt, locale)
                    : t('subscriptions.detail.never')}
                </dd>
              </div>
              <div className="flex justify-between gap-3 border-b border-border/50 py-1.5">
                <dt className="text-muted">{t('subscriptions.detail.lastAttempt')}</dt>
                <dd className="text-right">
                  {item.lastAttemptAt
                    ? formatDateTime(item.lastAttemptAt, locale)
                    : t('subscriptions.detail.never')}
                </dd>
              </div>
            </dl>

            {item.lastError ? (
              <div className="mt-3 rounded-lg border border-danger/30 bg-danger-soft/30 p-3 text-sm text-danger">
                <p className="flex items-center gap-2 font-medium">
                  <AlertTriangle className="h-4 w-4 shrink-0" aria-hidden="true" />
                  {t('subscriptions.detail.lastError')}
                </p>
                <p className="wrap-anywhere mt-1 leading-6">{item.lastError}</p>
              </div>
            ) : null}
          </Panel>
        )
      })}
    </div>
  )
}
