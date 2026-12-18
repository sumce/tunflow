import assert from 'node:assert/strict'
import { test } from 'node:test'
import {
  NodeApiError,
  createNode,
  deleteNode,
  fetchNode,
  fetchNodes,
  isDeletableNode,
  isNodeDelayResult,
  isNodeList,
  isProxyNode,
  testNodeDelay,
} from '../src/lib/nodes.ts'

const subscriptionSource = {
  kind: 'subscription',
  subscriptionId: 'sub_main',
  subscriptionName: 'Main',
  originName: 'HK 01',
}

const manualSource = {
  kind: 'manual',
  subscriptionId: '',
  subscriptionName: '',
  originName: 'Manual node',
}

const node = {
  id: 'nd_hk01',
  name: 'HK 01',
  type: 'vmess',
  server: 'example.invalid',
  port: 443,
  sources: [subscriptionSource],
  manual: false,
  detached: false,
  createdAt: '2026-12-17T09:00:00Z',
  updatedAt: '2026-12-17T10:00:00Z',
}

const manualNode = {
  ...node,
  id: 'nd_manual',
  name: 'Manual node',
  type: 'socks5',
  sources: [manualSource],
  manual: true,
}

const delayResult = {
  nodeId: 'nd/one',
  delayMs: 42,
  testedAt: '2026-12-17T10:00:00Z',
}

const READ_HEADERS = { Accept: 'application/json' }
const WRITE_HEADERS = { Accept: 'application/json', 'Content-Type': 'application/json' }

test('createNode posts only the manual node input and accepts 201 or 200', async (t) => {
  const fetch = t.mock.method(globalThis, 'fetch', async () =>
    Response.json(manualNode, { status: 201 }),
  )
  const input = {
    name: '  Manual node  ',
    type: 'socks5',
    server: ' example.invalid ',
    port: 1080,
    config: { username: 'user', tls: true, 'skip-cert-verify': false },
    // Extra top-level fields must never reach the Controller.
    sources: [subscriptionSource],
    manual: false,
  }
  assert.deepEqual(await createNode(input), manualNode)

  fetch.mock.mockImplementation(async () => Response.json(manualNode, { status: 200 }))
  assert.deepEqual(await createNode(input), manualNode)

  const calls = fetch.mock.calls.map((call) => call.arguments)
  assert.equal(calls.length, 2)
  for (const [path, options] of calls) {
    assert.equal(path, '/api/v1/nodes')
    assert.equal(options.method, 'POST')
    assert.deepEqual(options.headers, WRITE_HEADERS)
    assert.equal(options.cache, 'no-store')
    assert.ok(options.signal instanceof AbortSignal)
    assert.equal(typeof options.body, 'string')
  }
  const expectedBody = {
    name: 'Manual node',
    type: 'socks5',
    server: 'example.invalid',
    port: 1080,
    config: { username: 'user', tls: true, 'skip-cert-verify': false },
  }
  assert.deepEqual(JSON.parse(calls[0][1].body), expectedBody)
  assert.deepEqual(JSON.parse(calls[1][1].body), expectedBody)
})

test('list, get, delay and delete use the exact contract', async (t) => {
  const slashNode = { ...node, id: 'nd/one' }
  const fetch = t.mock.method(globalThis, 'fetch', async (path, options) => {
    if (path === '/api/v1/nodes' && options.method === 'GET') {
      return Response.json({ nodes: [node] })
    }
    if (path === '/api/v1/nodes/nd%2Fone' && options.method === 'GET') {
      return Response.json(slashNode)
    }
    if (path === '/api/v1/nodes/nd%2Fone' && options.method === 'DELETE') {
      return new Response(null, { status: 204 })
    }
    if (path === '/api/v1/nodes/nd%2Fone/delay' && options.method === 'POST') {
      return Response.json(delayResult)
    }
    throw new Error(`unexpected request: ${options.method} ${path}`)
  })

  assert.deepEqual(await fetchNodes(), [node])
  assert.deepEqual(await fetchNode('nd/one'), slashNode)
  assert.deepEqual(await testNodeDelay('nd/one'), delayResult)
  await deleteNode('nd/one')

  const calls = fetch.mock.calls.map((call) => call.arguments)
  assert.deepEqual(
    calls.map(([path, options]) => `${options.method} ${path}`),
    [
      'GET /api/v1/nodes',
      'GET /api/v1/nodes/nd%2Fone',
      'POST /api/v1/nodes/nd%2Fone/delay',
      'DELETE /api/v1/nodes/nd%2Fone',
    ],
  )
  for (const [, options] of calls) {
    assert.equal(options.cache, 'no-store')
    assert.ok(options.signal instanceof AbortSignal)
  }

  for (const index of [0, 1]) {
    const [, options] = calls[index]
    assert.deepEqual(options.headers, READ_HEADERS)
    assert.equal('body' in options, false)
  }

  const [, delayOptions] = calls[2]
  assert.deepEqual(delayOptions.headers, WRITE_HEADERS)
  assert.equal(delayOptions.body, '{}')

  const [, deleteOptions] = calls[3]
  assert.deepEqual(deleteOptions.headers, WRITE_HEADERS)
  assert.equal('body' in deleteOptions, false)
})

