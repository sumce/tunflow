import assert from 'node:assert/strict'
import { test } from 'node:test'
import { CoreDownloadError } from '../src/lib/core-downloads.ts'
import {
  CoreDownloadsController,
  shouldPollCoreDownloads,
} from '../src/lib/core-downloads-controller.ts'

const flush = () => new Promise((resolve) => setImmediate(resolve))

function baseTask(patch = {}) {
  return {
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
    updatedAt: '2026-12-17T10:00:01Z',
    ...patch,
  }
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

function createTransport(impl = {}) {
  const calls = { list: 0, get: [], create: [], cancel: [], artifacts: 0 }
  return {
    calls,
    transport: {
      list: async (signal) => {
        calls.list += 1
        return impl.list ? impl.list(signal, calls.list) : { active: null, recent: [] }
      },
      get: async (id, signal) => {
        calls.get.push(id)
        if (!impl.get) return baseTask()
        return impl.get({ id, signal, count: calls.get.length })
      },
      create: async (request, signal) => {
        calls.create.push(request)
        if (!impl.create) throw new Error('unexpected create')
        return impl.create({ request, signal, count: calls.create.length })
      },
      cancel: async (id, signal) => {
        calls.cancel.push(id)
        if (!impl.cancel) throw new Error('unexpected cancel')
        return impl.cancel({ id, signal, count: calls.cancel.length })
      },
      artifacts: async (signal) => {
        calls.artifacts += 1
        return impl.artifacts ? impl.artifacts(signal, calls.artifacts) : []
      },
    },
  }
}

test('polling requires a visible page and an active task', () => {
  for (const activeState of ['resolving', 'downloading', 'verifying']) {
    assert.equal(shouldPollCoreDownloads({ visible: true, activeState }), true)
    assert.equal(shouldPollCoreDownloads({ visible: false, activeState }), false)
    assert.equal(shouldPollCoreDownloads({ visible: true, activeState, canceling: true }), false)
  }
  for (const activeState of ['succeeded', 'failed', 'canceled', null]) {
    assert.equal(shouldPollCoreDownloads({ visible: true, activeState }), false)
  }
})

test('activate restores tasks and artifacts without starting a download', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const active = baseTask({ id: 'active-1' })
  const failed = baseTask({
    id: 'old-1',
    state: 'failed',
    errorCode: 'checksum_mismatch',
    bytesDownloaded: 0,
  })
  const { transport, calls } = createTransport({
    list: () => ({ active, recent: [failed] }),
    get: () => active,
    artifacts: () => [artifact],
  })
  const controller = new CoreDownloadsController(transport, { pollIntervalMs: 1000 })
  controller.setVisible(true)
  await controller.activate()
  await flush()

  const snapshot = controller.getSnapshot()
  assert.equal(snapshot.initialized, true)
  assert.equal(snapshot.active.id, 'active-1')
  assert.deepEqual(snapshot.recent, [failed])
  assert.deepEqual(snapshot.artifacts, [artifact])
  assert.equal(snapshot.artifactsLoaded, true)
  assert.equal(snapshot.starting, null)
  assert.equal(calls.list, 1)
  assert.equal(calls.artifacts, 1)
  assert.equal(calls.create.length, 0)
  assert.equal(calls.get.length, 0)

  t.mock.timers.tick(1000)
  await flush()
  assert.equal(calls.get.length, 1)
  controller.setVisible(false)
  t.mock.timers.tick(5000)
  await flush()
  assert.equal(calls.get.length, 1)
  controller.deactivate()
})

