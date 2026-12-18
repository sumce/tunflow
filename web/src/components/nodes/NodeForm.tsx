import { LoaderCircle, Plus } from 'lucide-react'
import { useState, type FormEvent } from 'react'
import type { MessageKey } from '../../i18n'
import { useI18n } from '../../i18n/useI18n'
import type { CreateNodeInput } from '../../lib/nodes'
import { Button } from '../ui/Button'

type NodeProtocol = 'ss' | 'vmess' | 'vless' | 'trojan' | 'hysteria2' | 'tuic' | 'socks5' | 'http' | 'https'

const PROTOCOLS: readonly NodeProtocol[] = [
  'ss',
  'vmess',
  'vless',
  'trojan',
  'hysteria2',
  'tuic',
  'socks5',
  'http',
  'https',
]

type FieldKey =
  | 'cipher'
  | 'password'
  | 'uuid'
  | 'alterId'
  | 'tls'
  | 'servername'
  | 'network'
  | 'wsPath'
  | 'wsHost'
  | 'flow'
  | 'clientFingerprint'
  | 'sni'
  | 'skipCertVerify'
  | 'username'

type FieldValues = {
  cipher: string
  password: string
  uuid: string
  alterId: string
  tls: boolean
  servername: string
  network: string
  wsPath: string
  wsHost: string
  flow: string
  clientFingerprint: string
  sni: string
  skipCertVerify: boolean
  username: string
}

const EMPTY_FIELDS: FieldValues = {
  cipher: '',
  password: '',
  uuid: '',
  alterId: '',
  tls: false,
  servername: '',
  network: '',
  wsPath: '',
  wsHost: '',
  flow: '',
  clientFingerprint: '',
  sni: '',
  skipCertVerify: false,
  username: '',
}

type FieldSpec = {
  key: FieldKey
  labelKey: MessageKey
  kind: 'text' | 'password' | 'number' | 'checkbox'
  placeholder?: string
  autoComplete?: string
  show?: (values: FieldValues) => boolean
}

const usesWebSocket = (values: FieldValues) => values.network.trim().toLowerCase() === 'ws'

