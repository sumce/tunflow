import {
  CheckCircle2,
  CircleAlert,
  CircleMinus,
  LoaderCircle,
  ShieldCheck,
} from 'lucide-react'
import type { MessageKey } from '../../i18n'
import { useI18n } from '../../i18n/useI18n'
import { formatDateTime } from '../../lib/format'
import type {
  DiagnosticOverall,
  InterfaceDiagnosticCheck,
  InterfaceDiagnostics,
} from '../../lib/interfaces'
import { Badge, type BadgeTone } from '../ui/Badge'
import { Button } from '../ui/Button'
import { Panel } from '../ui/Panel'

const CHECK_KEYS: Record<string, MessageKey> = {
  netifd: 'canvas.netifd',
  ingress: 'canvas.ingress',
  engine: 'interfaces.diagnostics.check.engine',
  tun: 'interfaces.diagnostics.check.tun',
  policyRule: 'interfaces.diagnostics.check.policyRule',
  policyRoute: 'interfaces.diagnostics.check.policyRoute',
  nftables: 'interfaces.diagnostics.check.nftables',
  firewall4: 'interfaces.diagnostics.check.firewall4',
  nodeConnectivity: 'interfaces.diagnostics.check.nodeConnectivity',
  proxyEgress: 'interfaces.diagnostics.check.proxyEgress',
}

const OVERALL_META: Record<DiagnosticOverall, { label: MessageKey; hint: MessageKey; tone: BadgeTone }> = {
  healthy: {
    label: 'interfaces.diagnostics.overall.healthy',
    hint: 'interfaces.diagnostics.overallHint.healthy',
    tone: 'success',
  },
  degraded: {
    label: 'interfaces.diagnostics.overall.degraded',
    hint: 'interfaces.diagnostics.overallHint.degraded',
    tone: 'warning',
  },
  failed: {
    label: 'interfaces.diagnostics.overall.failed',
    hint: 'interfaces.diagnostics.overallHint.failed',
    tone: 'danger',
  },
  stopped: {
    label: 'interfaces.diagnostics.overall.stopped',
    hint: 'interfaces.diagnostics.overallHint.stopped',
    tone: 'neutral',
  },
}

function CheckIcon({ status }: { status: InterfaceDiagnosticCheck['status'] }) {
  if (status === 'ok') {
    return <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0 text-success" aria-hidden="true" />
  }
  if (status === 'failed') {
    return <CircleAlert className="mt-0.5 h-4 w-4 shrink-0 text-danger" aria-hidden="true" />
  }
  return <CircleMinus className="mt-0.5 h-4 w-4 shrink-0 text-faint" aria-hidden="true" />
}

function CheckRow({ check }: { check: InterfaceDiagnosticCheck }) {
  const { t } = useI18n()
  const labelKey = CHECK_KEYS[check.id]
  const label = labelKey ? t(labelKey) : check.id
  const skippedDetail =
    check.status === 'skipped'
      ? check.id === 'ingress' ? t('canvas.ingressHint') : check.id === 'nodeConnectivity'
        ? t('interfaces.diagnostics.udpSkipped')
        : check.id === 'firewall4'
          ? t('interfaces.diagnostics.firewallSkipped')
          : ''
      : ''
  const detail =
    check.status === 'ok' && check.id === 'proxyEgress' && check.latencyMs !== undefined
      ? t('interfaces.diagnostics.egressOk', { ms: check.latencyMs })
      : skippedDetail || check.message
  return (
    <li className="flex items-start gap-2.5 rounded-lg border border-border/60 bg-surface-2/35 px-3 py-2.5">
      <CheckIcon status={check.status} />
      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-sm font-medium">{label}</span>
          <Badge tone={check.status === 'ok' ? 'success' : check.status === 'failed' ? 'danger' : 'neutral'}>
            {t(
              check.status === 'ok'
                ? 'interfaces.diagnostics.status.ok'
                : check.status === 'failed'
                  ? 'interfaces.diagnostics.status.failed'
                  : 'interfaces.diagnostics.status.skipped',
            )}
          </Badge>
          {check.latencyMs !== undefined && check.id !== 'proxyEgress' ? (
            <span className="font-mono text-xs text-muted">{check.latencyMs} ms</span>
          ) : null}
        </div>
        {detail ? <p className="wrap-anywhere mt-1 text-xs leading-5 text-muted">{detail}</p> : null}
      </div>
    </li>
  )
}

type Props = {
  native: boolean
  diagnostics: InterfaceDiagnostics | null
  busy: boolean
  onDiagnose: () => void
}

export function InterfaceDiagnosticsPanel({ native, diagnostics, busy, onDiagnose }: Props) {
  const { locale, t } = useI18n()
  const meta = diagnostics ? OVERALL_META[diagnostics.overall] : null

  return (
    <Panel className="mt-4 p-4 sm:p-5">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
        <div className="flex items-start gap-3">
          <ShieldCheck className="mt-0.5 h-5 w-5 shrink-0 text-accent" aria-hidden="true" />
          <div>
            <h3 className="text-sm font-semibold">{t(native ? 'canvas.health' : 'interfaces.diagnostics.title')}</h3>
            <p className="mt-1 max-w-2xl text-xs leading-5 text-muted">
              {t(native ? 'canvas.scope' : 'interfaces.diagnostics.description')}
            </p>
          </div>
        </div>
        <Button
          variant="secondary"
          size="sm"
          onClick={onDiagnose}
          disabled={busy}
          aria-busy={busy}
        >
          {busy ? (
            <LoaderCircle className="h-3.5 w-3.5 animate-spin" aria-hidden="true" />
          ) : (
            <ShieldCheck className="h-3.5 w-3.5" aria-hidden="true" />
          )}
          {t(busy ? 'interfaces.action.diagnosing' : 'interfaces.action.diagnose')}
        </Button>
      </div>

      {diagnostics && meta ? (
        <div className="mt-4 space-y-3">
          <div className="flex flex-wrap items-center gap-2">
            <Badge tone={meta.tone}>{t(meta.label)}</Badge>
            <span className="text-xs text-muted">
              {t('interfaces.diagnostics.checkedAt', {
                time: formatDateTime(diagnostics.checkedAt, locale),
              })}
            </span>
          </div>
          <p className="text-sm leading-6 text-foreground/90">{t(native && diagnostics.overall === 'healthy' ? 'canvas.ingressHint' : meta.hint)}</p>
          <ul className="grid gap-2 lg:grid-cols-2">
            {diagnostics.checks.map((check) => (
              <CheckRow key={check.id} check={check} />
            ))}
          </ul>
        </div>
      ) : busy ? (
        <p className="mt-4 text-sm text-muted">{t(native ? 'canvas.checking' : 'interfaces.diagnostics.running')}</p>
      ) : (
        <p className="mt-4 text-sm text-muted">{t(native ? 'canvas.unverified' : 'interfaces.diagnostics.unverified')}</p>
      )}
    </Panel>
  )
}
