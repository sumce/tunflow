import { Network } from 'lucide-react'
import type { MessageKey } from '../i18n'
import { PlannedModulePage } from '../components/pages/PlannedModulePage'

const CAPABILITIES: readonly MessageKey[] = [
  'interfaces.cap.1',
  'interfaces.cap.2',
  'interfaces.cap.3',
  'interfaces.cap.4',
]

export function InterfacesPage() {
  return (
    <PlannedModulePage
      titleKey="nav.interfaces"
      descriptionKey="interfaces.description"
      icon={Network}
      capabilityKeys={CAPABILITIES}
    />
  )
}
