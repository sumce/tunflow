import assert from 'node:assert/strict'
import { test } from 'node:test'
import {
  InterfaceApiError,
  createInterface,
  diagnoseInterface,
  fetchInterfaces,
  isCoreRuntimeStatus,
  isInterfaceDiagnostics,
  isVirtualInterface,
  restartInterface,
  updateInterface,
} from '../src/lib/interfaces.ts'

const nodeInterface = {
  id: 'iface/one',
  name: 'lan-a',
  sourceIp: '192.0.2.10',
  exitMode: 'node',
  nodeId: 'nd_hk01',
  nodeName: 'HK 01',
  socks5Host: '',
  socks5Port: 0,
  hasCredentials: false,
  state: 'stopped',
  lastError: '',
  coreVersion: '',
  device: '',
  createdAt: '2026-12-17T09:00:00Z',
  updatedAt: '2026-12-17T10:00:00Z',
}

const socksInterface = {
  ...nodeInterface,
  id: 'iface_socks',
  exitMode: 'socks5',
  nodeId: '',
  nodeName: '',
  socks5Host: 'proxy.example.invalid',
  socks5Port: 1080,
  hasCredentials: true,
}

test('interface requests send exitMode and nodeId only as requested', async (t) => {
  const fetch = t.mock.method(globalThis, 'fetch', async () =>
    Response.json(nodeInterface),
  )
  const created = await createInterface({
    name: 'lan-a',
    sourceIp: '192.0.2.10',
    exitMode: 'node',
    nodeId: 'nd_hk01',
    // Omitting SOCKS5 fields is safe in node mode.
    socks5Username: undefined,
  })
  assert.deepEqual(created, nodeInterface)

  fetch.mock.mockImplementation(async () => Response.json({ ...nodeInterface, name: 'renamed' }))
  const updated = await updateInterface('iface/one', {
    name: 'lan-a',
    sourceIp: '192.0.2.10',
    exitMode: 'socks5',
    socks5Host: 'proxy.example.invalid',
    socks5Port: 1080,
    socks5Username: '',
    socks5Password: '',
  })
  assert.equal(updated.name, 'renamed')

  const calls = fetch.mock.calls.map((call) => call.arguments)
  assert.equal(calls[0][0], '/api/v1/interfaces')
  assert.equal(calls[0][1].method, 'POST')
  assert.equal(calls[0][1].cache, 'no-store')
  assert.ok(calls[0][1].signal instanceof AbortSignal)
  assert.equal(calls[0][1].headers.get('Content-Type'), 'application/json')
  assert.deepEqual(JSON.parse(calls[0][1].body), {
    name: 'lan-a',
    sourceIp: '192.0.2.10',
    exitMode: 'node',
    nodeId: 'nd_hk01',
  })

  assert.equal(calls[1][0], '/api/v1/interfaces/iface%2Fone')
  assert.equal(calls[1][1].method, 'PUT')
  assert.deepEqual(JSON.parse(calls[1][1].body), {
    name: 'lan-a',
    sourceIp: '192.0.2.10',
    exitMode: 'socks5',
    socks5Host: 'proxy.example.invalid',
    socks5Port: 1080,
    socks5Username: '',
    socks5Password: '',
  })
})

test('interface list responses must include the exit selection fields', async (t) => {
  const fetch = t.mock.method(globalThis, 'fetch', async () =>
    Response.json({ interfaces: [nodeInterface, socksInterface] }),
  )
  assert.deepEqual(await fetchInterfaces(), [nodeInterface, socksInterface])

  for (const patch of [
    { exitMode: 'direct' },
    { exitMode: null },
    { nodeId: null },
    { nodeName: null },
  ]) {
    assert.equal(isVirtualInterface({ ...nodeInterface, ...patch }), false, JSON.stringify(patch))
  }
  for (const key of ['exitMode', 'nodeId', 'nodeName']) {
    const { [key]: _removed, ...withoutField } = nodeInterface
    assert.equal(isVirtualInterface(withoutField), false, key)
  }

  fetch.mock.mockImplementation(async () => Response.json({ interfaces: [nodeInterface] }))
  assert.equal((await fetchInterfaces()).length, 1)
})

