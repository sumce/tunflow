import { Menu } from 'lucide-react'
import { useLocation } from 'react-router-dom'
import { useI18n } from '../../i18n/useI18n'
import { findNavItem } from '../../lib/navigation'
import { ControllerStatusBadge } from '../health/ControllerStatusBadge'
import { buttonStyles } from '../ui/buttonStyles'
import { LanguageMenu } from './LanguageMenu'
import { ThemeMenu } from './ThemeMenu'

type TopbarProps = {
  onOpenNav: () => void
}

export function Topbar({ onOpenNav }: TopbarProps) {
  const { t } = useI18n()
  const { pathname } = useLocation()
  const navItem = findNavItem(pathname)
  const title = t(navItem ? navItem.labelKey : 'notFound.title')

  return (
    <header className="sticky top-0 z-30 border-b border-border/70 bg-background/80 backdrop-blur-xl">
      <div className="flex h-16 items-center gap-2 px-4 sm:gap-3 sm:px-6 lg:px-8">
        <button
          id="nav-menu-button"
          type="button"
          onClick={onOpenNav}
          aria-label={t('nav.menuLabel')}
          title={t('nav.menuLabel')}
          className={buttonStyles({ variant: 'ghost', size: 'icon', className: 'lg:hidden' })}
        >
          <Menu className="h-[18px] w-[18px]" aria-hidden="true" />
        </button>

        <div className="min-w-0 flex-1">
          <p className="truncate text-sm font-semibold tracking-tight text-foreground">{title}</p>
          <p className="hidden truncate text-[11px] leading-4 text-faint sm:block">
            {t('topbar.subtitle')}
          </p>
        </div>

        <div className="flex shrink-0 items-center gap-1 sm:gap-2">
          <ControllerStatusBadge />
          <ThemeMenu />
          <LanguageMenu />
        </div>
      </div>
    </header>
  )
}
