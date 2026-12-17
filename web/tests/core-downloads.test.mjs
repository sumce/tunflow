import assert from 'node:assert/strict'
import { test } from 'node:test'
import {
  CoreDownloadError,
  cancelCoreDownload,
  createCoreDownload,
  fetchCoreArtifacts,
  fetchCoreDownload,
  fetchCoreDownloads,
  findCoreArtifact,
  isCoreDownloadTask,
} from '../src/lib/core-downloads.ts'

const task = {
  id: 'task-1',
  version: 'v1.19.35',
  os: 'linux',
  arch: 'amd64',
  assetName: 'mihomo-linux-amd64-compatible-v1.19.35.gz',
  state: 'downloading',
  bytesDownloaded: 1024,
  bytesTotal: 23_855_104,
  errorCode: null,
  createdAt: '2026-12-17T10:00:00Z',
  updatedAt: '2026-12-17T10:00:01.123456789Z',
}

const artifact = {
  version: 'v1.19.35',
  os: 'linux',
  arch: 'amd64',
  assetName: 'mihomo-linux-amd64-compatible-v1.19.35.gz',
  sizeBytes: 23_855_104,
  sha256: 'ab12'.repeat(16),
  downloadedAt: '2026-12-17T10:02:03Z',
}

const WRITE_HEADERS = { Accept: 'application/json', 'Content-Type': 'application/json' }

test('createCoreDownload posts only arch and version as same-origin JSON', async (t) => {
  const fetch = t.mock.method(globalThis, 'fetch', async () =>
    Response.json(task, { status: 202 }),
  )
  const result = await createCoreDownload({
    arch: 'amd64',
    version: 'v1.19.35',
    // Extra properties must never reach the Controller.
    url: 'https://example.invalid/archive.gz',
    sha256: 'f'.repeat(64),
  })
  assert.equal(result.created, true)
  assert.deepEqual(result.task, task)

  fetch.mock.mockImplementation(async () => Response.json(task, { status: 200 }))
  const reused = await createCoreDownload({ arch: 'amd64', version: 'v1.19.35' })
  assert.equal(reused.created, false)

  const calls = fetch.mock.calls.map((call) => call.arguments)
  for (const [path, options] of calls) {
    assert.equal(path, '/api/v1/core/downloads')
    assert.equal(options.method, 'POST')
    assert.deepEqual(options.headers, WRITE_HEADERS)
    assert.equal(options.cache, 'no-store')
    assert.ok(options.signal instanceof AbortSignal)
    assert.equal(typeof options.body, 'string')
    assert.doesNotMatch(options.body, /example\.invalid|sha256/)
  }
  assert.deepEqual(JSON.parse(calls[0][1].body), { arch: 'amd64', version: 'v1.19.35' })
})

test('read, task, cancel and artifact endpoints use the exact contract', async (t) => {
  const slashTask = { ...task, id: 'task/with space' }
  const fetch = t.mock.method(globalThis, 'fetch', async (path) => {
    if (path === '/api/v1/core/downloads') {
      return Response.json({ active: task, recent: [] })
    }
    if (path === '/api/v1/core/downloads/task%2Fwith%20space') {
      return Response.json(slashTask)
    }
    if (path === '/api/v1/core/downloads/task-1/cancel') {
      return Response.json({ ...task, state: 'canceled', errorCode: null })
    }
    if (path === '/api/v1/core/artifacts') {
      return Response.json({ artifacts: [artifact] })
    }
    throw new Error(`unexpected path: ${path}`)
  })

  assert.deepEqual(await fetchCoreDownloads(), { active: task, recent: [] })
  assert.deepEqual(await fetchCoreDownload('task/with space'), slashTask)
  assert.equal((await cancelCoreDownload('task-1')).state, 'canceled')
  assert.deepEqual(await fetchCoreArtifacts(), [artifact])

  const calls = fetch.mock.calls.map((call) => call.arguments)
  assert.deepEqual(
    calls.map(([path]) => path),
    [
      '/api/v1/core/downloads',
      '/api/v1/core/downloads/task%2Fwith%20space',
      '/api/v1/core/downloads/task-1/cancel',
      '/api/v1/core/artifacts',
    ],
  )

  for (const [, options] of calls) {
    assert.equal(options.cache, 'no-store')
    assert.ok(options.signal instanceof AbortSignal)
  }

  for (const index of [0, 1, 3]) {
    const [, options] = calls[index]
    assert.equal(options.method, 'GET')
    assert.deepEqual(options.headers, { Accept: 'application/json' })
    assert.equal('body' in options, false)
  }

  const [, cancelOptions] = calls[2]
  assert.equal(cancelOptions.method, 'POST')
  assert.deepEqual(cancelOptions.headers, WRITE_HEADERS)
  assert.equal('body' in cancelOptions, false)
  assert.equal(cancelOptions.body, undefined)
})