test('interface errors map new node codes strictly', async (t) => {
  const fetch = t.mock.method(globalThis, 'fetch')
  const cases = [
    [404, 'node_not_found', 'node_not_found'],
    [409, 'node_in_use', 'node_in_use'],
    [409, 'exit_unavailable', 'exit_unavailable'],
    [409, 'apply_failed_restored', 'apply_failed_restored'],
    [500, 'rollback_failed', 'rollback_failed'],
    [404, 'interface_not_found', 'interface_not_found'],
    // The existing interface client maps an unrecognized status/code pairing
    // to the generic HTTP error kind.
    [409, 'node_not_found', 'http'],
    [503, 'unrecognized', 'http'],
  ]
  for (const [status, error, expected] of cases) {
    fetch.mock.mockImplementation(async () =>
      Response.json({ error, message: 'private upstream detail' }, { status }),
    )
    await assert.rejects(
      updateInterface('iface/one', { name: 'lan-a', sourceIp: '192.0.2.10' }),
      (failure) => {
        assert.ok(failure instanceof InterfaceApiError)
        assert.equal(failure.kind, expected)
        assert.doesNotMatch(failure.message, /private upstream detail/)
        return true
      },
    )
  }
})

test('runtime status distinguishes prepared and running state', () => {
  const runtime = {
    ready: true,
    version: 'v1.19.35',
    arch: 'amd64',
    running: true,
    runningInterfaces: 1,
    runningVersion: 'v1.19.35',
  }
  assert.equal(isCoreRuntimeStatus(runtime), true)
  assert.equal(isCoreRuntimeStatus({ ...runtime, running: undefined }), false)
  assert.equal(isCoreRuntimeStatus({ ...runtime, runningInterfaces: -1 }), false)
  assert.equal(isCoreRuntimeStatus({ ...runtime, runningVersion: 1 }), false)
})

test('diagnostics and restart use their real endpoints', async (t) => {
  const diagnostics = {
    interfaceId: 'iface/one',
    state: 'running',
    overall: 'degraded',
    checkedAt: '2026-12-18T01:00:00Z',
    checks: [
      { id: 'engine', status: 'ok', message: '' },
      { id: 'proxyEgress', status: 'failed', message: 'exit timed out' },
    ],
  }
  const fetch = t.mock.method(globalThis, 'fetch', async (path, options) => {
    if (path === '/api/v1/interfaces/iface%2Fone/diagnostics') {
      return Response.json(diagnostics)
    }
    if (path === '/api/v1/interfaces/iface%2Fone/restart') {
      return Response.json(nodeInterface)
    }
    throw new Error(`unexpected request: ${options.method} ${path}`)
  })
  assert.deepEqual(await diagnoseInterface('iface/one'), diagnostics)
  assert.deepEqual(await restartInterface('iface/one'), nodeInterface)

  const calls = fetch.mock.calls.map((call) => call.arguments)
  assert.equal(calls[0][0], '/api/v1/interfaces/iface%2Fone/diagnostics')
  assert.equal(calls[0][1].method, 'GET')
  assert.equal(calls[1][0], '/api/v1/interfaces/iface%2Fone/restart')
  assert.equal(calls[1][1].method, 'POST')
  assert.equal(calls[1][1].body, '{}')
  assert.equal(calls[1][1].headers.get('Content-Type'), 'application/json')

  assert.equal(isInterfaceDiagnostics(diagnostics), true)
  assert.equal(isInterfaceDiagnostics({ ...diagnostics, overall: 'unknown' }), false)
  assert.equal(
    isInterfaceDiagnostics({
      ...diagnostics,
      checks: [{ id: 'engine', status: 'ok', message: '', latencyMs: -1 }],
    }),
    false,
  )
})

test('interface responses with malformed data are rejected', async (t) => {
  const fetch = t.mock.method(globalThis, 'fetch', async () =>
    Response.json({ ...nodeInterface, state: 'paused' }),
  )
  await assert.rejects(fetchInterfaces(), { kind: 'invalid_response' })

  fetch.mock.mockImplementation(async () => new Response(null, { status: 204 }))
  await assert.rejects(fetchInterfaces(), { kind: 'invalid_response' })

  fetch.mock.mockImplementation(async () => {
    throw new TypeError('offline')
  })
  await assert.rejects(fetchInterfaces(), { kind: 'network' })
})
