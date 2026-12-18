import type { Layout, Point, Policy, Rule } from '../../lib/policy'

export type Snapshot = { draft: Policy; layout: Layout }
export type History = { past: Snapshot[]; future: Snapshot[] }
export function record(h: History, before: Snapshot): History {
  return { past: [...h.past.slice(-79), { draft: before.draft, layout: before.layout }], future: [] }
}
export function rewind(h: History, current: Snapshot, redo = false) {
  const from = redo ? 'future' : 'past'
  const to = redo ? 'past' : 'future'
  const next = h[from].at(-1)
  if (!next) return
  const history = {
    ...h,
    [from]: h[from].slice(0, -1),
    [to]: [...h[to], { draft: current.draft, layout: current.layout }],
  }
  return {
    history,
    snapshot: { ...next, layout: { ...next.layout, viewport: current.layout.viewport } },
  }
}
export function uid(prefix: string) {
  return prefix + crypto.getRandomValues(new Uint32Array(2)).join('_')
}
export function moveRule(p: Policy, id: string, step: number) {
  const rules = p.rules.slice()
  const index = rules.findIndex((r) => r.id === id)
  if (index < 0 || index + step < 0 || index + step >= rules.length) return p
  rules.splice(index + step, 0, ...rules.splice(index, 1))
  return { ...p, rules }
}
export function references(p: Policy, ids: string[], fallback: string) {
  const uses = (id: string) => ids.includes(id)
  return [
    ...p.rules.filter((r) => uses(r.nodeId)).map((r) => r.cidr || r.value || r.id),
    ...(uses(p.defaultNodeId) ? [fallback] : []),
    ...(p.groups ?? []).filter((g) => g.members.some(uses)).map((g) => g.name),
    ...(p.chains ?? []).filter((c) => c.hops.some(uses)).map((c) => c.name),
  ]
}
// Only references on this canvas change. A missing hop is left as a gap
// so removing a proxy can never silently shorten an active path.
export function rewrite({ draft: p, layout: l }: Snapshot, ids: string[], replacement = ''): Snapshot {
  const keep = (id: string) => !ids.includes(id)
  const map = (id: string) => (keep(id) ? id : replacement)
  const retain = (item: { id: string }) => !!replacement || keep(item.id)
  const draft = {
    ...p,
    defaultNodeId: map(p.defaultNodeId),
    rules: p.rules.filter(retain).map((r) => ({ ...r, nodeId: map(r.nodeId) })),
    groups: p.groups
      ?.filter(retain)
      .map((g) => ({
        ...g,
        members: [...new Set(g.members.map(map).filter(Boolean))],
        selected: g.selected ? map(g.selected) : undefined,
      })),
    chains: p.chains?.filter(retain).map((c) => ({ ...c, hops: c.hops.map(map) })),
  }
  const positions = Object.fromEntries(Object.entries(l.positions).filter(([id]) => keep(id)))
  if (replacement && l.positions[ids[0]] && !positions[replacement])
    positions[replacement] = l.positions[ids[0]]
  return { draft, layout: { ...l, positions, nodes: [...new Set(l.nodes.map(map).filter(Boolean))] } }
}
export function copyRules(rules: Rule[], ids: string[]) {
  return rules.filter((r) => ids.includes(r.id)).map((r) => ({ ...r, id: uid('r_') }))
}
export function pathThrough(a: Point, b: Point, points: Point[]) {
  let path = 'M ' + a.x + ',' + a.y
  let last = a
  for (const p of points) {
    path += ' H ' + p.x + ' V ' + p.y
    last = p
  }
  if (last.y === b.y && last.x <= b.x) return path + ' H ' + b.x
  if (last.x + 32 > b.x) {
    const y = last.y === b.y ? b.y - 80 : (last.y + b.y) / 2
    return path + ' H ' + (last.x + 16) + ' V ' + y + ' H ' + (b.x - 16) + ' V ' + b.y + ' H ' + b.x
  }
  return path + ' H ' + (last.x + b.x) / 2 + ' V ' + b.y + ' H ' + b.x
}
