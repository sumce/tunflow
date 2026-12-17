import assert from 'node:assert/strict'
import { test } from 'node:test'
import { CoreReleaseError, resolveCoreRelease } from '../src/lib/api.ts'
import { formatBytes } from '../src/lib/format.ts'

const query = { arch: 'amd64' }
const asset = {
  version: 'v2.3.4',
  os: 'linux',
  arch: 'amd64',
  assetName: 'mihomo-linux-amd64-compatible-v2.3.4.gz',
  sizeBytes: 23_855_104,
  sha256: 'ab12'.repeat(16),
}

test('latest and pinned checks are same-origin GETs with only the selected parameters', async (t) => {
  const arm = { ...asset, arch: 'arm64', assetName: 'mihomo-linux-arm64-v2.3.4.gz' }
  const fetch = t.mock.method(globalThis, 'fetch', async () => Response.json(asset))
  assert.deepEqual(await resolveCoreRelease(query), asset)
  fetch.mock.mockImplementation(async () => Response.json(arm))
  assert.deepEqual(await resolveCoreRelease({ arch: 'arm64', version: 'v2.3.4' }), arm)
  const calls = fetch.mock.calls.map((call) => call.arguments)
  assert.deepEqual(calls.map(([url]) => url), [
    '/api/v1/core/releases/resolve?arch=amd64',
    '/api/v1/core/releases/resolve?arch=arm64&version=v2.3.4',
  ])
  for (const [, options] of calls) {
    assert.equal(options.method, 'GET')
    assert.equal(options.cache, 'no-store')
    assert.ok(options.signal instanceof AbortSignal)
  }
})

test('invalid conditions never reach the network', async (t) => {
  const fetch = t.mock.method(globalThis, 'fetch', async () => Response.json(asset))
  const invalid = { kind: 'invalid_request' }
  await assert.rejects(resolveCoreRelease({ arch: 'x86_64' }), invalid)
  for (const version of ['', null, '1.2.3', 'v1.2', 'v1.02.3', 'v1.2.3-rc1', 'v1.2.3 ', 'v1.2.3&arch=arm64']) {
    await assert.rejects(resolveCoreRelease({ ...query, version }), invalid)
  }
  assert.equal(fetch.mock.callCount(), 0)
})

test('reject malformed or mismatched metadata even on a successful HTTP response', async (t) => {
  const fetch = t.mock.method(globalThis, 'fetch')
  const invalid = { kind: 'invalid_response' }
  for (const patch of [
    { version: '2.3.4' }, { version: null }, { os: 'windows' }, { arch: 'arm64' },
    { assetName: '' }, { assetName: '  ' }, { assetName: '../asset.gz' },
    { sizeBytes: '10' }, { sizeBytes: 0 }, { sizeBytes: -1 }, { sizeBytes: 0.5 },
    { sha256: 'A'.repeat(64) }, { sha256: 'a'.repeat(63) }, { sha256: 'g'.repeat(64) },
    { sha256: 'sha256:' + asset.sha256 },
  ]) {
    fetch.mock.mockImplementation(async () => Response.json({ ...asset, ...patch }))
    await assert.rejects(resolveCoreRelease(query), invalid)
  }
  fetch.mock.mockImplementation(async () => Response.json(asset))
  await assert.rejects(resolveCoreRelease({ ...query, version: 'v1.2.3' }), invalid)
})

test('distinguish Controller error codes without propagating upstream messages', async (t) => {
  const fetch = t.mock.method(globalThis, 'fetch')
  for (const [status, error, expected = error] of [
    [400, 'invalid_request'], [404, 'not_found'], [404, 'release_not_found'],
    [422, 'asset_not_found'], [429, 'rate_limited'], [500, 'internal_error'],
    [502, 'upstream_error'], [502, 'invalid_metadata'], [504, 'upstream_timeout'],
    [502, 'not_found', 'invalid_response'], [503, 'unrecognized', 'http'],
  ]) {
    fetch.mock.mockImplementation(async () => Response.json({ error, message: 'private detail' }, { status }))
    await assert.rejects(resolveCoreRelease(query), (failure) => {
      assert.ok(failure instanceof CoreReleaseError)
      assert.equal(failure.kind, expected)
      assert.doesNotMatch(failure.message, /private detail/)
      return true
    })
  }
})

test('distinguish malformed JSON, unexpected bodies and network failures', async (t) => {
  const fetch = t.mock.method(globalThis, 'fetch', async () => new Response('<html>'))
  await assert.rejects(resolveCoreRelease(query), { kind: 'invalid_json' })
  fetch.mock.mockImplementation(async () => Response.json(null))
  await assert.rejects(resolveCoreRelease(query), { kind: 'invalid_response' })
  fetch.mock.mockImplementation(async () => Response.json({}, { status: 404 }))
  await assert.rejects(resolveCoreRelease(query), { kind: 'invalid_response' })
  fetch.mock.mockImplementation(async () => { throw new TypeError('offline') })
  await assert.rejects(resolveCoreRelease(query), { kind: 'network' })
})

test('cancellation stays distinct from a timeout, including while reading the body', async (t) => {
  const deadline = new AbortController()
  t.mock.method(AbortSignal, 'timeout', () => deadline.signal)
  t.mock.method(globalThis, 'fetch', async (_, { signal }) => ({
    status: 200,
    json: () => new Promise((_, reject) => {
      signal.throwIfAborted()
      signal.addEventListener('abort', () => reject(signal.reason), { once: true })
    }),
  }))
  const caller = new AbortController()
  const cancelled = resolveCoreRelease(query, caller.signal)
  await Promise.resolve()
  caller.abort()
  await assert.rejects(cancelled, { name: 'AbortError' })

  const timedOut = resolveCoreRelease(query)
  await Promise.resolve()
  deadline.abort()
  await assert.rejects(timedOut, { kind: 'timeout' })
})

test('binary file sizes use readable units', () => {
  assert.equal(formatBytes(1, 'en-US'), '1 B')
  assert.equal(formatBytes(1536, 'zh-CN'), '1.5 KiB')
  assert.equal(formatBytes(asset.sizeBytes, 'en-US'), '22.75 MiB')
})
