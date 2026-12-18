import assert from 'node:assert/strict'
import { test } from 'node:test'
import {
  SubscriptionApiError,
  createSubscription,
  deleteSubscription,
  fetchSubscription,
  fetchSubscriptions,
  isSubscription,
  isSubscriptionList,
  isSubscriptionUrl,
  refreshSubscription,
  subscriptionSourcePreview,
  updateSubscription,
} from '../src/lib/subscriptions.ts'

const subscription = {
  id: 'sub_main',
  name: 'Main',
  kind: 'url',
  sourceHost: 'example.invalid',
  status: 'ok',
  lastError: '',
  lastAttemptAt: '2026-12-17T10:00:00Z',
  lastSuccessAt: '2026-12-17T10:00:01Z',
  nodeCount: 12,
  skippedCount: 1,
  createdAt: '2026-12-17T09:00:00Z',
  updatedAt: '2026-12-17T10:00:01Z',
}

const yamlSubscription = {
  ...subscription,
  id: 'sub_local',
  name: 'Local',
  kind: 'yaml',
  sourceHost: '',
  nodeCount: 1,
  skippedCount: 0,
}

const READ_HEADERS = { Accept: 'application/json' }
const WRITE_HEADERS = { Accept: 'application/json', 'Content-Type': 'application/json' }

test('createSubscription posts only the new source and accepts 201', async (t) => {
  const fetch = t.mock.method(globalThis, 'fetch', async () =>
    Response.json(subscription, { status: 201 }),
  )
  const result = await createSubscription({
    name: '  Main  ',
    kind: 'url',
    url: ' https://example.invalid/sub?token=secret ',
    // Fields that do not belong to this source kind must never be sent back.
    content: 'proxies: []',
    token: 'must-not-be-sent',
  })
  assert.deepEqual(result, subscription)

  fetch.mock.mockImplementation(async () => Response.json(yamlSubscription, { status: 201 }))
  await createSubscription({
    name: 'Local',
    kind: 'yaml',
    content: 'proxies: []',
    url: 'https://example.invalid/must-not-be-sent',
  })

  const calls = fetch.mock.calls.map((call) => call.arguments)
  assert.equal(calls.length, 2)
  for (const [path, options] of calls) {
    assert.equal(path, '/api/v1/subscriptions')
    assert.equal(options.method, 'POST')
    assert.deepEqual(options.headers, WRITE_HEADERS)
    assert.equal(options.cache, 'no-store')
    assert.ok(options.signal instanceof AbortSignal)
    assert.equal(typeof options.body, 'string')
  }
  assert.deepEqual(JSON.parse(calls[0][1].body), {
    name: 'Main',
    kind: 'url',
    url: 'https://example.invalid/sub?token=secret',
  })
  assert.deepEqual(JSON.parse(calls[1][1].body), {
    name: 'Local',
    kind: 'yaml',
    content: 'proxies: []',
  })
  assert.doesNotMatch(calls[0][1].body, /token=secret.*proxies|proxies.*must-not-be-sent/)
  assert.doesNotMatch(calls[0][1].body, /"token"/)
  assert.doesNotMatch(calls[1][1].body, /must-not-be-sent/)
})