const PROTOCOL_FIELDS: Record<NodeProtocol, readonly FieldSpec[]> = {
  ss: [
    { key: 'cipher', labelKey: 'nodes.field.cipher', kind: 'text', autoComplete: 'off' },
    { key: 'password', labelKey: 'nodes.field.password', kind: 'password', autoComplete: 'new-password' },
  ],
  vmess: [
    { key: 'uuid', labelKey: 'nodes.field.uuid', kind: 'text', autoComplete: 'off' },
    { key: 'alterId', labelKey: 'nodes.field.alterId', kind: 'number', placeholder: '0' },
    { key: 'cipher', labelKey: 'nodes.field.cipher', kind: 'text', autoComplete: 'off' },
    { key: 'tls', labelKey: 'nodes.field.tls', kind: 'checkbox' },
    { key: 'servername', labelKey: 'nodes.field.servername', kind: 'text', autoComplete: 'off' },
    { key: 'network', labelKey: 'nodes.field.network', kind: 'text', placeholder: 'tcp / ws / grpc' },
    { key: 'wsPath', labelKey: 'nodes.field.wsPath', kind: 'text', placeholder: '/ws', show: usesWebSocket },
    { key: 'wsHost', labelKey: 'nodes.field.wsHost', kind: 'text', placeholder: 'example.invalid', show: usesWebSocket },
  ],
  vless: [
    { key: 'uuid', labelKey: 'nodes.field.uuid', kind: 'text', autoComplete: 'off' },
    { key: 'flow', labelKey: 'nodes.field.flow', kind: 'text', autoComplete: 'off' },
    { key: 'tls', labelKey: 'nodes.field.tls', kind: 'checkbox' },
    { key: 'servername', labelKey: 'nodes.field.servername', kind: 'text', autoComplete: 'off' },
    {
      key: 'clientFingerprint',
      labelKey: 'nodes.field.clientFingerprint',
      kind: 'text',
      placeholder: 'chrome',
    },
    { key: 'network', labelKey: 'nodes.field.network', kind: 'text', placeholder: 'tcp / ws / grpc' },
    { key: 'wsPath', labelKey: 'nodes.field.wsPath', kind: 'text', placeholder: '/ws', show: usesWebSocket },
    { key: 'wsHost', labelKey: 'nodes.field.wsHost', kind: 'text', placeholder: 'example.invalid', show: usesWebSocket },
  ],
  trojan: [
    { key: 'password', labelKey: 'nodes.field.password', kind: 'password', autoComplete: 'new-password' },
    { key: 'sni', labelKey: 'nodes.field.sni', kind: 'text', placeholder: 'example.invalid' },
    { key: 'skipCertVerify', labelKey: 'nodes.field.skipCertVerify', kind: 'checkbox' },
  ],
  hysteria2: [
    { key: 'password', labelKey: 'nodes.field.password', kind: 'password', autoComplete: 'new-password' },
    { key: 'sni', labelKey: 'nodes.field.sni', kind: 'text', placeholder: 'example.invalid' },
    { key: 'skipCertVerify', labelKey: 'nodes.field.skipCertVerify', kind: 'checkbox' },
  ],
  tuic: [
    { key: 'uuid', labelKey: 'nodes.field.uuid', kind: 'text', autoComplete: 'off' },
    { key: 'password', labelKey: 'nodes.field.password', kind: 'password', autoComplete: 'new-password' },
    { key: 'sni', labelKey: 'nodes.field.sni', kind: 'text', placeholder: 'example.invalid' },
    { key: 'skipCertVerify', labelKey: 'nodes.field.skipCertVerify', kind: 'checkbox' },
  ],
  socks5: [
    { key: 'username', labelKey: 'nodes.field.username', kind: 'text', autoComplete: 'off' },
    { key: 'password', labelKey: 'nodes.field.password', kind: 'password', autoComplete: 'new-password' },
    { key: 'tls', labelKey: 'nodes.field.tls', kind: 'checkbox' },
  ],
  http: [
    { key: 'username', labelKey: 'nodes.field.username', kind: 'text', autoComplete: 'off' },
    { key: 'password', labelKey: 'nodes.field.password', kind: 'password', autoComplete: 'new-password' },
    { key: 'tls', labelKey: 'nodes.field.tls', kind: 'checkbox' },
    { key: 'sni', labelKey: 'nodes.field.sni', kind: 'text', placeholder: 'example.invalid' },
  ],
  https: [
    { key: 'username', labelKey: 'nodes.field.username', kind: 'text', autoComplete: 'off' },
    { key: 'password', labelKey: 'nodes.field.password', kind: 'password', autoComplete: 'new-password' },
    { key: 'sni', labelKey: 'nodes.field.sni', kind: 'text', placeholder: 'example.invalid' },
    { key: 'skipCertVerify', labelKey: 'nodes.field.skipCertVerify', kind: 'checkbox' },
  ],
}

const CONFIG_KEYS: Partial<Record<FieldKey, string>> = {
  cipher: 'cipher',
  password: 'password',
  uuid: 'uuid',
  alterId: 'alterId',
  tls: 'tls',
  servername: 'servername',
  network: 'network',
  flow: 'flow',
  clientFingerprint: 'client-fingerprint',
  sni: 'sni',
  skipCertVerify: 'skip-cert-verify',
  username: 'username',
}

const RESERVED_CONFIG_KEYS = ['name', 'type', 'server', 'port', '__proto__'] as const

const INPUT_CLASS =
  'focus-ring h-10 w-full rounded-lg border border-border-strong bg-surface px-3 text-base placeholder:text-faint disabled:opacity-60 sm:text-sm'
const LABEL_CLASS = 'flex min-w-0 flex-col gap-1.5 text-sm'

type BuiltConfig = { config: Record<string, unknown> } | { errorKey: MessageKey }