test('polls only while a task is active and stops at a terminal state', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const downloading = baseTask({ id: 'task-1' })
  const succeeded = baseTask({
    id: 'task-1',
    state: 'succeeded',
    bytesDownloaded: 23_855_104,
  })
  let polls = 0
  const { transport, calls } = createTransport({
    list: () => ({ active: downloading, recent: [] }),
    get: () => {
      polls += 1
      return polls >= 3 ? succeeded : downloading
    },
    artifacts: () => [artifact],
  })
  const controller = new CoreDownloadsController(transport, { pollIntervalMs: 1000 })
  controller.setVisible(true)
  await controller.activate()
  await flush()
  assert.equal(calls.artifacts, 1)

  for (let index = 0; index < 3; index += 1) {
    t.mock.timers.tick(1000)
    await flush()
    if (index < 2) assert.equal(controller.getSnapshot().active.state, 'downloading')
  }

  assert.equal(polls, 3)
  const snapshot = controller.getSnapshot()
  assert.equal(snapshot.active, null)
  assert.equal(snapshot.recent[0].state, 'succeeded')
  assert.equal(calls.artifacts, 2)

  t.mock.timers.tick(10_000)
  await flush()
  assert.equal(polls, 3)
  controller.deactivate()
})

test('does not poll when only terminal tasks exist', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const recent = [baseTask({ id: 'old-1', state: 'failed', errorCode: 'disk_full' })]
  const { transport, calls } = createTransport({
    list: () => ({ active: null, recent }),
  })
  const controller = new CoreDownloadsController(transport)
  controller.setVisible(true)
  await controller.activate()
  await flush()

  t.mock.timers.tick(5000)
  await flush()
  assert.equal(calls.get.length, 0)
  controller.deactivate()
})

test('poll requests never overlap', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const downloading = baseTask({ id: 'task-1' })
  let resolvePoll
  const { transport, calls } = createTransport({
    list: () => ({ active: downloading, recent: [] }),
    get: () =>
      new Promise((resolve) => {
        resolvePoll = resolve
      }),
  })
  const controller = new CoreDownloadsController(transport, { pollIntervalMs: 1000 })
  controller.setVisible(true)
  await controller.activate()
  await flush()

  t.mock.timers.tick(1000)
  await flush()
  assert.equal(calls.get.length, 1)
  // While the first poll is still pending, no second request may be issued.
  t.mock.timers.tick(5000)
  await flush()
  assert.equal(calls.get.length, 1)

  resolvePoll(downloading)
  await flush()
  t.mock.timers.tick(1000)
  await flush()
  assert.equal(calls.get.length, 2)
  resolvePoll(downloading)
  await flush()
  controller.deactivate()
})

test('pauses while hidden and refreshes when visible again', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const downloading = baseTask({ id: 'task-1' })
  const { transport, calls } = createTransport({
    list: () => ({ active: downloading, recent: [] }),
    get: () => downloading,
  })
  const controller = new CoreDownloadsController(transport, { pollIntervalMs: 1000 })

  // Hidden at activation: neither tasks nor artifacts are requested.
  await controller.activate()
  await flush()
  assert.equal(calls.list, 0)
  assert.equal(calls.artifacts, 0)

  controller.setVisible(true)
  await flush()
  assert.equal(calls.list, 1)
  assert.equal(calls.artifacts, 1)
  t.mock.timers.tick(1000)
  await flush()
  assert.equal(calls.get.length, 1)

  controller.setVisible(false)
  t.mock.timers.tick(5000)
  await flush()
  assert.equal(calls.get.length, 1)

  controller.setVisible(true)
  await flush()
  assert.equal(calls.list, 2)
  assert.equal(calls.artifacts, 2)
  t.mock.timers.tick(1000)
  await flush()
  assert.equal(calls.get.length, 2)
  controller.deactivate()
})

test('start submits the selected target, shows the task and starts polling', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const active = baseTask({ id: 'new-task' })
  const { transport, calls } = createTransport({
    list: () => ({ active: null, recent: [] }),
    create: () => ({ task: active, created: true }),
    get: () => active,
  })
  const controller = new CoreDownloadsController(transport, { pollIntervalMs: 1000 })
  controller.setVisible(true)
  await controller.activate()
  await flush()
  assert.equal(calls.create.length, 0)

  await controller.start('amd64', 'v1.19.35')
  await flush()
  assert.deepEqual(calls.create, [{ arch: 'amd64', version: 'v1.19.35' }])
  const snapshot = controller.getSnapshot()
  assert.equal(snapshot.starting, null)
  assert.equal(snapshot.actionError, null)
  assert.equal(snapshot.active.id, 'new-task')

  t.mock.timers.tick(1000)
  await flush()
  assert.equal(calls.get.length, 1)
  controller.deactivate()
})