test('invalid node inputs are rejected before any network request', async (t) => {
  const fetch = t.mock.method(globalThis, 'fetch', async () =>
    Response.json(manualNode, { status: 201 }),
  )
  const invalid = { kind: 'invalid_request' }
  const base = {
    name: 'Manual node',
    type: 'socks5',
    server: 'example.invalid',
    port: 1080,
    config: {},
  }
  for (const input of [
    null,
    { ...base, name: '   ' },
    { ...base, type: '' },
    { ...base, type: 'SOCKS5' },
    { ...base, type: 'socks 5' },
    { ...base, server: '   ' },
    { ...base, server: 'example invalid' },
    { ...base, port: 0 },
    { ...base, port: 65536 },
    { ...base, port: 443.5 },
    { ...base, port: '443' },
    { ...base, config: null },
    { ...base, config: [] },
    { ...base, config: { name: 'override' } },
    { ...base, config: { type: 'http' } },
    { ...base, config: { server: 'example.invalid' } },
    { ...base, config: { port: 80 } },
    { ...base, config: JSON.parse('{"__proto__": {"polluted": true}}') },
  ]) {
    await assert.rejects(createNode(input), invalid)
  }
  for (const call of [
    () => fetchNode(''),
    () => fetchNode('   '),
    () => deleteNode(''),
    () => deleteNode(null),
    () => testNodeDelay(''),
    () => testNodeDelay(42),
  ]) {
    await assert.rejects(call(), invalid)
  }
  assert.equal(fetch.mock.callCount(), 0)
})

test('validates node, source, list and delay payloads', () => {
  assert.equal(isProxyNode(node), true)
  assert.equal(isProxyNode(manualNode), true)
  assert.equal(isProxyNode({ ...node, detached: true, sources: [] }), true)
  assert.equal(isNodeList({ nodes: [node, { ...node, id: 'nd_2' }] }), true)
  for (const body of [null, {}, { nodes: null }, { nodes: [null] }, { nodes: 'x' }]) {
    assert.equal(isNodeList(body), false)
  }

  for (const patch of [
    { id: '' },
    { id: 7 },
    { name: '   ' },
    { type: '' },
    { server: '' },
    { server: 'example invalid' },
    { port: 0 },
    { port: 65536 },
    { port: '443' },
    { sources: null },
    { sources: [{ ...subscriptionSource, kind: 'other' }] },
    { sources: [{ ...subscriptionSource, subscriptionId: '' }] },
    { sources: [{ ...subscriptionSource, subscriptionName: '   ' }] },
    { manual: 'true' },
    { detached: null },
    { createdAt: 'yesterday' },
    { updatedAt: 123 },
  ]) {
    assert.equal(isProxyNode({ ...node, ...patch }), false, JSON.stringify(patch))
  }

  assert.equal(isNodeDelayResult(delayResult), true)
  for (const patch of [
    { nodeId: '' },
    { delayMs: -1 },
    { delayMs: 1.5 },
    { delayMs: '42' },
    { testedAt: 'yesterday' },
    { testedAt: null },
  ]) {
    assert.equal(isNodeDelayResult({ ...delayResult, ...patch }), false, JSON.stringify(patch))
  }

  assert.equal(isDeletableNode(manualNode), true)
  assert.equal(isDeletableNode(node), false)
  assert.equal(
    isDeletableNode({
      manual: true,
      sources: [manualSource, subscriptionSource],
    }),
    false,
  )
  assert.equal(isDeletableNode({ manual: true, sources: [] }), false)
})

