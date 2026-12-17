import * as DropdownMenu from '@radix-ui/react-dropdown-menu'
import { Check, Languages } from 'lucide-react'
import type { Locale, MessageKey } from '../../i18n'
import { useI18n } from '../../i18n/useI18n'
import { cn } from '../../lib/cn'
import { usePreferencesStore } from '../../store/preferences'
import { buttonStyles } from '../ui/buttonStyles'

const LANGUAGE_OPTIONS: readonly { value: Locale; labelKey: MessageKey; shortKey: MessageKey }[] = [
  { value: 'zh-CN', labelKey: 'language.zh-CN', shortKey: 'language.short.zh-CN' },
  { value: 'en-US', labelKey: 'language.en-US', shortKey: 'language.short.en-US' },
]

export function LanguageMenu() {
  const { t, locale } = useI18n()
  const setLocale = usePreferencesStore((state) => state.setLocale)
  const currentOption = LANGUAGE_OPTIONS.find((option) => option.value === locale) ?? LANGUAGE_OPTIONS[0]

  return (
    <DropdownMenu.Root>
      <DropdownMenu.Trigger asChild>
        <button
          type="button"
          aria-label={t('topbar.languageMenu')}
          title={t('topbar.languageMenu')}
          className={buttonStyles({ variant: 'ghost', size: 'sm', className: 'px-2.5' })}
        >
          <Languages className="h-4 w-4" aria-hidden="true" />
          <span className="text-xs font-semibold">{t(currentOption.shortKey)}</span>
        </button>
      </DropdownMenu.Trigger>
      <DropdownMenu.Portal>
        <DropdownMenu.Content
          align="end"
          sideOffset={8}
          className="z-50 min-w-44 rounded-xl border border-border bg-surface p-1.5 shadow-2xl shadow-black/20 data-[state=open]:animate-fade-in"
        >
          <DropdownMenu.Label className="px-2.5 pb-1 pt-1.5 text-[11px] font-semibold uppercase tracking-[0.14em] text-faint">
            {t('topbar.language')}
          </DropdownMenu.Label>
          {LANGUAGE_OPTIONS.map((option) => {
            const isActive = locale === option.value
            return (
              <DropdownMenu.Item
                key={option.value}
                onSelect={() => setLocale(option.value)}
                className={cn(
                  'flex cursor-pointer select-none items-center gap-2.5 rounded-lg px-2.5 py-2 text-sm outline-none transition-colors data-[highlighted]:bg-surface-2',
                  isActive ? 'text-accent-strong' : 'text-foreground',
                )}
              >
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