test('download_busy surfaces the error and refreshes the task list', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const other = baseTask({ id: 'other-task', arch: 'arm64' })
  const { transport, calls } = createTransport({
    list: (_signal, count) =>
      count === 1 ? { active: null, recent: [] } : { active: other, recent: [] },
    create: async () => {
      throw new CoreDownloadError('download_busy')
    },
    get: () => other,
  })
  const controller = new CoreDownloadsController(transport, { pollIntervalMs: 1000 })
  controller.setVisible(true)
  await controller.activate()
  await flush()

  await controller.start('arm64', 'v1.20.0')
  await flush()
  const snapshot = controller.getSnapshot()
  assert.equal(snapshot.actionError, 'download_busy')
  assert.equal(snapshot.active.id, 'other-task')
  assert.equal(snapshot.starting, null)
  assert.equal(calls.list, 2)
  assert.deepEqual(calls.create, [{ arch: 'arm64', version: 'v1.20.0' }])
  controller.deactivate()
})

test('retry re-submits the failed task version and arch', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const failed = baseTask({
    id: 'failed-1',
    version: 'v1.20.0',
    arch: 'arm64',
    state: 'failed',
    errorCode: 'interrupted',
  })
  const active = baseTask({ id: 'new-task', version: 'v1.20.0', arch: 'arm64' })
  const { transport, calls } = createTransport({
    list: () => ({ active: null, recent: [failed] }),
    create: () => ({ task: active, created: true }),
    get: () => active,
  })
  const controller = new CoreDownloadsController(transport, { pollIntervalMs: 1000 })
  controller.setVisible(true)
  await controller.activate()
  await flush()

  await controller.retry(failed)
  await flush()
  assert.deepEqual(calls.create, [{ arch: 'arm64', version: 'v1.20.0' }])
  assert.equal(controller.getSnapshot().active.id, 'new-task')
  controller.deactivate()
})

test('cancel waits for the terminal task and ignores duplicate submissions', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const downloading = baseTask({ id: 'task-1' })
  const canceled = baseTask({ id: 'task-1', state: 'canceled' })
  let resolveCancel
  const { transport, calls } = createTransport({
    list: () => ({ active: downloading, recent: [] }),
    get: () => downloading,
    cancel: () =>
      new Promise((resolve) => {
        resolveCancel = resolve
      }),
  })
  const controller = new CoreDownloadsController(transport, { pollIntervalMs: 1000 })
  controller.setVisible(true)
  await controller.activate()
  await flush()

  const first = controller.cancel('task-1')
  await controller.cancel('task-1')
  assert.equal(calls.cancel.length, 1)
  assert.equal(controller.getSnapshot().cancelingId, 'task-1')

  t.mock.timers.tick(5000)
  await flush()
  assert.equal(calls.get.length, 0)

  resolveCancel(canceled)
  await first
  await flush()
  const snapshot = controller.getSnapshot()
  assert.equal(snapshot.cancelingId, null)
  assert.equal(snapshot.active, null)
  assert.equal(snapshot.recent[0].state, 'canceled')
  assert.equal(snapshot.actionError, null)

  t.mock.timers.tick(5000)
  await flush()
  assert.equal(calls.get.length, 0)
  controller.deactivate()
})

test('cancel idempotently keeps an already succeeded task and refreshes artifacts', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const succeeded = baseTask({
    id: 'task-1',
    state: 'succeeded',
    bytesDownloaded: 23_855_104,
  })
  const { transport, calls } = createTransport({
    list: () => ({ active: succeeded, recent: [] }),
    cancel: () => succeeded,
    artifacts: () => [artifact],
  })
  const controller = new CoreDownloadsController(transport, { pollIntervalMs: 1000 })
  controller.setVisible(true)
  await controller.activate()
  await flush()
  assert.equal(calls.artifacts, 1)

  await controller.cancel('task-1')
  await flush()
  assert.equal(controller.getSnapshot().active, null)
  assert.equal(controller.getSnapshot().recent[0].state, 'succeeded')
  assert.equal(calls.artifacts, 2)
  controller.deactivate()
})

