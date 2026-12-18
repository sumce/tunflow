import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  arrangeTargets,
  chainHeight,
  firstPort,
  portSource,
  rowHeight,
  targetHeight,
  visibleTargets,
} from '../src/components/topology/canvasLayout.ts'

const chain = { id: 'chain:one', hops: ['group:one', 'B'] }
const policy = { groups: [{ id: 'group:one', members: ['A', 'C'] }], chains: [chain] }
test('interface handles identify rules and fallback independently of display order', () => {
  for (const order of [['b', 'a'], ['a', 'b'], ['b'], []]) {
    const ports = [...order, 'default']
    assert.deepEqual(
      ports.map((id) => portSource('interface', id)),
      ports,
    )
  }
  assert.equal(portSource('interface', null), '')
  assert.equal(portSource(chain.id, 'out'), chain.id)
})
test('chain internals and group members do not create standalone targets', () => {
  const nodes = ['A', 'B', 'C', 'D']
  assert.deepEqual(visibleTargets(policy, [chain.id], nodes, {}), [chain.id, 'D'])
  const shared = [chain.id, 'group:one', 'A', 'B']
  assert.deepEqual(visibleTargets(policy, shared, nodes, {}), [...shared, 'D'])
})
test('unconnected rows still occupy a port and direct connections line up with card headers', () => {
  const items = [
    { id: 'node', height: targetHeight },
    { id: chain.id, height: chainHeight(2, false) },
  ]
  const p = arrangeTargets(['', 'node', 'node', chain.id], items, false)
  assert.equal(p.node.y + targetHeight / 2, firstPort + rowHeight)
  assert.equal(p[chain.id].y + targetHeight / 2, firstPort + 3 * rowHeight)
  assert.equal(p.node.x, p[chain.id].x)
})
test('expanded and collapsed chains fit without overlapping subsequent targets', () => {
  for (const folded of [false, true]) {
    const height = chainHeight(8, folded)
    const items = [
      { id: chain.id, height },
      { id: 'B', height: targetHeight },
    ]
    const p = arrangeTargets([chain.id, 'B'], items, false)
    assert.ok(p[chain.id].y + height < p.B.y)
    const phone = arrangeTargets([chain.id, 'B'], items, true)
    assert.ok(phone.B.y > firstPort + rowHeight)
    assert.ok(phone.B.y + targetHeight < phone[chain.id].y)
  }
})
