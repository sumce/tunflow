import {
  CircleCheck,
  FileText,
  Globe,
  Info,
  Languages,
  Monitor,
  Moon,
  Palette,
  Sun,
  type LucideIcon,
} from 'lucide-react'
import { OperationsPanel } from '../components/OperationsPanel'
import type { ReactNode } from 'react'
import { Badge } from '../components/ui/Badge'
import { IconTile } from '../components/ui/IconTile'
import { PageHeader } from '../components/ui/PageHeader'
import { Panel } from '../components/ui/Panel'
import { useResolvedTheme } from '../hooks/useTheme'
import type { Locale, MessageKey } from '../i18n'
import { useI18n } from '../i18n/useI18n'
import { ARCHITECTURE_DOC_PATH, WEBUI_VERSION } from '../lib/app-meta'
import { HEALTH_ENDPOINT } from '../lib/api'
import { cn } from '../lib/cn'
import { CONTROLLER_STATUS_META } from '../lib/health-status'
import { PREFERENCES_STORAGE_KEY } from '../lib/preferences'
import type { ThemePreference } from '../lib/theme'
import { useHealthStore } from '../store/health'
import { usePreferencesStore } from '../store/preferences'

type OptionConfig<T extends string> = {
  value: T
  icon: LucideIcon
  labelKey: MessageKey
  descriptionKey: MessageKey
}

const THEME_OPTIONS: readonly OptionConfig<ThemePreference>[] = [
  {
    value: 'light',
    icon: Sun,
    labelKey: 'settings.theme.light.title',
    descriptionKey: 'settings.theme.light.description',
  },
  {
    value: 'dark',
    icon: Moon,
    labelKey: 'settings.theme.dark.title',
    descriptionKey: 'settings.theme.dark.description',
  },
  {
    value: 'system',
    icon: Monitor,
    labelKey: 'settings.theme.system.title',
    descriptionKey: 'settings.theme.system.description',
  },
]

const LANGUAGE_OPTIONS: readonly OptionConfig<Locale>[] = [
  {
    value: 'zh-CN',
    icon: Languages,
    labelKey: 'settings.language.zh.title',
    descriptionKey: 'settings.language.zh.description',
  },
  {
    value: 'en-US',
    icon: Globe,
    labelKey: 'settings.language.en.title',
    descriptionKey: 'settings.language.en.description',
  },
]

function OptionCard<T extends string>({
  option,
  name,
  selected,
  onSelect,
}: {
  option: OptionConfig<T>
  name: string
  selected: boolean
  onSelect: (value: T) => void
}) {
  const { t } = useI18n()
  const Icon = option.icon

  return (
    <label
      className={cn(
        'group relative flex cursor-pointer flex-col gap-2 rounded-xl border p-3 transition-colors has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-accent/60 has-[:focus-visible]:ring-offset-2 has-[:focus-visible]:ring-offset-background',
        selected
          ? 'border-accent/50 bg-accent-soft'
          : 'border-border bg-surface-2/40 hover:border-border-strong hover:bg-surface-2/70',
      )}
    >
      <input
        type="radio"
        name={name}
        value={option.value}
        checked={selected}
        onChange={() => onSelect(option.value)}
        className="sr-only"
      />
      <span className="flex items-center justify-between">
        <span
          className={cn(
            'flex h-8 w-8 items-center justify-center rounded-lg transition-colors',
            selected
              ? 'bg-accent text-accent-contrast'
              : 'bg-surface-2 text-muted group-hover:text-foreground',
          )}
        >
          <Icon className="h-4 w-4" aria-hidden="true" />
        </span>
        {selected ? (
          <CircleCheck className="h-4 w-4 text-accent" aria-hidden="true" />
        ) : null}
      </span>
      <span className="text-sm font-medium text-foreground">{t(option.labelKey)}</span>
      <span className="text-xs leading-5 text-muted">{t(option.descriptionKey)}</span>
    </label>
  )
}

function AboutRow({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="grid gap-1 py-3 sm:grid-cols-[200px_1fr] sm:gap-4">
      <dt className="text-xs font-medium leading-6 text-faint">{label}</dt>
      <dd className="min-w-0 break-words text-sm leading-6 text-foreground">{children}</dd>
    </div>
  )
}