test('a stale poll response cannot resurrect a task after a newer list', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const downloading = baseTask({ id: 'task-1' })
  const canceled = baseTask({ id: 'task-1', state: 'canceled' })
  let resolvePoll
  const { transport, calls } = createTransport({
    list: (_signal, count) =>
      count === 1
        ? { active: downloading, recent: [] }
        : { active: null, recent: [canceled] },
    get: () =>
      new Promise((resolve) => {
        resolvePoll = resolve
      }),
  })
  const controller = new CoreDownloadsController(transport, { pollIntervalMs: 1000 })
  controller.setVisible(true)
  await controller.activate()
  await flush()

  t.mock.timers.tick(1000)
  await flush()
  assert.equal(calls.get.length, 1)

  await controller.refresh()
  await flush()
  assert.equal(controller.getSnapshot().active, null)
  assert.equal(controller.getSnapshot().recent[0].state, 'canceled')

  resolvePoll(downloading)
  await flush()
  assert.equal(controller.getSnapshot().active, null)
  controller.deactivate()
})

test('poll errors keep the last known progress and surface the error', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const downloading = baseTask({ id: 'task-1' })
  let fail = true
  const { transport, calls } = createTransport({
    list: () => ({ active: downloading, recent: [] }),
    get: () => {
      if (fail) {
        fail = false
        throw new CoreDownloadError('network')
      }
      return downloading
    },
  })
  const controller = new CoreDownloadsController(transport, { pollIntervalMs: 1000 })
  controller.setVisible(true)
  await controller.activate()
  await flush()

  t.mock.timers.tick(1000)
  await flush()
  let snapshot = controller.getSnapshot()
  assert.equal(snapshot.listError, 'network')
  assert.equal(snapshot.active.bytesDownloaded, downloading.bytesDownloaded)

  t.mock.timers.tick(1000)
  await flush()
  snapshot = controller.getSnapshot()
  assert.equal(snapshot.listError, null)
  assert.equal(calls.get.length, 2)
  controller.deactivate()
})

test('deactivate aborts in-flight polling and stops further requests', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const downloading = baseTask({ id: 'task-1' })
  let pollSignal = null
  let resolvePoll
  const { transport, calls } = createTransport({
    list: () => ({ active: downloading, recent: [] }),
    get: ({ signal }) => {
      pollSignal = signal
      return new Promise((resolve) => {
        resolvePoll = resolve
      })
    },
  })
  const controller = new CoreDownloadsController(transport, { pollIntervalMs: 1000 })
  controller.setVisible(true)
  await controller.activate()
  await flush()
  t.mock.timers.tick(1000)
  await flush()
  assert.ok(pollSignal)
  assert.equal(pollSignal.aborted, false)

  controller.deactivate()
  assert.equal(pollSignal.aborted, true)
  t.mock.timers.tick(5000)
  await flush()
  assert.equal(calls.get.length, 1)
  resolvePoll(downloading)
  await flush()
})

test('a failed cancel resyncs the task list and keeps polling a still-active task', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const downloading = baseTask({ id: 'task-1' })
  const { transport, calls } = createTransport({
    list: () => ({ active: downloading, recent: [] }),
    get: () => downloading,
    cancel: async () => {
      throw new CoreDownloadError('internal_error')
    },
  })
  const controller = new CoreDownloadsController(transport, { pollIntervalMs: 1000 })
  controller.setVisible(true)
  await controller.activate()
  await flush()
  assert.equal(calls.list, 1)

  await controller.cancel('task-1')
  await flush()
  const snapshot = controller.getSnapshot()
  assert.equal(snapshot.cancelingId, null)
  assert.equal(snapshot.actionError, 'internal_error')
  assert.equal(snapshot.active.id, 'task-1')
  assert.equal(snapshot.active.state, 'downloading')
  assert.equal(calls.list, 2)
  assert.equal(calls.cancel.length, 1)
  assert.equal(calls.get.length, 0)

  t.mock.timers.tick(1000)
  await flush()
  assert.equal(calls.get.length, 1)
  assert.equal(controller.getSnapshot().active.id, 'task-1')
  controller.deactivate()
})

