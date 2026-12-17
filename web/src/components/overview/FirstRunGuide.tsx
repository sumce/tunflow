import { Check, LoaderCircle, RefreshCw } from 'lucide-react'
import { useCallback, useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import type { MessageKey } from '../../i18n'
import { useI18n } from '../../i18n/useI18n'
import { Badge, type BadgeTone } from '../ui/Badge'
import { Button } from '../ui/Button'
import { Panel } from '../ui/Panel'
import { buttonStyles } from '../ui/buttonStyles'
import { cn } from '../../lib/cn'
import { fetchCoreRuntime, fetchInterfaces, type CoreRuntimeStatus, type VirtualInterface } from '../../lib/interfaces'
import { fetchNodes, type ProxyNode } from '../../lib/nodes'
import { fetchSubscriptions, type Subscription } from '../../lib/subscriptions'

type OnboardingData = {
  runtime: CoreRuntimeStatus
  subscriptions: Subscription[]
  nodes: ProxyNode[]
  interfaces: VirtualInterface[]
}

type StepState = {
  titleKey: MessageKey
  descriptionKey: MessageKey
  detail: string
  done: boolean
  actionHref: string
  actionKey: MessageKey
}

function errorKind(error: unknown): string {
  return typeof error === 'object' && error !== null && 'kind' in error
    ? String((error as { kind: unknown }).kind)
    : 'network'
}

function errorText(error: unknown, t: (key: MessageKey) => string): string {
  switch (errorKind(error)) {
    case 'network':
      return t('interfaces.errorKind.network')
    case 'timeout':
      return t('interfaces.errorKind.timeout')
    case 'invalid_response':
      return t('interfaces.errorKind.invalid_response')
    case 'invalid_json':
      return t('interfaces.errorKind.invalid_response')
    case 'http':
      return t('interfaces.errorKind.http')
    default:
      return t('interfaces.errorKind.internal_error')
  }
}

function StepBadge({ status }: { status: 'done' | 'current' | 'upcoming' }) {
  const { t } = useI18n()
  const meta: Record<typeof status, { label: MessageKey; tone: BadgeTone }> = {
    done: { label: 'overview.onboarding.step.done', tone: 'success' },
    current: { label: 'overview.onboarding.step.current', tone: 'accent' },
    upcoming: { label: 'overview.onboarding.step.upcoming', tone: 'neutral' },
  }
  return <Badge tone={meta[status].tone}>{t(meta[status].label)}</Badge>
}

export function FirstRunGuide() {
  const { t } = useI18n()
  const [data, setData] = useState<OnboardingData | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [refreshing, setRefreshing] = useState(false)

  const load = useCallback(async () => {
    try {
      const [runtime, subscriptions, nodes, interfaces] = await Promise.all([
        fetchCoreRuntime(),
        fetchSubscriptions(),
        fetchNodes(),
        fetchInterfaces(),
      ])
      setData({ runtime, subscriptions, nodes, interfaces })
      setError(null)
    } catch (err) {
      setError(errorText(err, t))
    } finally {
      setRefreshing(false)
    }
  }, [t])

  useEffect(() => {
    let cancelled = false
    const initialLoad = async () => {
      try {
        const [runtime, subscriptions, nodes, interfaces] = await Promise.all([
          fetchCoreRuntime(),
          fetchSubscriptions(),
          fetchNodes(),
          fetchInterfaces(),
        ])
        if (cancelled) return
        setData({ runtime, subscriptions, nodes, interfaces })
        setError(null)
      } catch (err) {
        if (!cancelled) setError(errorText(err, t))
      } finally {
        if (!cancelled) setLoading(false)
      }
    }
    void initialLoad()
    return () => {
      cancelled = true
    }
  }, [t])

  const currentInterface = data?.interfaces[0]
  const runningInterface = data?.interfaces.find((item) => item.state === 'running')
  const hasNodeSource =
    (data?.nodes.some((node) => node.sources.some((source) => source.kind === 'subscription')) ?? false) ||
    (data?.nodes.some((node) => node.manual) ?? false)
  const hasNode = (data?.nodes.length ?? 0) > 0
  const hasInterface = (data?.interfaces.length ?? 0) > 0
  const hasRunning = Boolean(runningInterface)

  const steps: StepState[] = data
    ? [
        {
          titleKey: 'overview.onboarding.step.1.title',
          descriptionKey: 'overview.onboarding.step.1.description',
          detail: data.runtime.ready
            ? t('overview.onboarding.step.1.done', { version: data.runtime.version })
            : t('overview.onboarding.step.1.todo'),
          done: data.runtime.ready,
          actionHref: '/cores',
          actionKey: 'overview.onboarding.action.cores',
        },
        {
          titleKey: 'overview.onboarding.step.2.title',
          descriptionKey: 'overview.onboarding.step.2.description',
          detail: hasNodeSource
            ? t('overview.onboarding.step.2.done', { count: data.nodes.length })
            : t('overview.onboarding.step.2.todo'),
          done: hasNodeSource,
          actionHref: '/subscriptions',
          actionKey: 'overview.onboarding.action.subscriptions',
        },
        {
          titleKey: 'overview.onboarding.step.3.title',
          descriptionKey: 'overview.onboarding.step.3.description',
          detail: hasNode
            ? t('overview.onboarding.step.3.done', { count: data.nodes.length })
            : t('overview.onboarding.step.3.todo'),
          done: hasNode,
          actionHref: '/nodes',
          actionKey: 'overview.onboarding.action.nodes',
        },
        {
          titleKey: 'overview.onboarding.step.4.title',
          descriptionKey: 'overview.onboarding.step.4.description',
          detail: hasInterface
            ? t('overview.onboarding.step.4.done', { count: data.interfaces.length })
            : t('overview.onboarding.step.4.todo'),
          done: hasInterface,
          actionHref: '/interfaces',
          actionKey: 'overview.onboarding.action.interfaces',
        },
        {
          titleKey: 'overview.onboarding.step.5.title',
          descriptionKey: 'overview.onboarding.step.5.description',
          detail: hasRunning
            ? t('overview.onboarding.step.5.done', { count: data.interfaces.filter((item) => item.state === 'running').length })
            : currentInterface?.state === 'error'
              ? t('overview.onboarding.step.5.error')
              : t('overview.onboarding.step.5.todo'),
          done: hasRunning,
          actionHref: '/interfaces',
          actionKey: 'overview.onboarding.action.interfaces',
        },
        {
          titleKey: 'overview.onboarding.step.6.title',
          descriptionKey: 'overview.onboarding.step.6.description',
          detail: hasRunning
            ? t('overview.onboarding.step.6.ready')
            : t('overview.onboarding.step.6.todo'),
          done: false,
          actionHref: '/interfaces',
          actionKey: 'overview.onboarding.action.verify',
        },
      ]
    : []

  const currentIndex = steps.findIndex((step) => !step.done)

  return (
    <Panel className="p-5 sm:p-6">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
        <div>
          <h2 className="text-base font-semibold tracking-tight">{t('overview.onboarding.title')}</h2>
          <p className="mt-1 max-w-3xl text-sm leading-6 text-muted">
            {t('overview.onboarding.description')}
          </p>
        </div>
        <Button
          variant="ghost"
          size="sm"
          onClick={() => {
            setRefreshing(true)
            void load()
          }}
          disabled={loading || refreshing}
        >
          <RefreshCw
            className={loading || refreshing ? 'h-4 w-4 animate-spin' : 'h-4 w-4'}
            aria-hidden="true"
          />
          {t('overview.onboarding.refresh')}
        </Button>
      </div>

      {error ? (
        <div
          role="alert"
          className="mt-4 rounded-lg border border-danger/30 bg-danger-soft/30 p-3 text-sm text-danger"
        >
          {t('overview.onboarding.error', { kind: error })}
        </div>
      ) : null}

      {loading && !data ? (
        <p role="status" className="mt-5 flex items-center gap-2 text-sm text-muted">
          <LoaderCircle className="h-4 w-4 animate-spin text-accent" aria-hidden="true" />
          {t('common.loading')}
        </p>
      ) : null}

      {data ? (
        <>
          <ol className="mt-5">
            {steps.map((step, index) => {
              const isLast = index === steps.length - 1
              const isCurrent = index === currentIndex
              const status = step.done ? 'done' : isCurrent ? 'current' : 'upcoming'
              return (
                <li
                  key={step.titleKey}
                  aria-current={isCurrent ? 'step' : undefined}
                  className={cn('relative flex gap-4', !isLast && 'pb-5')}
                >
                  {!isLast ? (
                    <span
                      aria-hidden="true"
                      className="absolute left-[11px] top-7 h-[calc(100%-1.75rem)] w-px bg-border"
                    />
                  ) : null}
                  <span
                    className={cn(
                      'relative z-10 mt-0.5 flex h-6 w-6 shrink-0 items-center justify-center rounded-full border text-[10px] font-semibold',
                      step.done
                        ? 'border-success/40 bg-success-soft text-success'
                        : isCurrent
                          ? 'border-accent/50 bg-accent-soft text-accent-strong'
                          : 'border-border bg-surface-2 text-faint',
                    )}
                    aria-hidden="true"
                  >
                    {step.done ? <Check className="h-3.5 w-3.5" /> : index + 1}
                  </span>
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <h3 className="text-sm font-medium tracking-tight text-foreground">
                        {t(step.titleKey)}
                      </h3>
                      <StepBadge status={status} />
                    </div>
                    <p className="mt-1 max-w-3xl text-sm leading-6 text-muted">
                      {t(step.descriptionKey)}
                    </p>
                    <p className="mt-1 text-xs leading-5 text-foreground/80">{step.detail}</p>
                    {isCurrent ? (
                      <Link
                        to={step.actionHref}
                        className={buttonStyles({ variant: 'primary', size: 'sm', className: 'mt-3' })}
                      >
                        {t(step.actionKey)}
                      </Link>
                    ) : null}
                  </div>
                </li>
              )
            })}
          </ol>
          <p className="mt-5 border-t border-border/70 pt-4 text-[11px] leading-5 text-faint">
            {t('overview.onboarding.scopeNote')}
          </p>
        </>
      ) : null}
    </Panel>
  )
}
