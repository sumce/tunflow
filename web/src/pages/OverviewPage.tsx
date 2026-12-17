import {
  Activity,
  ArrowUpRight,
  BookOpen,
  Info,
  Network,
  Rss,
  Settings,
  Waypoints,
  Workflow,
  type LucideIcon,
} from 'lucide-react'
import { Link } from 'react-router-dom'
import { ControllerHealthCard } from '../components/health/ControllerHealthCard'
import { Badge, type BadgeTone } from '../components/ui/Badge'
import { IconTile, type IconTone } from '../components/ui/IconTile'
import { PageHeader } from '../components/ui/PageHeader'
import { Panel } from '../components/ui/Panel'
import type { MessageKey } from '../i18n'
import { useI18n } from '../i18n/useI18n'
import { cn } from '../lib/cn'

type ModuleStatus = 'ready' | 'preview' | 'planned'

type ModuleCardConfig = {
  href: string
  icon: LucideIcon
  titleKey: MessageKey
  descriptionKey: MessageKey
  status: ModuleStatus
  tone: IconTone
}

const MODULE_STATUS_META: Record<ModuleStatus, { labelKey: MessageKey; tone: BadgeTone }> = {
  ready: { labelKey: 'module.status.ready', tone: 'success' },
  preview: { labelKey: 'module.status.preview', tone: 'indigo' },
  planned: { labelKey: 'module.status.planned', tone: 'neutral' },
}

const MODULES: readonly ModuleCardConfig[] = [
  {
    href: '/interfaces',
    icon: Network,
    titleKey: 'module.interfaces.title',
    descriptionKey: 'module.interfaces.description',
    status: 'planned',
    tone: 'accent',
  },
  {
    href: '/subscriptions',
    icon: Rss,
    titleKey: 'module.subscriptions.title',
    descriptionKey: 'module.subscriptions.description',
    status: 'planned',
    tone: 'accent',
  },
  {
    href: '/nodes',
    icon: Waypoints,
    titleKey: 'module.nodes.title',
    descriptionKey: 'module.nodes.description',
    status: 'planned',
    tone: 'accent',
  },
  {
    href: '/topology',
    icon: Workflow,
    titleKey: 'module.topology.title',
    descriptionKey: 'module.topology.description',
    status: 'preview',
    tone: 'indigo',
  },
  {
    href: '/diagnostics',
    icon: Activity,
    titleKey: 'module.diagnostics.title',
    descriptionKey: 'module.diagnostics.description',
    status: 'planned',
    tone: 'accent',
  },
  {
    href: '/settings',
    icon: Settings,
    titleKey: 'module.settings.title',
    descriptionKey: 'module.settings.description',
    status: 'ready',
    tone: 'indigo',
  },
]

type StageConfig = {
  titleKey: MessageKey
  descriptionKey: MessageKey
  current?: boolean
}

const STAGES: readonly StageConfig[] = [
  {
    titleKey: 'overview.stage.1.title',
    descriptionKey: 'overview.stage.1.description',
    current: true,
  },
  { titleKey: 'overview.stage.2.title', descriptionKey: 'overview.stage.2.description' },
  { titleKey: 'overview.stage.3.title', descriptionKey: 'overview.stage.3.description' },
  { titleKey: 'overview.stage.4.title', descriptionKey: 'overview.stage.4.description' },
]