test('a failed cancel followed by a terminal list stops polling and shows the final state', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const downloading = baseTask({ id: 'task-1' })
  const canceled = baseTask({ id: 'task-1', state: 'canceled' })
  const { transport, calls } = createTransport({
    list: (_signal, count) =>
      count === 1 ? { active: downloading, recent: [] } : { active: null, recent: [canceled] },
    get: () => downloading,
    cancel: async () => {
      throw new CoreDownloadError('internal_error')
    },
  })
  const controller = new CoreDownloadsController(transport, { pollIntervalMs: 1000 })
  controller.setVisible(true)
  await controller.activate()
  await flush()

  await controller.cancel('task-1')
  await flush()
  const snapshot = controller.getSnapshot()
  assert.equal(snapshot.cancelingId, null)
  assert.equal(snapshot.actionError, 'internal_error')
  assert.equal(snapshot.active, null)
  assert.equal(snapshot.recent[0].state, 'canceled')
  assert.equal(calls.list, 2)

  t.mock.timers.tick(10_000)
  await flush()
  assert.equal(calls.get.length, 0)
  controller.deactivate()
})

test('a non-terminal cancel response is rejected, resynced and reported', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const downloading = baseTask({ id: 'task-1' })
  const { transport, calls } = createTransport({
    list: () => ({ active: downloading, recent: [] }),
    get: () => downloading,
    // Simulates an inconsistent 200 that still carries the active task.
    cancel: () => downloading,
  })
  const controller = new CoreDownloadsController(transport, { pollIntervalMs: 1000 })
  controller.setVisible(true)
  await controller.activate()
  await flush()

  await controller.cancel('task-1')
  await flush()
  const snapshot = controller.getSnapshot()
  assert.equal(snapshot.cancelingId, null)
  assert.equal(snapshot.actionError, 'invalid_response')
  // The illegal response is not applied; the server list stays authoritative.
  assert.equal(snapshot.active.id, 'task-1')
  assert.equal(snapshot.active.state, 'downloading')
  assert.equal(calls.list, 2)
  assert.equal(calls.cancel.length, 1)

  t.mock.timers.tick(1000)
  await flush()
  assert.equal(calls.get.length, 1)
  controller.deactivate()
})

test('a failed resync after a failed cancel keeps the error and stops polling', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const downloading = baseTask({ id: 'task-1' })
  const { transport, calls } = createTransport({
    list: (_signal, count) => {
      if (count === 1) return { active: downloading, recent: [] }
      throw new CoreDownloadError('network')
    },
    get: () => downloading,
    cancel: async () => {
      throw new CoreDownloadError('internal_error')
    },
  })
  const controller = new CoreDownloadsController(transport, { pollIntervalMs: 1000 })
  controller.setVisible(true)
  await controller.activate()
  await flush()

  await controller.cancel('task-1')
  await flush()
  const snapshot = controller.getSnapshot()
  assert.equal(snapshot.cancelingId, null)
  assert.equal(snapshot.actionError, 'internal_error')
  assert.equal(snapshot.listError, 'network')
  // No optimistic terminal state: the last known progress is kept as-is.
  assert.equal(snapshot.active.id, 'task-1')
  assert.equal(snapshot.active.state, 'downloading')
  assert.equal(snapshot.recent.length, 0)
  assert.equal(calls.list, 2)

  t.mock.timers.tick(10_000)
  await flush()
  assert.equal(calls.get.length, 0)
  controller.deactivate()
})