function buildConfig(protocol: NodeProtocol, values: FieldValues): BuiltConfig {
  const specs = PROTOCOL_FIELDS[protocol]
  const config: Record<string, unknown> = {}

  for (const spec of specs) {
    if (spec.show && !spec.show(values)) continue
    if (spec.key === 'wsPath' || spec.key === 'wsHost') continue

    if (spec.kind === 'checkbox') {
      if (values[spec.key] === true) {
        const key = CONFIG_KEYS[spec.key]
        if (key) config[key] = true
      }
      continue
    }

    const raw = values[spec.key]
    if (typeof raw !== 'string' || raw.trim().length === 0) continue

    if (spec.key === 'alterId') {
      const trimmed = raw.trim()
      if (!/^\d+$/.test(trimmed)) return { errorKey: 'nodes.form.error.alterId' }
      const value = Number(trimmed)
      if (!Number.isSafeInteger(value)) return { errorKey: 'nodes.form.error.alterId' }
      config.alterId = value
      continue
    }

    const key = CONFIG_KEYS[spec.key]
    if (!key) continue
    // Passwords may intentionally contain surrounding whitespace; identifiers,
    // paths and host names are trimmed before they reach Mihomo config.
    config[key] = spec.key === 'password' ? raw : raw.trim()
  }

  const wsSpecs = specs.filter((spec) => spec.key === 'wsPath' || spec.key === 'wsHost')
  if (wsSpecs.length > 0 && (!wsSpecs[0].show || wsSpecs[0].show(values))) {
    const wsOptions: Record<string, unknown> = {}
    const path = values.wsPath.trim()
    const host = values.wsHost.trim()
    if (path.length > 0) wsOptions.path = path
    if (host.length > 0) wsOptions.headers = { Host: host }
    if (Object.keys(wsOptions).length > 0) config['ws-opts'] = wsOptions
  }

  return { config }
}

type NodeFormProps = {
  busy: boolean
  submitting: boolean
  onSubmit: (input: CreateNodeInput) => Promise<void> | void
}