test('list, get, update, delete and refresh use the exact contract', async (t) => {
  const slashSubscription = { ...subscription, id: 'sub/one' }
  const fetch = t.mock.method(globalThis, 'fetch', async (path, options) => {
    if (path === '/api/v1/subscriptions' && options.method === 'GET') {
      return Response.json({ subscriptions: [subscription] })
    }
    if (path === '/api/v1/subscriptions/sub%2Fone' && options.method === 'GET') {
      return Response.json(slashSubscription)
    }
    if (path === '/api/v1/subscriptions/sub%2Fone' && options.method === 'PUT') {
      return Response.json({ ...slashSubscription, name: 'Renamed' })
    }
    if (path === '/api/v1/subscriptions/sub%2Fone' && options.method === 'DELETE') {
      return new Response(null, { status: 204 })
    }
    if (path === '/api/v1/subscriptions/sub%2Fone/refresh' && options.method === 'POST') {
      return Response.json(slashSubscription)
    }
    throw new Error(`unexpected request: ${options.method} ${path}`)
  })

  assert.deepEqual(await fetchSubscriptions(), [subscription])
  assert.deepEqual(await fetchSubscription('sub/one'), slashSubscription)
  assert.equal((await updateSubscription('sub/one', { name: 'Renamed' })).name, 'Renamed')
  await deleteSubscription('sub/one')
  assert.deepEqual(await refreshSubscription('sub/one'), slashSubscription)

  const calls = fetch.mock.calls.map((call) => call.arguments)
  assert.deepEqual(
    calls.map(([path, options]) => `${options.method} ${path}`),
    [
      'GET /api/v1/subscriptions',
      'GET /api/v1/subscriptions/sub%2Fone',
      'PUT /api/v1/subscriptions/sub%2Fone',
      'DELETE /api/v1/subscriptions/sub%2Fone',
      'POST /api/v1/subscriptions/sub%2Fone/refresh',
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

  const [, putOptions] = calls[2]
  assert.deepEqual(putOptions.headers, WRITE_HEADERS)
  assert.deepEqual(JSON.parse(putOptions.body), { name: 'Renamed' })

  const [, deleteOptions] = calls[3]
  assert.deepEqual(deleteOptions.headers, WRITE_HEADERS)
  assert.equal('body' in deleteOptions, false)

  const [, refreshOptions] = calls[4]
  assert.deepEqual(refreshOptions.headers, WRITE_HEADERS)
  assert.equal(refreshOptions.body, '{}')
})

test('updateSubscription sends only a non-empty replacement source', async (t) => {
  const fetch = t.mock.method(globalThis, 'fetch', async () =>
    Response.json(subscription),
  )
  await updateSubscription('sub_main', {
    url: 'https://example.invalid/new?token=secret',
    content: undefined,
  })
  await updateSubscription('sub_main', { content: 'proxies: []' })
  const calls = fetch.mock.calls.map((call) => call.arguments)
  assert.deepEqual(JSON.parse(calls[0][1].body), {
    url: 'https://example.invalid/new?token=secret',
  })
  assert.deepEqual(JSON.parse(calls[1][1].body), { content: 'proxies: []' })
})

test('invalid inputs are rejected before any network request', async (t) => {
  const fetch = t.mock.method(globalThis, 'fetch', async () =>
    Response.json(subscription, { status: 201 }),
  )
  const invalid = { kind: 'invalid_request' }
  for (const input of [
    null,
    { kind: 'url', url: 'https://example.invalid/sub' },
    { name: '   ', kind: 'url', url: 'https://example.invalid/sub' },
    { name: 'A', kind: 'url', url: 'http://example.invalid/sub' },
    { name: 'A', kind: 'url', url: 'not a url' },
    { name: 'A', kind: 'url' },
    { name: 'A', kind: 'yaml' },
    { name: 'A', kind: 'yaml', content: '   ' },
    { name: 'A', kind: 'other', url: 'https://example.invalid/sub' },
  ]) {
    await assert.rejects(createSubscription(input), invalid)
  }
  for (const [id, input] of [
    ['', { name: 'A' }],
    ['   ', { name: 'A' }],
    ['sub_main', null],
    ['sub_main', {}],
    ['sub_main', { name: '   ' }],
    ['sub_main', { url: '' }],
    ['sub_main', { url: 'http://example.invalid/sub' }],
    ['sub_main', { url: 'https://example.invalid/a', content: 'x' }],
    ['sub_main', { content: '   ' }],
  ]) {
    await assert.rejects(updateSubscription(id, input), invalid)
  }
  for (const call of [
    () => fetchSubscription(''),
    () => fetchSubscription('   '),
    () => deleteSubscription(''),
    () => deleteSubscription(null),
    () => refreshSubscription(''),
    () => refreshSubscription(42),
  ]) {
    await assert.rejects(call(), invalid)
  }
  assert.equal(fetch.mock.callCount(), 0)
})

test('validates subscription records and redacted source previews', () => {
  assert.equal(isSubscription(subscription), true)
  assert.equal(isSubscription(yamlSubscription), true)
  assert.equal(isSubscriptionList({ subscriptions: [subscription, yamlSubscription] }), true)
  for (const body of [null, {}, { subscriptions: null }, { subscriptions: [null] }, { subscriptions: 'x' }]) {
    assert.equal(isSubscriptionList(body), false)
  }

  for (const patch of [
    { id: '' },
    { id: 7 },
    { name: '   ' },
    { kind: 'file' },
    { sourceHost: 'example.invalid/path' },
    { sourceHost: 'user@example.invalid' },
    { sourceHost: '' },
    { kind: 'yaml', sourceHost: 'example.invalid' },
    { status: 'pending' },
    { lastError: null },
    { lastAttemptAt: 'yesterday' },
    { lastSuccessAt: '2026-12-17 10:00:00' },
    { nodeCount: -1 },
    { nodeCount: 1.5 },
    { skippedCount: '1' },
    { createdAt: 123 },
    { updatedAt: '2026-13-40T10:00:00Z' },
  ]) {
    assert.equal(isSubscription({ ...subscription, ...patch }), false, JSON.stringify(patch))
  }
  assert.equal(isSubscription({ ...yamlSubscription, lastAttemptAt: '', lastSuccessAt: '' }), true)

  assert.equal(subscriptionSourcePreview(subscription), 'https://example.invalid/…')
  assert.equal(subscriptionSourcePreview(yamlSubscription), '')
  assert.equal(
    subscriptionSourcePreview({ kind: 'url', sourceHost: 'example.invalid:8443' }),
    'https://example.invalid:8443/…',
  )
  assert.equal(isSubscriptionUrl('https://example.invalid/sub'), true)
  assert.equal(isSubscriptionUrl(' http://example.invalid/sub '), false)
  assert.equal(isSubscriptionUrl('javascript:alert(1)'), false)
  assert.equal(isSubscriptionUrl(''), false)
})

test('maps Controller error codes strictly and never exposes upstream messages', async (t) => {
  const fetch = t.mock.method(globalThis, 'fetch')
  const cases = [
    [400, 'invalid_request', 'invalid_request'],
    [403, 'forbidden', 'forbidden'],
    [404, 'subscription_not_found', 'subscription_not_found'],
    [404, 'not_found', 'not_found'],
    [409, 'subscription_in_use', 'subscription_in_use'],
    [500, 'internal_error', 'internal_error'],
    [502, 'subscription_refresh_failed', 'subscription_refresh_failed'],
    [409, 'invalid_request', 'invalid_response'],
    [502, 'subscription_in_use', 'invalid_response'],
    [503, 'unrecognized', 'http'],
  ]
  for (const [status, error, expected] of cases) {
    fetch.mock.mockImplementation(async () =>
      Response.json({ error, message: 'private upstream detail' }, { status }),
    )
    await assert.rejects(refreshSubscription('sub_main'), (failure) => {
      assert.ok(failure instanceof SubscriptionApiError)
      assert.equal(failure.kind, expected)
      assert.equal(failure.message, expected)
      assert.doesNotMatch(failure.message, /private upstream detail/)
      return true
    })
  }

  for (const body of [{}, { error: 'invalid_request' }, { error: 1, message: 'x' }, null, []]) {
    fetch.mock.mockImplementation(async () => Response.json(body, { status: 400 }))
    await assert.rejects(refreshSubscription('sub_main'), { kind: 'invalid_response' })
  }
})

test('rejects mismatched or malformed success payloads', async (t) => {
  const fetch = t.mock.method(globalThis, 'fetch', async () =>
    Response.json(subscription, { status: 201 }),
  )
  const invalid = { kind: 'invalid_response' }

  fetch.mock.mockImplementation(async () => Response.json(subscription, { status: 200 }))
  await assert.rejects(
    createSubscription({ name: 'Main', kind: 'url', url: 'https://example.invalid/sub' }),
    invalid,
  )

  fetch.mock.mockImplementation(async () =>
    Response.json(yamlSubscription, { status: 201 }),
  )
  await assert.rejects(
    createSubscription({ name: 'Main', kind: 'url', url: 'https://example.invalid/sub' }),
    invalid,
  )

  fetch.mock.mockImplementation(async () => Response.json({ ...subscription, id: 'sub_other' }))
  await assert.rejects(fetchSubscription('sub_main'), invalid)

  fetch.mock.mockImplementation(async () => Response.json(subscription))
  await assert.rejects(updateSubscription('sub_other', { name: 'Main' }), invalid)
  await assert.rejects(refreshSubscription('sub_other'), invalid)

  fetch.mock.mockImplementation(async () => new Response('<html>'))
  await assert.rejects(fetchSubscriptions(), { kind: 'invalid_json' })

  fetch.mock.mockImplementation(async () => {
    throw new TypeError('offline')
  })
  await assert.rejects(fetchSubscriptions(), { kind: 'network' })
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
  await assert.rejects(fetchSubscriptions(), (failure) => {
    assert.ok(failure instanceof SubscriptionApiError)
    assert.equal(failure.kind, 'timeout')
    return true
  })
})
