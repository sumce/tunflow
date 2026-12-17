import { Link } from 'react-router-dom'
import { useI18n } from '../../i18n/useI18n'
import { WEBUI_VERSION } from '../../lib/app-meta'
import { BrandMark } from './BrandMark'
import { SidebarNav } from './SidebarNav'

/** Desktop sidebar; the mobile equivalent is the Radix Dialog drawer in MobileNav. */
export function Sidebar() {
  const { t } = useI18n()

  return (
    <aside className="fixed inset-y-0 left-0 z-40 hidden w-64 flex-col border-r border-border/70 bg-surface/70 backdrop-blur-xl lg:flex">
      <div className="flex h-16 shrink-0 items-center border-b border-border/70 px-5">
        <Link
          to="/"
          aria-label={t('app.name')}
          className="focus-ring flex items-center gap-3 rounded-xl"
        >
          <BrandMark />
          <span className="flex min-w-0 flex-col">
            <span className="text-[15px] font-semibold leading-none tracking-tight text-foreground">
              {t('app.name')}
            </span>
            <span className="mt-1.5 truncate text-[11px] leading-none text-faint">
              {t('app.tagline')}
            </span>
          </span>
        </Link>
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto px-3 py-5">
        <SidebarNav />
      </div>

      <div className="shrink-0 border-t border-border/70 p-4">
        <div className="rounded-xl border border-border/70 bg-surface-2/40 p-3">
          <div className="flex items-center justify-between gap-2">
            <span className="text-xs font-medium text-foreground">
              {t('sidebar.footer.title')}
            </span>
            <span className="font-mono text-[10px] text-faint">
              {t('sidebar.footer.version', { version: WEBUI_VERSION })}
            </span>
          </div>
          <p className="mt-1.5 text-[11px] leading-5 text-faint">
            {t('sidebar.footer.description')}
          </p>
        </div>
      </div>
    </aside>
  )
}