test('invalid inputs are rejected before any network request', async (t) => {
  const fetch = t.mock.method(globalThis, 'fetch', async () => Response.json(task))
  const invalid = { kind: 'invalid_request' }
  await assert.rejects(createCoreDownload({ arch: 'x86_64', version: 'v1.19.35' }), invalid)
  for (const version of [
    '',
    null,
    '1.19.35',
    'v1.19',
    'v1.019.35',
    'v1.19.35-rc1',
    'v1.19.35 ',
    'v1.19.35/../v1.19.36',
  ]) {
    await assert.rejects(createCoreDownload({ arch: 'amd64', version }), invalid)
  }
  await assert.rejects(fetchCoreDownload(''), invalid)
  await assert.rejects(fetchCoreDownload('   '), invalid)
  await assert.rejects(fetchCoreDownload(null), invalid)
  await assert.rejects(cancelCoreDownload(''), invalid)
  await assert.rejects(cancelCoreDownload(42), invalid)
  assert.equal(fetch.mock.callCount(), 0)
})

test('accepts every documented state and task error code', async (t) => {
  const states = ['resolving', 'downloading', 'verifying', 'succeeded', 'failed', 'canceled']
  const codes = [
    'interrupted',
    'internal_error',
    'release_not_found',
    'asset_not_found',
    'rate_limited',
    'upstream_timeout',
    'upstream_error',
    'invalid_metadata',
    'archive_too_large',
    'download_failed',
    'size_mismatch',
    'checksum_mismatch',
    'invalid_gzip',
    'decompressed_too_large',
    'disk_full',
    'storage_error',
  ]
  const fetch = t.mock.method(globalThis, 'fetch')
  for (const state of states) {
    fetch.mock.mockImplementation(async () =>
      Response.json({ active: { ...task, state }, recent: [] }),
    )
    assert.equal((await fetchCoreDownloads()).active.state, state)
  }
  for (const errorCode of codes) {
    fetch.mock.mockImplementation(async () =>
      Response.json({ active: { ...task, state: 'failed', errorCode }, recent: [] }),
    )
    assert.equal((await fetchCoreDownloads()).active.errorCode, errorCode)
  }
  // Metadata may still be unresolved: empty asset name, unknown total, zero progress.
  const resolving = {
    ...task,
    state: 'resolving',
    assetName: '',
    bytesDownloaded: 0,
    bytesTotal: null,
    errorCode: null,
  }
  fetch.mock.mockImplementation(async () => Response.json({ active: resolving, recent: [] }))
  assert.deepEqual(await fetchCoreDownloads(), { active: resolving, recent: [] })
})

test('rejects tasks with invalid enum values, types or timestamps', async (t) => {
  const fetch = t.mock.method(globalThis, 'fetch')
  const invalid = { kind: 'invalid_response' }
  const patches = [
    { state: 'paused' },
    { state: null },
    { state: 'succeeded ' },
    { os: 'windows' },
    { os: null },
    { arch: 'armv7' },
    { version: '1.19.35' },
    { id: '' },
    { id: '   ' },
    { id: 7 },
    { assetName: null },
    { assetName: '../mihomo.gz' },
    { assetName: 'mihomo\n.gz' },
    { assetName: '   ' },
    { bytesDownloaded: '10' },
    { bytesDownloaded: -1 },
    { bytesDownloaded: 0.5 },
    { bytesTotal: 0 },
    { bytesTotal: -5 },
    { bytesTotal: '10' },
    { errorCode: 'mystery' },
    { errorCode: 123 },
    { errorCode: 'internal_error ' },
    { createdAt: 123 },
    { createdAt: 'yesterday' },
    { createdAt: '2026-12-17 10:00:00' },
    { updatedAt: null },
    { updatedAt: '2026-13-40T10:00:00Z' },
  ]
  for (const patch of patches) {
    fetch.mock.mockImplementation(async () =>
      Response.json({ active: { ...task, ...patch }, recent: [] }),
    )
    await assert.rejects(fetchCoreDownloads(), invalid)
  }

  fetch.mock.mockImplementation(async () => Response.json({ active: null, recent: [] }))
  assert.deepEqual(await fetchCoreDownloads(), { active: null, recent: [] })

  for (const active of [[], 'task', task.id]) {
    fetch.mock.mockImplementation(async () => Response.json({ active, recent: [] }))
    await assert.rejects(fetchCoreDownloads(), invalid)
  }

  fetch.mock.mockImplementation(async () => Response.json({ active: task }))
  await assert.rejects(fetchCoreDownloads(), invalid)
  fetch.mock.mockImplementation(async () => Response.json({ active: task, recent: 'none' }))
  await assert.rejects(fetchCoreDownloads(), invalid)
  fetch.mock.mockImplementation(async () =>
    Response.json({ active: task, recent: Array.from({ length: 21 }, (_, index) => ({ ...task, id: `t-${index}` })) }),
  )
  await assert.rejects(fetchCoreDownloads(), invalid)

  const { id: _id, ...withoutId } = task
  fetch.mock.mockImplementation(async () => Response.json({ active: withoutId, recent: [] }))
  await assert.rejects(fetchCoreDownloads(), invalid)

  const failedWithoutCode = { ...task, state: 'failed', errorCode: null }
  fetch.mock.mockImplementation(async () =>
    Response.json({ active: failedWithoutCode, recent: [] }),
  )
  // The schema allows a null code; the UI supplies a localized fallback.
  assert.equal((await fetchCoreDownloads()).active.errorCode, null)

  assert.equal(isCoreDownloadTask(null), false)
  assert.equal(isCoreDownloadTask([]), false)
})

