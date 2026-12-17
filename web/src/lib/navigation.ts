import {
  Activity,
  Cpu,
  LayoutDashboard,
  Network,
  Rss,
  Settings,
  Waypoints,
  Workflow,
  type LucideIcon,
} from 'lucide-react'
import type { MessageKey } from '../i18n'

export type NavGroupId = 'workspace' | 'network' | 'operations'

export type NavItem = {
  path: string
  labelKey: MessageKey
  icon: LucideIcon
  group: NavGroupId
}

export type NavGroup = {
  id: NavGroupId
  labelKey: MessageKey
}

export const NAV_GROUPS: readonly NavGroup[] = [
  { id: 'workspace', labelKey: 'nav.group.workspace' },
  { id: 'network', labelKey: 'nav.group.network' },
  { id: 'operations', labelKey: 'nav.group.operations' },
]

export const NAV_ITEMS: readonly NavItem[] = [
  { path: '/', labelKey: 'nav.overview', icon: LayoutDashboard, group: 'workspace' },
  { path: '/interfaces', labelKey: 'nav.interfaces', icon: Network, group: 'network' },
  { path: '/subscriptions', labelKey: 'nav.subscriptions', icon: Rss, group: 'network' },
  { path: '/nodes', labelKey: 'nav.nodes', icon: Waypoints, group: 'network' },
  { path: '/topology', labelKey: 'nav.topology', icon: Workflow, group: 'network' },
  { path: '/diagnostics', labelKey: 'nav.diagnostics', icon: Activity, group: 'operations' },
  { path: '/cores', labelKey: 'nav.cores', icon: Cpu, group: 'operations' },
  { path: '/settings', labelKey: 'nav.settings', icon: Settings, group: 'operations' },
]

/** Finds the navigation entry for a pathname, including nested paths. */
export function findNavItem(pathname: string): NavItem | undefined {
  return NAV_ITEMS.find((item) =>
    item.path === '/' ? pathname === '/' : pathname === item.path || pathname.startsWith(`${item.path}/`),
  )
}
