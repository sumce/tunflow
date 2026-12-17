import { Check, Info, Route, Workflow } from 'lucide-react'
import type { MessageKey } from '../i18n'
import { useI18n } from '../i18n/useI18n'
import { SchematicFlow } from '../components/topology/SchematicFlow'
import { Badge } from '../components/ui/Badge'
import { IconTile } from '../components/ui/IconTile'
import { PageHeader } from '../components/ui/PageHeader'
import { Panel } from '../components/ui/Panel'

const PLAN_KEYS: readonly MessageKey[] = [
  'topology.plan.1',
  'topology.plan.2',
  'topology.plan.3',
]

export function TopologyPage() {
  const { t } = useI18n()

  return (
    <div className="animate-fade-in space-y-8">
      <PageHeader
        eyebrow={t('topology.eyebrow')}
        title={t('nav.topology')}
        description={t('topology.description')}
        actions={
          <Badge tone="indigo">
            <Workflow className="h-3.5 w-3.5" aria-hidden="true" />
            {t('topology.canvas.badge')}
          </Badge>
        }
      />

      <Panel role="note" className="border-indigo/25 bg-indigo-soft p-5 sm:p-6">
        <div className="flex items-start gap-3.5">
          <IconTile icon={Info} tone="indigo" size="md" />
          <div className="space-y-1.5">
            <h2 className="text-sm font-semibold tracking-tight text-foreground">
              {t('topology.notice.title')}
            </h2>
            <p className="max-w-3xl text-sm leading-6 text-muted">{t('topology.notice.body')}</p>
          </div>
        </div>
      </Panel>

      <Panel className="overflow-hidden">
        <div className="flex flex-col gap-2 border-b border-border/70 px-5 py-4 sm:flex-row sm:items-center sm:justify-between sm:px-6">
          <div className="space-y-1">
            <div className="flex flex-wrap items-center gap-2">
              <h2 className="text-base font-semibold tracking-tight text-foreground">
                {t('topology.canvas.title')}
              </h2>
              <Badge tone="indigo">{t('topology.canvas.badge')}</Badge>
            </div>
            <p className="text-sm text-muted">{t('topology.canvas.description')}</p>
          </div>
        </div>

        <div className="tf-flow h-[600px] w-full sm:h-[480px]">
          <SchematicFlow />
        </div>

        <div className="flex items-start gap-2 border-t border-border/70 px-5 py-3 text-[11px] leading-5 text-faint sm:px-6">
          <Info className="mt-0.5 h-3.5 w-3.5 shrink-0" aria-hidden="true" />
          {t('topology.canvas.hint')}
        </div>
      </Panel>

      <Panel className="p-5 sm:p-6">
        <div className="flex flex-col gap-4 sm:flex-row sm:items-start">
          <IconTile icon={Route} tone="accent" size="lg" />
          <div className="min-w-0 flex-1 space-y-4">
            <div className="space-y-1">
              <h2 className="text-base font-semibold tracking-tight text-foreground">
                {t('topology.plan.title')}
              </h2>
              <p className="text-sm text-muted">{t('topology.plan.description')}</p>
            </div>
            <ul className="grid gap-3 sm:grid-cols-2">
              {PLAN_KEYS.map((key) => (
                <li key={key} className="flex items-start gap-3">
                  <span
                    className="mt-0.5 flex h-5 w-5 shrink-0 items-center justify-center rounded-full bg-accent-soft text-accent-strong"
                    aria-hidden="true"
                  >
                    <Check className="h-3 w-3" />
                  </span>
                  <span className="text-sm leading-6 text-foreground/90">{t(key)}</span>
                </li>
              ))}
            </ul>
          </div>
        </div>
      </Panel>
    </div>
  )
}