export function OverviewPage() {
  const { t } = useI18n()

  return (
    <div className="animate-fade-in space-y-8">
      <PageHeader
        eyebrow={t('overview.eyebrow')}
        title={t('overview.title')}
        description={t('overview.description')}
      />

      <ControllerHealthCard />

      <section aria-labelledby="overview-modules-heading" className="space-y-4">
        <div className="flex flex-col gap-1">
          <h2
            id="overview-modules-heading"
            className="text-base font-semibold tracking-tight text-foreground sm:text-lg"
          >
            {t('overview.modules.title')}
          </h2>
          <p className="text-sm text-muted">{t('overview.modules.description')}</p>
        </div>

        <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
          {MODULES.map((module) => {
            const statusMeta = MODULE_STATUS_META[module.status]
            return (
              <Link
                key={module.href}
                to={module.href}
                aria-label={t('overview.modules.openAria', { module: t(module.titleKey) })}
                className="group focus-ring flex flex-col gap-4 rounded-2xl border border-border bg-surface/85 p-5 shadow-sm backdrop-blur-sm transition-all duration-200 hover:-translate-y-0.5 hover:border-border-strong hover:bg-surface hover:shadow-lg"
              >
                <div className="flex items-start justify-between gap-3">
                  <IconTile icon={module.icon} tone={module.tone} />
                  <Badge tone={statusMeta.tone}>{t(statusMeta.labelKey)}</Badge>
                </div>

                <div className="space-y-1.5">
                  <h3 className="text-sm font-semibold tracking-tight text-foreground">
                    {t(module.titleKey)}
                  </h3>
                  <p className="text-sm leading-6 text-muted">{t(module.descriptionKey)}</p>
                </div>

                <div className="mt-auto flex items-center gap-1.5 text-xs font-medium text-faint transition-colors group-hover:text-accent-strong">
                  <span>{t('overview.modules.open')}</span>
                  <ArrowUpRight
                    className="h-3.5 w-3.5 transition-transform duration-200 group-hover:-translate-y-0.5 group-hover:translate-x-0.5"
                    aria-hidden="true"
                  />
                </div>
              </Link>
            )
          })}
        </div>

        <p className="flex items-start gap-1.5 text-[11px] leading-5 text-faint">
          <Info className="mt-0.5 h-3.5 w-3.5 shrink-0" aria-hidden="true" />
          {t('overview.statusLegend')}
        </p>
      </section>

      <section aria-labelledby="overview-stages-heading">
        <Panel className="p-5 sm:p-6">
          <div className="flex flex-col gap-1">
            <h2
              id="overview-stages-heading"
              className="text-base font-semibold tracking-tight text-foreground sm:text-lg"
            >
              {t('overview.stage.title')}
            </h2>
            <p className="text-sm text-muted">{t('overview.stage.description')}</p>
          </div>

          <ol className="mt-5">
            {STAGES.map((stage, index) => {
              const isLast = index === STAGES.length - 1
              return (
                <li key={stage.titleKey} className={cn('relative flex gap-4', !isLast && 'pb-6')}>
                  {!isLast ? (
                    <span
                      aria-hidden="true"
                      className="absolute left-[11px] top-7 h-[calc(100%-1.75rem)] w-px bg-border"
                    />
                  ) : null}
                  <span
                    className={cn(
                      'relative z-10 mt-0.5 flex h-6 w-6 shrink-0 items-center justify-center rounded-full border text-[10px] font-semibold',
                      stage.current
                        ? 'border-accent/50 bg-accent-soft text-accent-strong'
                        : 'border-border bg-surface-2 text-faint',
                    )}
                    aria-hidden="true"
                  >
                    {index + 1}
                  </span>
                  <div className="min-w-0 flex-1 space-y-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <h3 className="text-sm font-medium tracking-tight text-foreground">
                        {t(stage.titleKey)}
                      </h3>
                      <Badge tone={stage.current ? 'accent' : 'neutral'}>
                        {t(stage.current ? 'overview.stage.current' : 'overview.stage.planned')}
                      </Badge>
                    </div>
                    <p className="max-w-3xl text-sm leading-6 text-muted">
                      {t(stage.descriptionKey)}
                    </p>
                  </div>
                </li>
              )
            })}
          </ol>

          <p className="mt-5 flex items-start gap-2 border-t border-border/70 pt-4 text-[11px] leading-5 text-faint">
            <BookOpen className="mt-0.5 h-3.5 w-3.5 shrink-0" aria-hidden="true" />
            {t('overview.docsNote')}
          </p>
        </Panel>
      </section>
    </div>
  )
}