test('cancel applies a failed terminal task and stops polling', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const downloading = baseTask({ id: 'task-1' })
  const failed = baseTask({ id: 'task-1', state: 'failed', errorCode: 'internal_error' })
  const { transport, calls } = createTransport({
    list: () => ({ active: downloading, recent: [] }),
    get: () => downloading,
    cancel: () => failed,
  })
  const controller = new CoreDownloadsController(transport, { pollIntervalMs: 1000 })
  controller.setVisible(true)
  await controller.activate()
  await flush()

  await controller.cancel('task-1')
  await flush()
  const snapshot = controller.getSnapshot()
  assert.equal(snapshot.actionError, null)
  assert.equal(snapshot.active, null)
  assert.equal(snapshot.recent[0].state, 'failed')
  assert.equal(snapshot.recent[0].errorCode, 'internal_error')
  assert.equal(calls.list, 1)

  t.mock.timers.tick(5000)
  await flush()
  assert.equal(calls.get.length, 0)
  controller.deactivate()
})

test('a stale poll cannot resurrect a task after a failed cancel resync', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const downloading = baseTask({ id: 'task-1' })
  const canceled = baseTask({ id: 'task-1', state: 'canceled' })
  let resolvePoll
  const { transport, calls } = createTransport({
    list: (_signal, count) =>
      count === 1 ? { active: downloading, recent: [] } : { active: null, recent: [canceled] },
    get: () =>
      new Promise((resolve) => {
        resolvePoll = resolve
      }),
    cancel: async () => {
      throw new CoreDownloadError('internal_error')
    },
  })
  const controller = new CoreDownloadsController(transport, { pollIntervalMs: 1000 })
  controller.setVisible(true)
  await controller.activate()
  await flush()

  t.mock.timers.tick(1000)
  await flush()
  assert.equal(calls.get.length, 1)

  await controller.cancel('task-1')
  await flush()
  assert.equal(controller.getSnapshot().active, null)
  assert.equal(controller.getSnapshot().recent[0].state, 'canceled')
  assert.equal(calls.list, 2)

  // The poll was in flight before the resync; its late answer must not win.
  resolvePoll(downloading)
  await flush()
  const snapshot = controller.getSnapshot()
  assert.equal(snapshot.active, null)
  assert.equal(snapshot.recent[0].state, 'canceled')

  t.mock.timers.tick(5000)
  await flush()
  assert.equal(calls.get.length, 1)
  controller.deactivate()
})

test('a late poll cannot restart polling after a failed cancel resync, and refresh recovers', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const downloading = baseTask({ id: 'task-1' })
  let resolvePoll
  const { transport, calls } = createTransport({
    list: (_signal, count) => {
      if (count === 2) throw new CoreDownloadError('network')
      return { active: downloading, recent: [] }
    },
    get: () =>
      new Promise((resolve) => {
        resolvePoll = resolve
      }),
    cancel: async () => {
      throw new CoreDownloadError('internal_error')
    },
  })
  const controller = new CoreDownloadsController(transport, { pollIntervalMs: 1000 })
  controller.setVisible(true)
  await controller.activate()
  await flush()

  t.mock.timers.tick(1000)
  await flush()
  assert.equal(calls.get.length, 1)

  await controller.cancel('task-1')
  await flush()
  const snapshot = controller.getSnapshot()
  assert.equal(snapshot.actionError, 'internal_error')
  assert.equal(snapshot.listError, 'network')
  assert.equal(snapshot.active.state, 'downloading')
  assert.equal(calls.list, 2)

  // The poll was started before the cancellation; its late finally block must
  // not restart polling for a task that may already have stopped.
  resolvePoll(downloading)
  await flush()
  t.mock.timers.tick(10_000)
  await flush()
  assert.equal(calls.get.length, 1)
  assert.equal(controller.getSnapshot().active.state, 'downloading')

  // A later authoritative list response resumes tracking.
  await controller.refresh()
  await flush()
  assert.equal(calls.list, 3)
  t.mock.timers.tick(1000)
  await flush()
  assert.equal(calls.get.length, 2)
  resolvePoll(downloading)
  await flush()
  controller.deactivate()
})