test('maps Controller error codes strictly and never exposes upstream messages', async (t) => {
  const fetch = t.mock.method(globalThis, 'fetch')
  const deleteCases = [
    [400, 'invalid_request', 'invalid_request'],
    [403, 'forbidden', 'forbidden'],
    [404, 'node_not_found', 'node_not_found'],
    [409, 'node_in_use', 'node_in_use'],
    [409, 'node_managed', 'node_managed'],
    [500, 'internal_error', 'internal_error'],
    [409, 'invalid_request', 'invalid_response'],
    [404, 'node_in_use', 'invalid_response'],
    [503, 'unrecognized', 'http'],
  ]
  for (const [status, error, expected] of deleteCases) {
    fetch.mock.mockImplementation(async () =>
      Response.json({ error, message: 'private upstream detail' }, { status }),
    )
    await assert.rejects(deleteNode('nd_hk01'), (failure) => {
      assert.ok(failure instanceof NodeApiError)
      assert.equal(failure.kind, expected)
      assert.equal(failure.message, expected)
      assert.doesNotMatch(failure.message, /private upstream detail/)
      return true
    })
  }

  const delayCases = [
    [404, 'node_not_found', 'node_not_found'],
    [409, 'core_not_prepared', 'core_not_prepared'],
    [502, 'delay_failed', 'delay_failed'],
    [504, 'delay_timeout', 'delay_timeout'],
    [502, 'delay_unavailable', 'delay_unavailable'],
    [409, 'delay_failed', 'invalid_response'],
    [502, 'internal_error', 'invalid_response'],
  ]
  for (const [status, error, expected] of delayCases) {
    fetch.mock.mockImplementation(async () =>
      Response.json({ error, message: 'private upstream detail' }, { status }),
    )
    await assert.rejects(testNodeDelay('nd_hk01'), (failure) => {
      assert.ok(failure instanceof NodeApiError)
      assert.equal(failure.kind, expected)
      assert.doesNotMatch(failure.message, /private upstream detail/)
      return true
    })
  }

  for (const body of [{}, { error: 'node_not_found' }, { error: 1, message: 'x' }, null, []]) {
    fetch.mock.mockImplementation(async () => Response.json(body, { status: 404 }))
    await assert.rejects(deleteNode('nd_hk01'), { kind: 'invalid_response' })
  }
})

test('rejects mismatched or malformed success payloads', async (t) => {
  const fetch = t.mock.method(globalThis, 'fetch', async () =>
    Response.json(manualNode, { status: 201 }),
  )
  const invalid = { kind: 'invalid_response' }
  const input = {
    name: 'Manual node',
    type: 'socks5',
    server: 'example.invalid',
    port: 1080,
    config: {},
  }

  fetch.mock.mockImplementation(async () => Response.json(manualNode, { status: 202 }))
  await assert.rejects(createNode(input), invalid)

  fetch.mock.mockImplementation(async () => Response.json({ ...manualNode, id: 'nd_other' }))
  await assert.rejects(fetchNode('nd_hk01'), invalid)

  fetch.mock.mockImplementation(async () => Response.json({ ...delayResult, nodeId: 'nd_other' }))
  await assert.rejects(testNodeDelay('nd_hk01'), invalid)

  fetch.mock.mockImplementation(async () => Response.json({ ...delayResult, delayMs: -1 }))
  await assert.rejects(testNodeDelay('nd/one'), invalid)

  fetch.mock.mockImplementation(async () => new Response('<html>'))
  await assert.rejects(fetchNodes(), { kind: 'invalid_json' })

  fetch.mock.mockImplementation(async () => {
    throw new TypeError('offline')
  })
  await assert.rejects(fetchNodes(), { kind: 'network' })
})

test('times out requests with a dedicated error kind', async (t) => {
  t.mock.method(globalThis, 'setTimeout', (callback) => {
    callback()
    return 1
  })
  t.mock.method(globalThis, 'fetch', async (_path, options) => {
    assert.equal(options.signal.aborted, true)
    throw options.signal.reason
  })
  await assert.rejects(fetchNodes(), (failure) => {
    assert.ok(failure instanceof NodeApiError)
    assert.equal(failure.kind, 'timeout')
    return true
  })
})