export function SettingsPage() {
  const { t } = useI18n()
  const theme = usePreferencesStore((state) => state.theme)
  const locale = usePreferencesStore((state) => state.locale)
  const setTheme = usePreferencesStore((state) => state.setTheme)
  const setLocale = usePreferencesStore((state) => state.setLocale)
  const resolvedTheme = useResolvedTheme()
  const controllerStatus = useHealthStore((state) => state.status)
  const controllerData = useHealthStore((state) => state.data)

  const resolvedThemeLabel = t(resolvedTheme === 'dark' ? 'theme.dark' : 'theme.light')
  const statusMeta = CONTROLLER_STATUS_META[controllerStatus]
  const controllerVersion = controllerData?.version ?? t('settings.about.controllerVersionUnknown')

  return (
    <div className="animate-fade-in space-y-8">
      <PageHeader
        eyebrow={t('settings.eyebrow')}
        title={t('nav.settings')}
        description={t('settings.description')}
      />

      <OperationsPanel />
      <div className="grid gap-6 lg:grid-cols-2">
        <Panel className="p-5 sm:p-6">
          <div className="flex items-start gap-3">
            <IconTile icon={Palette} tone="accent" size="md" />
            <div className="space-y-1">
              <h2 className="text-base font-semibold tracking-tight text-foreground">
                {t('settings.appearance.title')}
              </h2>
              <p className="text-sm leading-6 text-muted">{t('settings.appearance.description')}</p>
            </div>
          </div>

          <fieldset className="mt-5">
            <legend className="sr-only">{t('settings.appearance.theme')}</legend>
            <div className="grid gap-2.5 sm:grid-cols-3">
              {THEME_OPTIONS.map((option) => (
                <OptionCard
                  key={option.value}
                  option={option}
                  name="tunflow-theme"
                  selected={theme === option.value}
                  onSelect={setTheme}
                />
              ))}
            </div>
          </fieldset>

          <div className="mt-4 flex flex-col gap-1.5 text-[11px] leading-5 text-faint">
            <p>{t('settings.appearance.resolved', { theme: resolvedThemeLabel })}</p>
            {theme === 'system' ? (
              <p className="flex items-start gap-1.5">
                <Monitor className="mt-0.5 h-3.5 w-3.5 shrink-0" aria-hidden="true" />
                {t('settings.appearance.systemNow', { theme: resolvedThemeLabel })}
              </p>
            ) : null}
          </div>
        </Panel>

        <Panel className="p-5 sm:p-6">
          <div className="flex items-start gap-3">
            <IconTile icon={Languages} tone="indigo" size="md" />
            <div className="space-y-1">
              <h2 className="text-base font-semibold tracking-tight text-foreground">
                {t('settings.language.title')}
              </h2>
              <p className="text-sm leading-6 text-muted">{t('settings.language.description')}</p>
            </div>
          </div>

          <fieldset className="mt-5">
            <legend className="sr-only">{t('settings.language.label')}</legend>
            <div className="grid gap-2.5 sm:grid-cols-2">
              {LANGUAGE_OPTIONS.map((option) => (
                <OptionCard
                  key={option.value}
                  option={option}
                  name="tunflow-locale"
                  selected={locale === option.value}
                  onSelect={setLocale}
                />
              ))}
            </div>
          </fieldset>

          <p className="mt-4 flex flex-wrap items-center gap-x-1.5 gap-y-1 rounded-lg border border-border/70 bg-surface-2/40 px-3 py-2 text-[11px] leading-5 text-faint">
            <Info className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
            <span>{t('settings.preferences.saved')}</span>
            <code className="break-all font-mono text-foreground/80">{PREFERENCES_STORAGE_KEY}</code>
          </p>
        </Panel>
      </div>

      <Panel className="p-5 sm:p-6">
        <div className="flex items-start gap-3">
          <IconTile icon={FileText} tone="accent" size="md" />
          <div className="space-y-1">
            <h2 className="text-base font-semibold tracking-tight text-foreground">
              {t('settings.about.title')}
            </h2>
            <p className="text-sm leading-6 text-muted">{t('settings.about.description')}</p>
          </div>
        </div>

        <dl className="mt-5 divide-y divide-border/70 border-t border-border/70">
          <AboutRow label={t('settings.about.project')}>
            {t('settings.about.projectValue')}
          </AboutRow>
          <AboutRow label={t('settings.about.webuiVersion')}>
            <span className="font-mono">v{WEBUI_VERSION}</span>
          </AboutRow>
          <AboutRow label={t('settings.about.controllerVersion')}>
            <span className={cn(controllerData ? 'font-mono' : 'text-muted')}>
              {controllerVersion}
            </span>
          </AboutRow>
          <AboutRow label={t('settings.about.controllerStatus')}>
            <Badge tone={statusMeta.tone}>
              <span className={cn('h-1.5 w-1.5 rounded-full', statusMeta.dotClass)} aria-hidden="true" />
              {t(statusMeta.labelKey)}
            </Badge>
          </AboutRow>
          <AboutRow label={t('settings.about.healthEndpoint')}>
            <code className="font-mono text-xs">{HEALTH_ENDPOINT}</code>
          </AboutRow>
          <AboutRow label={t('settings.about.baseline')}>
            {t('settings.about.baselineValue')}
          </AboutRow>
          <AboutRow label={t('settings.about.stack')}>
            {t('settings.about.stackValue')}
          </AboutRow>
          <AboutRow label={t('settings.about.architectureDoc')}>
            <code className="font-mono text-xs">{ARCHITECTURE_DOC_PATH}</code>
          </AboutRow>
        </dl>

        <p className="mt-5 flex items-start gap-2 rounded-xl border border-border/70 bg-surface-2/40 px-3.5 py-3 text-xs leading-5 text-muted">
          <Info className="mt-0.5 h-3.5 w-3.5 shrink-0" aria-hidden="true" />
          {t('settings.about.embeddedNote')}
        </p>
      </Panel>
    </div>
  )
}
