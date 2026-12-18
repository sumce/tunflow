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
