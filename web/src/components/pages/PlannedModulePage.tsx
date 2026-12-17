import { ArrowLeft, Check, Info, type LucideIcon } from 'lucide-react'
import { Link } from 'react-router-dom'
import type { MessageKey } from '../../i18n'
import { useI18n } from '../../i18n/useI18n'
import { buttonStyles } from '../ui/buttonStyles'
import { Badge } from '../ui/Badge'
import { IconTile } from '../ui/IconTile'
import { PageHeader } from '../ui/PageHeader'
import { Panel } from '../ui/Panel'

type PlannedModulePageProps = {
  titleKey: MessageKey
  descriptionKey: MessageKey
  icon: LucideIcon
  capabilityKeys: readonly MessageKey[]
}

/**
 * Honest placeholder for modules whose Controller API does not exist yet.
 * It lists planned capabilities from docs/architecture.md and deliberately
 * renders no sample interfaces, subscriptions, nodes or traffic data.
 */
export function PlannedModulePage({
  titleKey,
  descriptionKey,
  icon,
  capabilityKeys,
}: PlannedModulePageProps) {
  const { t } = useI18n()

  return (
    <div className="animate-fade-in space-y-8">
      <PageHeader
        eyebrow={t('planned.eyebrow')}
        title={t(titleKey)}
        description={t(descriptionKey)}
        actions={
          <Badge tone="neutral">
            <span className="h-1.5 w-1.5 rounded-full bg-faint" aria-hidden="true" />
            {t('planned.badge')}
          </Badge>
        }
      />

      <Panel className="p-5 sm:p-6">
        <div className="flex flex-col gap-4 sm:flex-row sm:items-start">
          <IconTile icon={icon} tone="neutral" size="lg" />
          <div className="space-y-2">
            <h2 className="text-base font-semibold tracking-tight text-foreground">
              {t('planned.banner.title')}
            </h2>
            <p className="max-w-3xl text-sm leading-6 text-muted">{t('planned.banner.body')}</p>
          </div>
        </div>
      </Panel>

      <Panel className="p-5 sm:p-6">
        <div className="flex flex-col gap-1">
          <h2 className="text-base font-semibold tracking-tight text-foreground">
            {t('planned.capabilities.title')}
          </h2>
          <p className="text-sm text-muted">{t('planned.capabilities.description')}</p>
        </div>

        <ul className="mt-5 grid gap-3 sm:grid-cols-2">
          {capabilityKeys.map((key) => (
            <li
              key={key}
              className="flex items-start gap-3 rounded-xl border border-border/70 bg-surface-2/40 p-3.5"
            >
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

        <p className="mt-5 flex items-start gap-2 text-xs leading-5 text-faint">
          <Info className="mt-0.5 h-3.5 w-3.5 shrink-0" aria-hidden="true" />
          {t('planned.footnote')}
        </p>
      </Panel>

      <div>
        <Link to="/" className={buttonStyles({ variant: 'secondary', size: 'sm' })}>
          <ArrowLeft className="h-4 w-4" aria-hidden="true" />
          {t('planned.back')}
        </Link>
      </div>
    </div>
  )
}
