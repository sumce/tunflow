import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  record,
  rewind,
  rewrite,
  copyRules,
  pathThrough,
  moveRule,
  references,
} from '../src/components/topology/editing.ts'

const snapshot = {
  draft: {
    defaultNodeId: 'C',
    rules: [
      { id: 'one', nodeId: 'C', cidr: '192.0.2.10' },
      { id: 'two', nodeId: 'C', cidr: '192.0.2.20' },
    ],
    groups: [{ id: 'group:a', name: 'A', members: ['B', 'C'], selected: 'C' }],
    chains: [{ id: 'chain:b', name: 'B', hops: ['A', 'C'] }],
  },
  layout: { positions: { C: { x: 0, y: 0 } }, nodes: ['C'] },
}
test('rule operations preserve shared references', () => {
  const next = rewrite(snapshot, ['one'])
  assert.deepEqual(next.draft.rules, [snapshot.draft.rules[1]])
  assert.equal(next.draft.defaultNodeId, 'C')
  assert.deepEqual(next.layout, snapshot.layout)
  assert.equal(moveRule(snapshot.draft, 'two', -1).rules[0].id, 'two')
  const [copy] = copyRules(next.draft.rules, ['two'])
  assert.notEqual(copy.id, 'two')
  assert.equal(copy.nodeId, 'C')
})
test('remove a proxy atomically, retain missing hops and restore draft only', () => {
  assert.equal(references(snapshot.draft, ['C'], 'default').length, 5)
  const next = rewrite(snapshot, ['C'])
  assert.deepEqual(next.draft.groups[0].members, ['B'])
  assert.equal(next.draft.chains[0].hops[1], '')
  assert.equal(next.draft.defaultNodeId, '')
  const h = record({ past: [], future: [] }, snapshot)
  const restored = rewind(h, next)
  assert.deepEqual(restored.snapshot.draft, snapshot.draft)
  assert.deepEqual(rewind(restored.history, snapshot, true).snapshot.draft, next.draft)
  assert.equal(record(restored.history, next).future.length, 0)
})
test('waypoints stay orthogonal and aligned endpoints are horizontal', () => {
  const a = { x: 1, y: 2 },
    b = { x: 6, y: 2 }
  assert.equal(pathThrough(a, b, []), 'M 1,2 H 6')
  assert.match(pathThrough(a, b, [{ x: 3, y: 4 }]), /H 3 V 4/)
})

import { capture, instantiate } from '../src/components/topology/subgraphs.ts'
test('template instances copy group and chain definitions but retain node references', () => {
  const p = { ...snapshot.draft, chains: [{ id: 'chain:o', hops: ['group:a', 'X'] }] }
  const f = { id: 'frame:x', items: ['chain:o'], input: 'chain:o', output: 'chain:o', name: 'Lab' }
  const t = capture(f, p)
  const a = instantiate(t, p),
    b = instantiate(t, a.draft)
  const [, first, second] = b.draft.chains
  assert.notEqual(first.id, second.id)
  assert.notEqual(first.hops[0], second.hops[0])
  assert.equal(first.hops[1], second.hops[1])
  b.draft.groups[1].members.pop()
  assert.deepEqual(b.draft.groups[2].members, ['B', 'C'])
  assert.equal(b.frame.input, second.id)
})

import { autoPath } from '../src/components/topology/editing.ts'
test('cross-column wires avoid intervening cards without writing draft bends', () => {
  const a = { x: 0, y: 50 },
    b = { x: 480, y: 50 }
  const obstacles = [{ id: 'other', x: 110, y: 0, width: 240, height: 108 }]
  const detour = autoPath(a, b, 'one', 'two', obstacles)
  assert.ok(detour.center.y < 0 || detour.center.y > 108)
  assert.equal(autoPath(a, b, 'one', 'other', obstacles).path, 'M 0,50 H 480')
  assert.equal(autoPath(a, b, 'one', 'two', []).path, 'M 0,50 H 480')
})
