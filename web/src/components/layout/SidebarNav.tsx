import { NavLink } from 'react-router-dom'
import { useI18n } from '../../i18n/useI18n'
import { cn } from '../../lib/cn'
import { NAV_GROUPS, NAV_ITEMS } from '../../lib/navigation'

type SidebarNavProps = {
  /** Called after a navigation link is activated, e.g. to close the mobile drawer. */
  onNavigate?: () => void
}

export function SidebarNav({ onNavigate }: SidebarNavProps) {
  const { t } = useI18n()

  return (
    <nav aria-label={t('nav.ariaLabel')} className="flex flex-col gap-6">
      {NAV_GROUPS.map((group) => {
        const items = NAV_ITEMS.filter((item) => item.group === group.id)
        if (items.length === 0) return null

        return (
          <div key={group.id} className="space-y-1.5">
            <p className="px-3 text-[10px] font-semibold uppercase tracking-[0.18em] text-faint">
              {t(group.labelKey)}
            </p>
            <ul className="space-y-1">
              {items.map((item) => {
                const Icon = item.icon
                return (
                  <li key={item.path}>
                    <NavLink
                      to={item.path} title={t(item.labelKey)} aria-label={t(item.labelKey)}
                      end={item.path === '/'}
                      onClick={onNavigate}
                      className={({ isActive }) =>
                        cn(
                          'group focus-ring relative flex items-center gap-3 rounded-xl px-3 py-2 text-sm font-medium transition-colors',
                          isActive
                            ? 'bg-accent-soft text-accent-strong'
                            : 'text-muted hover:bg-surface-2/70 hover:text-foreground',
                        )
                      }
                    >
                      {({ isActive }) => (
                        <>
                          <span
                            aria-hidden="true"
                            className={cn(
                              'absolute left-0 top-1/2 h-5 w-0.5 -translate-y-1/2 rounded-full bg-accent transition-opacity',
                              isActive ? 'opacity-100' : 'opacity-0',
                            )}
                          />
                          <Icon
                            className={cn(
                              'h-[18px] w-[18px] shrink-0 transition-colors',
                              isActive ? 'text-accent' : 'text-faint group-hover:text-foreground',
                            )}
                            aria-hidden="true"
                          />
                          <span className="truncate">{t(item.labelKey)}</span>
                        </>
                      )}
                    </NavLink>
                  </li>
                )
              })}
            </ul>
          </div>
        )
      })}
    </nav>
  )
}
