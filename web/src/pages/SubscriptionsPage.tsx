import { Rss } from 'lucide-react'
import type { MessageKey } from '../i18n'
import { PlannedModulePage } from '../components/pages/PlannedModulePage'

const CAPABILITIES: readonly MessageKey[] = [
  'subscriptions.cap.1',
  'subscriptions.cap.2',
  'subscriptions.cap.3',
  'subscriptions.cap.4',
]

export function SubscriptionsPage() {
  return (
    <PlannedModulePage
      titleKey="nav.subscriptions"
      descriptionKey="subscriptions.description"
      icon={Rss}
      capabilityKeys={CAPABILITIES}
    />
  )
}
