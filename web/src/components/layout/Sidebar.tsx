import { PanelLeftClose, PanelLeftOpen } from 'lucide-react'
import { Link } from 'react-router-dom'
import { useI18n } from '../../i18n/useI18n'
import { ControllerStatusBadge } from '../health/ControllerStatusBadge'
import { LanguageMenu } from './LanguageMenu'
import { ThemeMenu } from './ThemeMenu'
import { BrandMark } from './BrandMark'
import { SidebarNav } from './SidebarNav'

export function Sidebar({ compact, toggle }: { compact: boolean; toggle: () => void }) {
  const { t } = useI18n()
  const Icon = compact ? PanelLeftOpen : PanelLeftClose
  const label = t(compact ? 'canvas.expand' : 'canvas.collapse')
  return (
    <aside className="tf-sidebar">
      <div className="tf-brand">
        <Link to="/" aria-label={t('app.name')} className="flex items-center gap-2">
          <BrandMark />
          {!compact && <strong>TunFlow</strong>}
        </Link>
        <button className="tf-tool" title={label} aria-label={label} onClick={toggle}>
          <Icon size={18} />
        </button>
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto px-3">
        <SidebarNav />
      </div>
      <div className="tf-preferences">
        {!compact && <ControllerStatusBadge />}
        <div className="flex">
          <ThemeMenu />
          <LanguageMenu />
        </div>
      </div>
    </aside>
  )
}
