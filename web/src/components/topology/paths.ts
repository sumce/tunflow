import type { Translate } from '../../i18n/useI18n'
import type { ProxyNode } from '../../lib/nodes'
import type { Policy } from '../../lib/policy'
export function pathNames(policy: Policy, library: ProxyNode[], t: Translate) {
  const names = new Map(
    [...library, ...(policy.groups ?? []), ...(policy.chains ?? [])].map((x) => [x.id, x.name]),
  )
  names.set('action:direct', t('canvas.direct'))
  names.set('action:reject', t('canvas.reject'))
  names.set('action:original', t('canvas.original'))
  return (id: string) => (id ? names.get(id) || t('canvas.missing_node') : t('canvas.disconnected'))
}
export const origin = (n: ProxyNode, t: Translate) =>
  n.type.toUpperCase() +
  ' · ' +
  (n.sources.map((s) => s.subscriptionName || t('canvas.manual')).join(' · ') ||
    t(n.detached ? 'canvas.detached' : 'canvas.manual'))