test('rejects invalid artifact payloads and mismatched task responses', async (t) => {
  const fetch = t.mock.method(globalThis, 'fetch')
  const invalid = { kind: 'invalid_response' }

  for (const patch of [
    { version: '1.19.35' },
    { os: 'windows' },
    { arch: 'x86_64' },
    { assetName: '' },
    { assetName: 'dir/file.gz' },
    { sizeBytes: 0 },
    { sizeBytes: 0.5 },
    { sizeBytes: '10' },
    { sha256: 'A'.repeat(64) },
    { sha256: 'a'.repeat(63) },
    { sha256: 'g'.repeat(64) },
    { downloadedAt: 'yesterday' },
    { downloadedAt: null },
  ]) {
    fetch.mock.mockImplementation(async () =>
      Response.json({ artifacts: [{ ...artifact, ...patch }] }),
    )
    await assert.rejects(fetchCoreArtifacts(), invalid)
  }

  for (const body of [null, [], {}, { artifacts: null }, { artifacts: [null] }, { artifacts: 'x' }]) {
    fetch.mock.mockImplementation(async () => Response.json(body))
    await assert.rejects(fetchCoreArtifacts(), invalid)
  }

  // create result must match the requested target
  fetch.mock.mockImplementation(async () =>
    Response.json({ ...task, version: 'v1.19.34' }, { status: 202 }),
  )
  await assert.rejects(createCoreDownload({ arch: 'amd64', version: 'v1.19.35' }), invalid)
  fetch.mock.mockImplementation(async () =>
    Response.json({ ...task, arch: 'arm64' }, { status: 202 }),
  )
  await assert.rejects(createCoreDownload({ arch: 'amd64', version: 'v1.19.35' }), invalid)

  // single-task and cancel responses must carry the requested id
  fetch.mock.mockImplementation(async () => Response.json({ ...task, id: 'task-2' }))
  await assert.rejects(fetchCoreDownload('task-1'), invalid)
  fetch.mock.mockImplementation(async () => Response.json({ ...task, id: 'task-2' }))
  await assert.rejects(cancelCoreDownload('task-1'), invalid)
})

test('maps Controller error codes strictly and never exposes upstream messages', async (t) => {
  const fetch = t.mock.method(globalThis, 'fetch')
  const cases = [
    [400, 'invalid_request', 'invalid_request'],
    [403, 'forbidden', 'forbidden'],
    [409, 'download_busy', 'download_busy'],
    [404, 'download_not_found', 'download_not_found'],
    [404, 'not_found', 'not_found'],
    [500, 'internal_error', 'internal_error'],
    [403, 'invalid_request', 'invalid_response'],
    [503, 'unrecognized', 'http'],
  ]
  for (const [status, error, expected] of cases) {
    fetch.mock.mockImplementation(async () =>
      Response.json({ error, message: 'private upstream detail' }, { status }),
    )
    await assert.rejects(createCoreDownload({ arch: 'amd64', version: 'v1.19.35' }), (failure) => {
      assert.ok(failure instanceof CoreDownloadError)
      assert.equal(failure.kind, expected)
      assert.equal(failure.message, expected)
      assert.doesNotMatch(failure.message, /private upstream detail/)
      return true
    })
  }

  for (const body of [{}, { error: 'invalid_request' }, { error: 1, message: 'x' }, null, []]) {
    fetch.mock.mockImplementation(async () => Response.json(body, { status: 400 }))
    await assert.rejects(createCoreDownload({ arch: 'amd64', version: 'v1.19.35' }), {
      kind: 'invalid_response',
    })
  }
})

