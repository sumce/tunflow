import { useState } from 'react'
import { Outlet } from 'react-router-dom'
import { useDocumentMeta } from '../../hooks/useDocumentMeta'
import { useI18n } from '../../i18n/useI18n'
import { MobileNav } from './MobileNav'
import { Sidebar } from './Sidebar'
import { Topbar } from './Topbar'

/** Application frame: desktop sidebar, mobile drawer, sticky top bar and content outlet. */
export function AppShell() {
  const { t } = useI18n()
  const [navOpen, setNavOpen] = useState(false)
  useDocumentMeta()

  return (
    <div className="min-h-dvh">
      <a
        href="#main-content"
        className="sr-only focus:not-sr-only focus:fixed focus:left-4 focus:top-4 focus:z-[60] focus:rounded-lg focus:bg-surface focus:px-4 focus:py-2 focus:text-sm focus:font-medium focus:text-foreground focus:shadow-xl"
      >
        {t('common.skipToContent')}
      </a>

      <Sidebar />
      <MobileNav open={navOpen} onOpenChange={setNavOpen} />

      <div className="flex min-h-dvh flex-col lg:pl-64">
        <Topbar onOpenNav={() => setNavOpen(true)} />
        <main
          id="main-content"
          tabIndex={-1}
          className="mx-auto w-full max-w-6xl flex-1 px-4 pb-12 pt-6 outline-none sm:px-6 lg:px-8 lg:pt-8"
        >
          <Outlet />
        </main>
        <footer className="mx-auto w-full max-w-6xl px-4 pb-6 sm:px-6 lg:px-8">
          <div className="flex flex-col gap-1 border-t border-border/60 pt-4 text-[11px] leading-5 text-faint sm:flex-row sm:items-center sm:justify-between">
            <span>{t('footer.baseline')}</span>
            <span>{t('footer.note')}</span>
          </div>
        </footer>
      </div>
    </div>
  )
}
