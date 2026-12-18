import {
  CircleCheck,
  FileText,
  Globe,
  Info,
  Languages,
  Monitor,
  Moon,
  Palette,
  RefreshCw,
  ShieldCheck,
  Sun,
  type LucideIcon,
} from 'lucide-react'
import { OperationsPanel } from '../components/OperationsPanel'
import { useEffect, useState, type ReactNode } from 'react'
import { Badge } from '../components/ui/Badge'
import { Button } from '../components/ui/Button'
import { IconTile } from '../components/ui/IconTile'
import { PageHeader } from '../components/ui/PageHeader'
import { Panel } from '../components/ui/Panel'
import { useResolvedTheme } from '../hooks/useTheme'
import type { Locale, MessageKey } from '../i18n'
import { useI18n } from '../i18n/useI18n'
import { ARCHITECTURE_DOC_PATH, WEBUI_VERSION } from '../lib/app-meta'
import { HEALTH_ENDPOINT } from '../lib/api'
import { cn } from '../lib/cn'
import { formatDateTime } from '../lib/format'
import { CONTROLLER_STATUS_META } from '../lib/health-status'
import { fetchSystemInfo, fetchSystemStatus, type SystemInfo, type SystemStatus } from '../lib/monitor'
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

function SystemFacts({
  info,
  status,
  loading,
  failed,
  onRefresh,
  t,
  locale,
}: {
  info: SystemInfo | null
  status: SystemStatus | null
  loading: boolean
  failed: boolean
  onRefresh: () => void
  t: ReturnType<typeof useI18n>['t']
  locale: string
}) {
  const unavailable = t('settings.system.unavailable')
  const netifd = status?.netifd
  const netifdTone = netifd?.loaded ? 'success' : netifd?.compatibilityMode ? 'warning' : 'neutral'
  const netifdLabel = netifd?.loaded
    ? t('settings.system.netifdLoaded')
    : netifd?.compatibilityMode
      ? t('settings.system.netifdCompatibility')
      : t('settings.system.netifdUnavailable')
  const netifdNote = netifd?.loaded
    ? t('settings.system.netifdNoteLoaded')
    : netifd?.compatibilityMode
      ? t('settings.system.netifdNoteCompatibility')
      : t('settings.system.netifdNoteUnavailable')
  const controllerVersion = info?.version ?? unavailable
  const revision = info?.packageRevision ? info.packageRevision : unavailable
  const webui = info?.webUIVersion || `v${WEBUI_VERSION}`
  const commit = info?.commit || unavailable
  const buildTime = info?.buildTime ? formatDateTime(info.buildTime, locale) : unavailable
  const arch = info?.arch ?? unavailable
  const os = status?.host.osName || unavailable
  const kernel = status?.host.kernelVersion || unavailable
  return (
    <Panel className="p-5 sm:p-6">
      <div className="flex flex-col gap-4 sm:flex-row sm:items-start sm:justify-between">
        <div className="flex items-start gap-3">
          <IconTile icon={ShieldCheck} tone="success" size="md" />
          <div className="space-y-1">
            <h2 className="text-base font-semibold tracking-tight text-foreground">{t('settings.system.title')}</h2>
            <p className="max-w-2xl text-sm leading-6 text-muted">{t('settings.system.description')}</p>
          </div>
        </div>
        <Button variant="secondary" size="sm" onClick={onRefresh} disabled={loading}>
          <RefreshCw className={cn('h-3.5 w-3.5', loading && 'animate-spin')} aria-hidden="true" />
          {t('settings.system.refresh')}
        </Button>
      </div>
      {failed ? (
        <p role="status" className="mt-4 rounded-lg border border-warning/30 bg-warning-soft px-3 py-2 text-xs leading-5 text-warning">
          {t('settings.system.partialError')}
        </p>
      ) : null}
      <div className="mt-5 rounded-xl border border-accent/25 bg-accent-soft/55 px-4 py-3">
        <p className="text-[11px] font-medium uppercase tracking-wide text-muted">{t('settings.system.buildVersion')}</p>
        <p className="mt-1 font-mono text-xl font-semibold tracking-tight text-foreground sm:text-2xl">v{controllerVersion}</p>
        <p className="mt-1 text-xs text-muted">{t('settings.system.buildVersionHint')}</p>
      </div>
      <dl className="mt-5 grid gap-x-8 divide-y divide-border/60 border-t border-border/60 sm:grid-cols-2 sm:divide-y-0">
        <div className="divide-y divide-border/60">
          <AboutRow label={t('settings.system.packageRevision')}><span className="font-mono">{revision}</span></AboutRow>
          <AboutRow label={t('settings.system.controllerVersion')}><span className="font-mono">{controllerVersion}</span></AboutRow>
          <AboutRow label={t('settings.system.webuiVersion')}><span className="font-mono">{webui.startsWith('v') ? webui : `v${webui}`}</span></AboutRow>
          <AboutRow label={t('settings.system.commit')}><span className="break-all font-mono text-xs">{commit}</span></AboutRow>
          <AboutRow label={t('settings.system.buildTime')}><span className="font-mono text-xs">{buildTime}</span></AboutRow>
          <AboutRow label={t('settings.system.architecture')}><span className="font-mono">{arch}</span></AboutRow>
        </div>
        <div className="divide-y divide-border/60">
          <AboutRow label={t('settings.system.openwrt')}><span>{os}</span>{kernel !== unavailable ? <span className="block font-mono text-[11px] text-muted">{kernel}</span> : null}</AboutRow>
          <AboutRow label={t('settings.system.mihomo')}>
            <span className="inline-flex flex-wrap items-center gap-2">
              <Badge tone={status?.mihomo.available && status.mihomo.running ? 'success' : 'neutral'}>{status?.mihomo.available ? (status.mihomo.running ? t('settings.system.running') : t('settings.system.notRunning')) : unavailable}</Badge>
              <span className="font-mono text-xs">{status?.mihomo.version ? `v${status.mihomo.version}` : ''}</span>
            </span>
          </AboutRow>
          <AboutRow label={t('settings.system.netifd')}><Badge tone={netifdTone}>{netifdLabel}</Badge><span className="mt-2 block text-xs leading-5 text-muted">{netifdNote}</span></AboutRow>
          <AboutRow label={t('settings.system.hostUptime')}><span className="font-mono">{status?.host.uptimeSeconds !== undefined ? `${status.host.uptimeSeconds}s` : unavailable}</span></AboutRow>
          <AboutRow label={t('settings.system.controllerUptime')}><span className="font-mono">{status ? `${status.controller.uptimeSeconds}s` : unavailable}</span></AboutRow>
          <AboutRow label={t('settings.system.goVersion')}><span className="font-mono text-xs">{info?.goVersion ?? unavailable}</span></AboutRow>
        </div>
      </dl>
    </Panel>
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
  const [systemInfo, setSystemInfo] = useState<SystemInfo | null>(null)
  const [systemStatus, setSystemStatus] = useState<SystemStatus | null>(null)
  const [metaLoading, setMetaLoading] = useState(true)
  const [metaFailed, setMetaFailed] = useState(false)
  const [metaNonce, setMetaNonce] = useState(0)

  useEffect(() => {
    let disposed = false
    const controller = new AbortController()
    Promise.allSettled([fetchSystemInfo(controller.signal), fetchSystemStatus(controller.signal)])
      .then(([infoResult, statusResult]) => {
        if (disposed) return
        let failed = false
        if (infoResult.status === 'fulfilled') setSystemInfo(infoResult.value)
        else if (infoResult.reason?.kind !== 'aborted') failed = true
        if (statusResult.status === 'fulfilled') setSystemStatus(statusResult.value)
        else if (statusResult.reason?.kind !== 'aborted') failed = true
        setMetaFailed(failed)
      })
      .finally(() => {
        if (!disposed) setMetaLoading(false)
      })
    return () => {
      disposed = true
      controller.abort()
    }
  }, [metaNonce])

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

      <SystemFacts info={systemInfo} status={systemStatus} loading={metaLoading} failed={metaFailed} onRefresh={() => { setMetaLoading(true); setMetaNonce((value) => value + 1) }} t={t} locale={locale} />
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

      <OperationsPanel />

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

        <div className="mt-5 grid gap-3 rounded-xl border border-border/70 bg-surface-2/35 p-4 sm:grid-cols-2">
          <div>
            <p className="text-[11px] font-medium uppercase tracking-wide text-faint">{t('settings.about.project')}</p>
            <p className="mt-1 text-sm leading-6 text-foreground">{t('settings.about.projectValue')}</p>
          </div>
          <div>
            <p className="text-[11px] font-medium uppercase tracking-wide text-faint">{t('settings.system.buildVersion')}</p>
            <p className="mt-1 font-mono text-sm text-foreground">v{systemInfo?.version ?? controllerData?.version ?? controllerVersion}</p>
          </div>
        </div>

        <details className="group mt-4 rounded-xl border border-border/70 bg-surface-2/25">
          <summary className="flex cursor-pointer list-none items-center justify-between gap-2 rounded-xl px-4 py-3 text-sm font-medium text-foreground focus-ring">
            <span>{t('settings.developer.toggle')}</span>
            <span className="text-xs text-muted transition-transform group-open:rotate-90" aria-hidden="true">›</span>
          </summary>
          <dl className="divide-y divide-border/70 border-t border-border/70 px-4 pb-1">
            <AboutRow label={t('settings.about.controllerVersion')}>
              <span className={cn(controllerData ? 'font-mono' : 'text-muted')}>{controllerVersion}</span>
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
            <AboutRow label={t('settings.about.baseline')}>{t('settings.about.baselineValue')}</AboutRow>
            <AboutRow label={t('settings.about.stack')}>{t('settings.about.stackValue')}</AboutRow>
            <AboutRow label={t('settings.about.architectureDoc')}>
              <code className="font-mono text-xs">{ARCHITECTURE_DOC_PATH}</code>
            </AboutRow>
          </dl>
        </details>

        <p className="mt-5 flex items-start gap-2 rounded-xl border border-border/70 bg-surface-2/40 px-3.5 py-3 text-xs leading-5 text-muted">
          <Info className="mt-0.5 h-3.5 w-3.5 shrink-0" aria-hidden="true" />
          {t('settings.about.embeddedNote')}
        </p>
      </Panel>
    </div>
  )
}