test('cancel accepts only terminal task states from a 200 response', async (t) => {
  const fetch = t.mock.method(globalThis, 'fetch')
  for (const state of ['resolving', 'downloading', 'verifying']) {
    fetch.mock.mockImplementation(async () =>
      Response.json({ ...task, state, message: 'private upstream detail' }),
    )
    await assert.rejects(cancelCoreDownload('task-1'), (failure) => {
      assert.ok(failure instanceof CoreDownloadError)
      assert.equal(failure.kind, 'invalid_response')
      assert.equal(failure.message, 'invalid_response')
      assert.doesNotMatch(failure.message, /private upstream detail/)
      return true
    })
  }
  for (const state of ['succeeded', 'failed', 'canceled']) {
    fetch.mock.mockImplementation(async () => Response.json({ ...task, state }))
    assert.equal((await cancelCoreDownload('task-1')).state, state)
  }
  // A different task id is still rejected even when it is terminal.
  fetch.mock.mockImplementation(async () =>
    Response.json({ ...task, id: 'task-2', state: 'canceled' }),
  )
  await assert.rejects(cancelCoreDownload('task-1'), { kind: 'invalid_response' })
})

test('cancel keeps strict error mapping and never exposes upstream messages', async (t) => {
  const fetch = t.mock.method(globalThis, 'fetch')
  const cases = [
    [403, 'forbidden', 'forbidden'],
    [404, 'download_not_found', 'download_not_found'],
    [500, 'internal_error', 'internal_error'],
    [500, 'not_found', 'invalid_response'],
    [503, 'internal_error', 'invalid_response'],
  ]
  for (const [status, error, expected] of cases) {
    fetch.mock.mockImplementation(async () =>
      Response.json({ error, message: 'private upstream detail' }, { status }),
    )
    await assert.rejects(cancelCoreDownload('task-1'), (failure) => {
      assert.ok(failure instanceof CoreDownloadError)
      assert.equal(failure.kind, expected)
      assert.equal(failure.message, expected)
      assert.doesNotMatch(failure.message, /private upstream detail/)
      return true
    })
  }
})

test('distinguishes invalid JSON, malformed payloads and network failures', async (t) => {
  const fetch = t.mock.method(globalThis, 'fetch')
  fetch.mock.mockImplementation(async () => new Response('<html>'))
  await assert.rejects(fetchCoreDownloads(), { kind: 'invalid_json' })

  fetch.mock.mockImplementation(async () => new Response('<html>', { status: 500 }))
  await assert.rejects(fetchCoreArtifacts(), { kind: 'invalid_json' })

  fetch.mock.mockImplementation(async () => Response.json(null))
  await assert.rejects(fetchCoreDownloads(), { kind: 'invalid_response' })

  fetch.mock.mockImplementation(async () => Response.json([], { status: 200 }))
  await assert.rejects(fetchCoreArtifacts(), { kind: 'invalid_response' })

  fetch.mock.mockImplementation(async () => new Response(null, { status: 204 }))
  await assert.rejects(fetchCoreDownloads(), { kind: 'invalid_json' })

  fetch.mock.mockImplementation(async () => {
    throw new TypeError('offline')
  })
  await assert.rejects(fetchCoreDownloads(), { kind: 'network' })
  await assert.rejects(createCoreDownload({ arch: 'amd64', version: 'v1.19.35' }), {
    kind: 'network',
  })
})

test('times out requests with a dedicated error kind', async (t) => {
  const deadline = new AbortController()
  t.mock.method(AbortSignal, 'timeout', () => deadline.signal)
  t.mock.method(globalThis, 'fetch', async (_, { signal }) => {
    return new Promise((_, reject) => {
      signal.addEventListener('abort', () => reject(signal.reason), { once: true })
    })
  })

  const pending = createCoreDownload({ arch: 'amd64', version: 'v1.19.35' })
  await Promise.resolve()
  deadline.abort()
  await assert.rejects(pending, (failure) => {
    assert.ok(failure instanceof CoreDownloadError)
    assert.equal(failure.kind, 'timeout')
    return true
  })
})

test('caller cancellation stays distinct from a timeout while reading the body', async (t) => {
  const deadline = new AbortController()
  t.mock.method(AbortSignal, 'timeout', () => deadline.signal)
  t.mock.method(globalThis, 'fetch', async (_, { signal }) => ({
    status: 200,
    json: () =>
      new Promise((_, reject) => {
        signal.throwIfAborted()
        signal.addEventListener('abort', () => reject(signal.reason), { once: true })
      }),
  }))

  const caller = new AbortController()
  const pending = fetchCoreDownloads(caller.signal)
  await Promise.resolve()
  caller.abort()
  await assert.rejects(pending, { name: 'AbortError' })
})

test('findCoreArtifact matches the exact version and architecture', () => {
  const otherArch = { ...artifact, arch: 'arm64' }
  assert.deepEqual(findCoreArtifact([otherArch, artifact], 'v1.19.35', 'amd64'), artifact)
  assert.equal(findCoreArtifact([otherArch], 'v1.19.35', 'amd64'), null)
  assert.equal(findCoreArtifact([], 'v1.19.35', 'amd64'), null)
})
