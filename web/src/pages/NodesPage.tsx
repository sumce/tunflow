import { Waypoints } from 'lucide-react'
import type { MessageKey } from '../i18n'
import { PlannedModulePage } from '../components/pages/PlannedModulePage'

const CAPABILITIES: readonly MessageKey[] = [
  'nodes.cap.1',
  'nodes.cap.2',
  'nodes.cap.3',
  'nodes.cap.4',
]

export function NodesPage() {
  return (
    <PlannedModulePage
      titleKey="nav.nodes"
      descriptionKey="nodes.description"
      icon={Waypoints}
      capabilityKeys={CAPABILITIES}
    />
  )
}
