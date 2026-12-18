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
    groups: p.groups?.filter(retain).map((g) => ({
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

export type Obstacle = Point & { id: string; width: number; height: number }

// A long edge may skip one or more columns. Leave the ordinary straight or
// midpoint path alone unless a card covers it. Detours are derived at render
// time and never stored as manual waypoints in the user’s draft.
export function autoPath(a: Point, b: Point, source: string, target: string, obstacles: Obstacle[]) {
  // Keep cross-column elbows separate from a short hop in the same gutter.
  const offset = b.x - a.x > 360 && a.y !== b.y ? Math.sign(a.y - b.y) * 16 : 0
  const x = (a.x + b.x) / 2 + offset,
    y = (a.y + b.y) / 2
  const normal = {
    path: offset
      ? 'M ' + a.x + ',' + a.y + ' H ' + x + ' V ' + b.y + ' H ' + b.x
      : pathThrough(a, b, []),
    center: { x, y },
  }
  if (b.x - a.x < 42) return normal
  const start = a.x + 16,
    end = b.x - 16
  let blocked = false
  const spans: { top: number; bottom: number }[] = []
  for (const box of obstacles) {
    if (box.id === source || box.id === target || box.x >= b.x || box.x + box.width <= a.x) continue
    const left = box.x - 7,
      right = box.x + box.width + 7,
      top = box.y - 9,
      bottom = box.y + box.height + 9
    if (
      (left < x && top < a.y && a.y < bottom) ||
      (right > x && top < b.y && b.y < bottom) ||
      (left < x && x < right && top < Math.max(a.y, b.y) && bottom > Math.min(a.y, b.y))
    )
      blocked = true
    if (right > start && left < end) spans.push({ top, bottom })
  }
  if (!blocked) return normal
  spans.sort((u, v) => u.top - v.top)
  let low = y,
    high = y
  for (const s of spans) if (s.top < high && s.bottom > high) high = s.bottom
  for (let i = spans.length - 1; i >= 0; i--)
    if (spans[i].top < low && spans[i].bottom > low) low = spans[i].top
  const lane = y - low < high - y ? low : high
  return {
    path:
      'M ' + a.x + ',' + a.y + ' H ' + start + ' V ' + lane + ' H ' + end + ' V ' + b.y + ' H ' + b.x,
    center: { x, y: lane },
  }
}
