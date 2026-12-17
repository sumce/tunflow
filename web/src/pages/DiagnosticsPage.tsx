import { Activity } from 'lucide-react'
import type { MessageKey } from '../i18n'
import { PlannedModulePage } from '../components/pages/PlannedModulePage'

const CAPABILITIES: readonly MessageKey[] = [
  'diagnostics.cap.1',
  'diagnostics.cap.2',
  'diagnostics.cap.3',
  'diagnostics.cap.4',
]

export function DiagnosticsPage() {
  return (
    <PlannedModulePage
      titleKey="nav.diagnostics"
      descriptionKey="diagnostics.description"
      icon={Activity}
      capabilityKeys={CAPABILITIES}
    />
  )
}