export function NodeForm({ busy, submitting, onSubmit }: NodeFormProps) {
  const { t } = useI18n()
  const [name, setName] = useState('')
  const [type, setType] = useState<NodeProtocol | ''>('')
  const [server, setServer] = useState('')
  const [port, setPort] = useState('')
  const [fields, setFields] = useState<FieldValues>(() => ({ ...EMPTY_FIELDS }))
  const [advanced, setAdvanced] = useState('')
  const [formError, setFormError] = useState<string | null>(null)

  const fieldsSpecs = type ? PROTOCOL_FIELDS[type] : []
  const updateField = (key: FieldKey, value: string | boolean) => {
    setFields((current) => ({ ...current, [key]: value }))
  }

  const submit = async (event: FormEvent) => {
    event.preventDefault()
    setFormError(null)

    const trimmedName = name.trim()
    if (trimmedName.length === 0) {
      setFormError(t('nodes.form.error.name'))
      return
    }
    if (!type) {
      setFormError(t('nodes.form.error.type'))
      return
    }
    const trimmedServer = server.trim()
    if (trimmedServer.length === 0) {
      setFormError(t('nodes.form.error.server'))
      return
    }
    const trimmedPort = port.trim()
    if (!/^\d+$/.test(trimmedPort)) {
      setFormError(t('nodes.form.error.port'))
      return
    }
    const portNumber = Number(trimmedPort)
    if (!Number.isSafeInteger(portNumber) || portNumber < 1 || portNumber > 65535) {
      setFormError(t('nodes.form.error.port'))
      return
    }

    const built = buildConfig(type, fields)
    if ('errorKey' in built) {
      setFormError(t(built.errorKey))
      return
    }

    let config = built.config
    const advancedText = advanced.trim()
    if (advancedText.length > 0) {
      let parsed: unknown
      try {
        parsed = JSON.parse(advancedText)
      } catch {
        setFormError(t('nodes.form.error.advancedJson'))
        return
      }
      if (typeof parsed !== 'object' || parsed === null || Array.isArray(parsed)) {
        setFormError(t('nodes.form.error.advancedJson'))
        return
      }
      const extra = parsed as Record<string, unknown>
      if (RESERVED_CONFIG_KEYS.some((key) => Object.hasOwn(extra, key))) {
        setFormError(t('nodes.form.error.advancedReserved'))
        return
      }
      config = { ...config, ...extra }
    }
    // Mihomo models an HTTPS proxy as the `http` protocol with TLS enabled.
    // The form exposes it as a separate user-facing choice instead of asking
    // users to know that implementation detail; force TLS after advanced JSON
    // so a conflicting extra field cannot silently downgrade HTTPS to HTTP.
    if (type === 'https') config = { ...config, tls: true }

    try {
      await onSubmit({ name: trimmedName, type: type === 'https' ? 'http' : type, server: trimmedServer, port: portNumber, config })
    } catch {
      // The page maps and displays Controller errors; keep the typed values.
    }
  }

  return (
    <form className="mt-4 grid gap-4 sm:grid-cols-2" noValidate onSubmit={(event) => void submit(event)}>
      {formError ? (
        <p role="alert" className="text-sm text-danger sm:col-span-2">
          {formError}
        </p>
      ) : null}

      <label className={LABEL_CLASS}>
        <span>{t('nodes.form.name')}</span>
        <input
          className={INPUT_CLASS}
          value={name}
          onChange={(event) => setName(event.target.value)}
          disabled={busy}
          autoComplete="off"
          required
        />
      </label>

      <label className={LABEL_CLASS}>
        <span>{t('nodes.form.type')}</span>
        <select
          className={INPUT_CLASS}
          value={type}
          onChange={(event) => setType(event.target.value as NodeProtocol | '')}
          disabled={busy}
          required
        >
          <option value="" disabled>
            {t('nodes.form.typePlaceholder')}
          </option>
          {PROTOCOLS.map((protocol) => (
            <option key={protocol} value={protocol}>
              {protocol}
            </option>
          ))}
        </select>
      </label>

      <label className={LABEL_CLASS}>
        <span>{t('nodes.form.server')}</span>
        <input
          className={INPUT_CLASS}
          value={server}
          onChange={(event) => setServer(event.target.value)}
          disabled={busy}
          placeholder="example.invalid"
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          required
        />
      </label>

      <label className={LABEL_CLASS}>
        <span>{t('nodes.form.port')}</span>
        <input
          type="number"
          min={1}
          max={65535}
          className={INPUT_CLASS}
          value={port}
          onChange={(event) => setPort(event.target.value)}
          disabled={busy}
          placeholder="443"
          inputMode="numeric"
          required
        />
      </label>

      {fieldsSpecs.map((spec) => {
        if (spec.show && !spec.show(fields)) return null

        if (spec.kind === 'checkbox') {
          return (
            <label
              key={spec.key}
              className="flex min-h-10 items-center gap-2.5 rounded-lg border border-border bg-surface-2/40 px-3 py-2 text-sm"
            >
              <input
                type="checkbox"
                className="focus-ring h-4 w-4 shrink-0"
                style={{ accentColor: 'var(--accent)' }}
                checked={fields[spec.key] === true}
                onChange={(event) => updateField(spec.key, event.target.checked)}
                disabled={busy}
              />
              <span>{t(spec.labelKey)}</span>
            </label>
          )
        }

        const value = fields[spec.key]
        return (
          <label key={spec.key} className={LABEL_CLASS}>
            <span>{t(spec.labelKey)}</span>
            <input
              type={spec.kind === 'password' ? 'password' : spec.kind === 'number' ? 'number' : 'text'}
              className={INPUT_CLASS}
              value={typeof value === 'string' ? value : ''}
              onChange={(event) => updateField(spec.key, event.target.value)}
              disabled={busy}
              placeholder={spec.placeholder}
              autoComplete={spec.autoComplete ?? 'off'}
              autoCapitalize="none"
              spellCheck={false}
              min={spec.kind === 'number' ? 0 : undefined}
              step={spec.kind === 'number' ? 1 : undefined}
              inputMode={spec.kind === 'number' ? 'numeric' : undefined}
            />
          </label>
        )
      })}

      <label className="flex min-w-0 flex-col gap-1.5 text-sm sm:col-span-2">
        <span>{t('nodes.form.advanced')}</span>
        <textarea
          className="focus-ring min-h-28 w-full rounded-lg border border-border-strong bg-surface px-3 py-2 font-mono text-xs leading-5 placeholder:text-faint disabled:opacity-60"
          value={advanced}
          onChange={(event) => setAdvanced(event.target.value)}
          placeholder={'{\n  "reality-opts": {}\n}'}
          disabled={busy}
          spellCheck={false}
        />
        <span className="text-xs leading-5 text-muted">{t('nodes.form.advancedHint')}</span>
      </label>

      <p className="text-xs leading-5 text-muted sm:col-span-2">{t('nodes.form.secretHint')}</p>

      <div className="sm:col-span-2">
        <Button type="submit" variant="primary" disabled={busy} aria-busy={submitting}>
          {submitting ? (
            <LoaderCircle className="h-4 w-4 animate-spin" aria-hidden="true" />
          ) : (
            <Plus className="h-4 w-4" aria-hidden="true" />
          )}
          {t(submitting ? 'nodes.form.submitting' : 'nodes.form.submit')}
        </Button>
      </div>
    </form>
  )
}
