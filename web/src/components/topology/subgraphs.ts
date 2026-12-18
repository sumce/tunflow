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
    t.policy.groups?.map((g) => ({
      ...g,
      id: clone(g.id, 'group:'),
      members: g.members.slice(),
    })) ?? []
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

// An older template may reference a node no longer in this library. Resolve
// the whole template before inserting any part of it, including pinned ports.
export function missingBindings(t: Template, available: ReadonlyMap<string, unknown>) {
  const locations = new Map<string, Set<string>>()
  const record = (id: string, loc: string) => {
    if (!id || id.includes(':') || available.has(id)) return
    if (!locations.has(id)) locations.set(id, new Set())
    locations.get(id)?.add(loc)
  }
  const rules = new Set(t.policy.rules.map((r) => r.id))
  for (const g of t.policy.groups ?? [])
    g.members.forEach((id, i) => record(id, g.name + ' · ' + (i + 1)))
  for (const c of t.policy.chains ?? [])
    c.hops.forEach((id, i) => record(id, c.name + ' · ' + (i + 1)))
  t.policy.rules.forEach((r, i) =>
    record(r.nodeId, '#' + (i + 1) + ' · ' + (r.cidr || r.value || r.direction)),
  )
  for (const id of t.frame.items) {
    if (!rules.has(id) && !locations.has(id)) record(id, t.frame.name)
  }
  return locations
}

export function repairBindings(t: Template, replacements: ReadonlyMap<string, string>): Template {
  const ref = (id: string) => replacements.get(id) ?? id
  const p = t.policy
  return {
    frame: {
      ...t.frame,
      items: [...new Set(t.frame.items.map(ref))],
      input: ref(t.frame.input),
      output: ref(t.frame.output),
    },
    policy: {
      ...p,
      rules: p.rules.map((r) => ({ ...r, nodeId: ref(r.nodeId) })),
      groups: p.groups?.map((g) => ({
        ...g,
        members: g.members.map(ref),
        selected: g.selected ? ref(g.selected) : undefined,
      })),
      chains: p.chains?.map((c) => ({ ...c, hops: c.hops.map(ref) })),
    },
  }
}

export function bindingConflict(t: Template, library: ReadonlyMap<string, { type: string }>) {
  const members = new Map(t.policy.groups?.map((g) => [g.id, g.members]))
  for (const ids of members.values())
    if (new Set(ids).size !== ids.length)
      return { code: 'canvas.duplicate_member' as const, hop: 0 }
  for (const c of t.policy.chains ?? []) {
    const seen = new Set<string>()
    for (const [index, hop] of c.hops.entries()) {
      if (!hop) continue
      for (const id of members.get(hop) ?? [hop]) {
        if (seen.has(id)) return { code: 'canvas.cycle' as const, hop: 0 }
        if (index && ['tuic', 'hysteria2'].includes(library.get(id)?.type ?? ''))
          return { code: 'canvas.incompatible_hop' as const, hop: index + 1 }
        seen.add(id)
      }
    }
  }
}
