import assert from 'node:assert/strict'
import { test } from 'node:test'
import {
  DashboardRequestError,
  fetchDashboard,
  fetchSystemInfo,
  isSystemInfo,
} from '../src/lib/monitor.ts'

const system = {
  collectedAt: '2026-12-18T15:00:00Z',
  host: { available: true, cpuPercent: 12.5, memoryPercent: 44, memoryTotalBytes: 1024, memoryUsedBytes: 450 },
  controller: { startedAt: '2026-12-18T14:00:00Z', uptimeSeconds: 3600, goVersion: 'go1.27.5', goroutines: 20, allocBytes: 100, sysBytes: 200 },
  mihomo: { available: true, ready: true, running: true, runningInterfaces: 1, version: 'v1.19.35' },
  netifd: { probed: true, loaded: true, compatibilityMode: false },
}

const dashboard = {
  generatedAt: '2026-12-18T15:00:00Z',
  range: '5m',
  summary: {
    uploadBytesPerSec: 12.5,
    downloadBytesPerSec: null,
    todayUploadBytes: 10,
    todayDownloadBytes: 20,
    totalUploadBytes: 100,
    totalDownloadBytes: 200,
    connections: 2,
    activeInterfaces: 1,
    totalInterfaces: 2,
    availableNodes: 8,
    abnormalNodes: 1,
    untestedNodes: 3,
  },
  traffic: {
    interfaceId: 'all',
    range: '5m',
    points: [{ at: 1797606000000, uploadBytesPerSec: 12.5, downloadBytesPerSec: 0 }],
    coverage: { partial: true },
  },
  interfaces: [
    { id: 'if_0123456789abcdef', name: 'office', state: 'running', uploadBytesPerSec: 12.5, downloadBytesPerSec: null, connections: null },
  ],
  system,
  events: [{ id: 'event:1', at: '2026-12-18T14:59:00Z', type: 'node_unreachable', severity: 'error', targetKind: 'node', targetName: 'Node A' }],
}

test('fetchDashboard encodes range and interface and validates the response', async (t) => {
  const fetch = t.mock.method(globalThis, 'fetch', async (url) => {
    assert.equal(url, '/api/v1/dashboard?range=5m&interface=all')
    return Response.json(dashboard)
  })
  const result = await fetchDashboard('5m', 'all')
  assert.equal(result.summary.availableNodes, 8)
  assert.equal(fetch.mock.callCount(), 1)
})

test('fetchDashboard rejects fabricated or incomplete data and maps HTTP errors', async (t) => {
  const invalidFetch = t.mock.method(globalThis, 'fetch', async () => Response.json({ ...dashboard, summary: { ...dashboard.summary, downloadBytesPerSec: 'fast' } }))
  await assert.rejects(() => fetchDashboard('5m', 'all'), (error) => error instanceof DashboardRequestError && error.kind === 'invalid')
  invalidFetch.mock.restore()
  t.mock.method(globalThis, 'fetch', async () => Response.json({ error: 'invalid_range', message: 'bad range' }, { status: 400 }))
  await assert.rejects(() => fetchDashboard('1h', 'all'), (error) => error instanceof DashboardRequestError && error.kind === 'http' && error.status === 400)
})

test('fetchSystemInfo and validator accept release version and separate package revision', async (t) => {
  const info = {
    name: 'tunflow', version: '0.0.1', packageRevision: 'r1', webUIVersion: '0.0.1',
    commit: 'abc123', buildTime: '2026-12-18T15:00:00Z', goVersion: 'go1.27.5', os: 'linux', arch: 'amd64',
    webUIEmbedded: true, webUISource: 'embedded',
  }
  assert.equal(isSystemInfo(info), true)
  assert.equal(isSystemInfo({ ...info, webUIEmbedded: 'yes' }), false)
  t.mock.method(globalThis, 'fetch', async (url) => {
    assert.equal(url, '/api/v1/system/info')
    return Response.json(info)
  })
  const got = await fetchSystemInfo()
  assert.equal(got.packageRevision, 'r1')
  assert.equal(got.version, '0.0.1')
  assert.equal(got.webUIVersion, '0.0.1')
})

test('dashboard request timeout is distinguishable and does not throw generic errors', async (t) => {
  t.mock.method(globalThis, 'fetch', async (_url, init) => await new Promise((_resolve, reject) => {
    init.signal.addEventListener('abort', () => reject(new DOMException('Aborted', 'AbortError')), { once: true })
  }))
  const controller = new AbortController()
  controller.abort()
  await assert.rejects(() => fetchDashboard('1m', 'all', controller.signal), (error) => error instanceof DashboardRequestError && error.kind === 'aborted')
})
