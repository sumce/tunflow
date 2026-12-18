import { useState } from 'react'
import { Outlet, useLocation } from 'react-router-dom'
import { useDocumentMeta } from '../../hooks/useDocumentMeta'
import { useI18n } from '../../i18n/useI18n'
import { MobileNav } from './MobileNav'
import { Sidebar } from './Sidebar'
import { Topbar } from './Topbar'

export function AppShell() {
  const { t } = useI18n()
  const [navOpen, setNavOpen] = useState(false)
  const [compact, setCompact] = useState(() => localStorage.getItem('tunflow.nav') === 'compact')
  const canvas = useLocation().pathname === '/topology'
  useDocumentMeta()

  return (
    <div className={compact ? 'tf-shell compact' : 'tf-shell'}>
      <a
        href="#main-content"
        className="sr-only focus:not-sr-only focus:fixed focus:left-4 focus:top-4 focus:z-[60] focus:bg-surface"
      >
        {t('common.skipToContent')}
      </a>
      <Sidebar
        compact={compact}
        toggle={() => {
          localStorage.setItem('tunflow.nav', compact ? 'expanded' : 'compact')
          setCompact(!compact)
        }}
      />
      <MobileNav open={navOpen} onOpenChange={setNavOpen} />
      <div className="tf-workspace">
        <div className="lg:hidden">
          <Topbar onOpenNav={() => setNavOpen(true)} />
        </div>
        <main id="main-content" tabIndex={-1} className={canvas ? 'tf-editor' : 'tf-page'}>
          <Outlet />
        </main>
      </div>
    </div>
  )
}
