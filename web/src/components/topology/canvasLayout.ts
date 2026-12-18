import type { Point, Policy } from '../../lib/policy'

// One visible object per route target. Members and chain hops can also be
// independent targets, but membership alone must never draw another card.
export function visibleTargets(
  policy: Policy,
  used: string[],
  nodes: string[],
  positions: Record<string, Point>,
) {
  const chains = policy.chains ?? []
  const groups = policy.groups ?? []
  const internal = new Set([...groups.flatMap((g) => g.members), ...chains.flatMap((c) => c.hops)])
  return [
    ...new Set([
      ...used,
      ...chains.map((c) => c.id),
      ...groups.map((g) => g.id),
      ...Object.keys(positions).filter((id) => id === 'action:direct' || id === 'action:reject'),
      ...nodes,
    ]),
  ].filter((id) => !!id && (!internal.has(id) || used.includes(id)))
}

// The card is a single React Flow node. Only the handle identifies the
// editable rule. Never recover a rule from its priority or from a pixel offset.
export function portSource(node: string, handle?: string | null) {
  return node === 'interface' ? (handle ?? '') : node
}

export const rowHeight = 76
export const firstPort = 1 + 80 + 44 + rowHeight / 2
export const targetX = 524
export const targetHeight = 62
export const hopHeight = 72
export const chainHeight = (count: number, folded: boolean) =>
  62 + (folded ? 46 : Math.max(count, 1) * hopHeight)

// Fit the targets to their source rows, leaving room for expanded chains.
// A shared target is only placed once, at its first referencing row.
// Extra, as yet unattached cards use separate lanes after the connected ones.
export function arrangeTargets(
  rows: string[],
  items: { id: string; height: number }[],
  stacked: boolean,
) {
  const positions: Record<string, Point> = {}
  const anchors = new Map<string, number>()
  rows.forEach((id, index) => {
    if (id && !anchors.has(id)) anchors.set(id, firstPort + index * rowHeight)
  })
  if (stacked) {
    // The lowest port feeds the nearest card. Keeping the other paths
    // outside it avoids crossing wires in a single-column phone layout.
    let y = firstPort + (rows.length - 0.5) * rowHeight + 26
    const linked = items.filter((item) => anchors.has(item.id)).reverse()
    for (const item of [...linked, ...items.filter((item) => !anchors.has(item.id))]) {
      positions[item.id] = { x: 0, y }
      y += item.height + 16
    }
    return positions
  }
  let end = -Infinity
  let spare = 0
  for (const { id, height } of items) {
    const anchor = anchors.get(id)
    const lane = anchor === undefined ? Math.floor(spare++ / 8) : 0
    if (lane && spare % 8 === 1) end = -Infinity
    const preferred =
      anchor === undefined
        ? lane
          ? 0
          : firstPort + rows.length * rowHeight - height / 2
        : anchor - targetHeight / 2
    const y = Math.max(preferred, end + 14)
    positions[id] = { x: targetX + lane * 400, y }
    end = y + height
  }
  return positions
}
