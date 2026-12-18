import assert from 'node:assert/strict'
import { test } from 'node:test'
import {
  QualityApiError,
  cancelNodeTest,
  fetchNodeTests,
  latestNodeQuality,
  startNodeTest,
  startSpeedtest,
} from '../src/lib/quality.ts'

const task = (overrides = {}) => ({
  id: 'tq_abcdef0123456789',
  nodeId: 'nd_one',
  kind: 'speed',
  state: 'queued',
  progressBytes: 0,
  downloadBytesPerSecond: 0,
  latencyMs: 0,
  ttfbMs: 0,
  elapsedMs: 0,
  startedAt: null,
  finishedAt: null,
  createdAt: '2026-12-18T15:00:00Z',
  updatedAt: '2026-12-18T15:00:00Z',
  errorCode: '',
  ...overrides,
})

test('startSpeedtest posts an empty JSON object and returns its task', async (t) => {
  const mock = t.mock.method(globalThis, 'fetch', async (url, init) => {
    assert.equal(url, '/api/v1/nodes/nd_one/speedtest')
    assert.equal(init.method, 'POST')
    assert.equal(init.body, '{}')
    assert.equal(init.headers['Content-Type'], 'application/json')
    return Response.json(task(), { status: 202 })
  })
  assert.equal(mock.mock.callCount(), 0)
  const got = await startSpeedtest('nd_one')
  assert.equal(got.task.kind, 'speed')
  assert.equal(got.created, true)
})

test('startNodeTest validates kind responses and quality errors', async (t) => {
  const firstFetch = t.mock.method(globalThis, 'fetch', async () => Response.json(task({ kind: 'delay' }), { status: 200 }))
  const existing = await startNodeTest('nd_one', 'delay')
  assert.equal(existing.created, false)
  assert.equal(existing.task.kind, 'delay')
  firstFetch.mock.restore()
  t.mock.method(globalThis, 'fetch', async () => Response.json({ error: 'quality_unavailable', message: 'unavailable' }, { status: 503 }))
  await assert.rejects(() => startNodeTest('nd_one', 'speed'), (error) => error instanceof QualityApiError && error.kind === 'quality_unavailable')
})

test('fetchNodeTests builds filters and cancel posts an empty object', async (t) => {
  const urls = []
  t.mock.method(globalThis, 'fetch', async (url, init) => {
    urls.push(url)
    if (url.includes('/cancel')) {
      assert.equal(init.method, 'POST')
      assert.equal(init.body, '{}')
      return Response.json(task({ state: 'canceled', errorCode: 'canceled' }))
    }
    return Response.json({ tasks: [task({ state: 'running', startedAt: '2026-12-18T15:00:01Z', progressBytes: 2048 })] })
  })
  const listed = await fetchNodeTests({ nodeId: 'nd_one', kind: 'speed', limit: 20 })
  assert.equal(listed[0].progressBytes, 2048)
  assert.equal(urls[0], '/api/v1/node-tests?nodeId=nd_one&kind=speed&limit=20')
  const canceled = await cancelNodeTest(listed[0].id)
  assert.equal(canceled.state, 'canceled')
})

test('latestNodeQuality keeps newest completed results and ignores active or canceled tasks', () => {
  const tasks = [
    task({ id: 'active_speed', state: 'running', createdAt: '2026-12-18T15:00:05Z' }),
    task({ id: 'delay_failed', kind: 'delay', state: 'failed', errorCode: 'delay_timeout', createdAt: '2026-12-18T15:00:04Z', finishedAt: '2026-12-18T15:00:04Z' }),
    task({ id: 'speed_success', state: 'succeeded', downloadBytesPerSecond: 1024, createdAt: '2026-12-18T15:00:03Z', finishedAt: '2026-12-18T15:00:03Z' }),
    task({ id: 'speed_canceled', state: 'canceled', errorCode: 'canceled', createdAt: '2026-12-18T15:00:06Z' }),
  ]
  const latest = latestNodeQuality(tasks)
  assert.equal(latest.get('nd_one').delay.id, 'delay_failed')
  assert.equal(latest.get('nd_one').speed.id, 'speed_success')
})

test('fetchNodeTests rejects malformed tasks instead of showing fabricated health', async (t) => {
  t.mock.method(globalThis, 'fetch', async () => Response.json({ tasks: [{ id: 'x', nodeId: 'nd_one', kind: 'speed', state: 'succeeded' }] }))
  await assert.rejects(() => fetchNodeTests(), (error) => error instanceof QualityApiError && error.kind === 'invalid_response')
})
