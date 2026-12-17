import * as DropdownMenu from '@radix-ui/react-dropdown-menu'
import { Check, Monitor, Moon, Sun, type LucideIcon } from 'lucide-react'
import type { MessageKey } from '../../i18n'
import { useI18n } from '../../i18n/useI18n'
import { cn } from '../../lib/cn'
import type { ThemePreference } from '../../lib/theme'
import { usePreferencesStore } from '../../store/preferences'
import { buttonStyles } from '../ui/buttonStyles'

const THEME_ICONS: Record<ThemePreference, LucideIcon> = {
  light: Sun,
  dark: Moon,
  system: Monitor,
}

const THEME_OPTIONS: readonly { value: ThemePreference; icon: LucideIcon; labelKey: MessageKey }[] = [
  { value: 'light', icon: Sun, labelKey: 'settings.theme.light.title' },
  { value: 'dark', icon: Moon, labelKey: 'settings.theme.dark.title' },
  { value: 'system', icon: Monitor, labelKey: 'settings.theme.system.title' },
]

export function ThemeMenu() {
  const { t } = useI18n()
  const theme = usePreferencesStore((state) => state.theme)
  const setTheme = usePreferencesStore((state) => state.setTheme)
  const CurrentIcon = THEME_ICONS[theme]

  return (
    <DropdownMenu.Root>
      <DropdownMenu.Trigger asChild>
        <button
          type="button"
          aria-label={t('topbar.themeMenu')}
          title={t('topbar.themeMenu')}
          className={buttonStyles({ variant: 'ghost', size: 'icon' })}
        >
          <CurrentIcon className="h-[18px] w-[18px]" aria-hidden="true" />
        </button>
      </DropdownMenu.Trigger>
      <DropdownMenu.Portal>
        <DropdownMenu.Content
          align="end"
          sideOffset={8}
          className="z-50 min-w-48 rounded-xl border border-border bg-surface p-1.5 shadow-2xl shadow-black/20 data-[state=open]:animate-fade-in"
        >
          <DropdownMenu.Label className="px-2.5 pb-1 pt-1.5 text-[11px] font-semibold uppercase tracking-[0.14em] text-faint">
            {t('topbar.theme')}
          </DropdownMenu.Label>
          {THEME_OPTIONS.map((option) => {
            const Icon = option.icon
            const isActive = theme === option.value
            return (
              <DropdownMenu.Item
                key={option.value}
                onSelect={() => setTheme(option.value)}
                className={cn(
                  'flex cursor-pointer select-none items-center gap-2.5 rounded-lg px-2.5 py-2 text-sm outline-none transition-colors data-[highlighted]:bg-surface-2',
                  isActive ? 'text-accent-strong' : 'text-foreground',
                )}
              >
                <Icon className="h-4 w-4" aria-hidden="true" />
                <span className="flex-1">{t(option.labelKey)}</span>
                {isActive ? <Check className="h-4 w-4 text-accent" aria-hidden="true" /> : null}
              </DropdownMenu.Item>
            )
          })}
        </DropdownMenu.Content>
      </DropdownMenu.Portal>
    </DropdownMenu.Root>
  )
}
