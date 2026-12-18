import type { Frame, Policy, Template } from '../../lib/policy'
import { uid } from './editing.ts'

// Pull in transitively used definitions. External node identities stay stable.
export function capture(frame: Frame, p: Policy): Template {
  const ids = new Set(frame.items)
  const rules = p.rules.filter((r) => ids.has(r.id))
  for (const r of rules) ids.add(r.nodeId)
  const chains = p.chains?.filter((c) => ids.has(c.id))
  for (const c of chains ?? []) for (const h of c.hops) ids.add(h)
  const groups = p.groups?.filter((g) => ids.has(g.id))
  const sets = p.sets?.filter((s) => rules.some((r) => r.value === s.id))
  return { frame, policy: { name: frame.name, defaultNodeId: '', rules, chains, groups, sets } }
}
export function instantiate(t: Template, p: Policy) {
  const ids = new Map<string, string>()
  const clone = (id: string, prefix: string) => {
    const next = uid(prefix)
    ids.set(id, next)
    return next
  }
  const ref = (id: string) => ids.get(id) ?? id
  const sets =
    t.policy.sets?.map((s) => ({ ...s, id: clone(s.id, 'set:'), entries: s.entries.slice() })) ?? []
  const groups =
    t.policy.groups?.map((g) => ({ ...g, id: clone(g.id, 'group:'), members: g.members.slice() })) ?? []
  const chains =
    t.policy.chains?.map((c) => ({ ...c, id: clone(c.id, 'chain:'), hops: c.hops.map(ref) })) ?? []
  const rules = t.policy.rules.map((r) => ({
    ...r,
    id: clone(r.id, 'r_'),
    nodeId: ref(r.nodeId),
    value: r.value ? ref(r.value) : r.value,
  }))
  const frame = {
    ...t.frame,
    id: uid('frame:'),
    items: t.frame.items.map(ref),
    input: ref(t.frame.input),
    output: ref(t.frame.output),
  }
  return {
    frame,
    draft: {
      ...p,
      groups: [...(p.groups ?? []), ...groups],
      chains: [...(p.chains ?? []), ...chains],
      rules: [...p.rules, ...rules],
      sets: [...(p.sets ?? []), ...sets],
    },
  }
}
