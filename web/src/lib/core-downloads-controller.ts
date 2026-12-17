/**
 * Framework-agnostic state and polling for core download tasks.
 *
 * The controller is intentionally free of DOM and React dependencies so that
 * its polling, cancellation and stale-response behaviour can be tested with
 * `node --test`. The `useCoreDownloads` hook wires it to the page lifecycle
 * and to `visibilitychange`; it never polls while the page is hidden.
 */
import {
  CoreDownloadError,
  isCoreTaskActiveState,
  isCoreTaskTerminalState,
  type CoreArch,
  type CoreArtifact,
  type CoreDownloadErrorKind,
  type CoreDownloadList,
  type CoreDownloadRequest,
  type CoreDownloadState,
  type CoreDownloadTask,
  type CreateCoreDownloadResult,
} from './core-downloads.ts'

export const CORE_DOWNLOAD_POLL_INTERVAL_MS = 1000
const MAX_RECENT_TASKS = 20

export type CoreDownloadsTransport = {
  list: (signal?: AbortSignal) => Promise<CoreDownloadList>
  get: (id: string, signal?: AbortSignal) => Promise<CoreDownloadTask>
  create: (request: CoreDownloadRequest, signal?: AbortSignal) => Promise<CreateCoreDownloadResult>
  cancel: (id: string, signal?: AbortSignal) => Promise<CoreDownloadTask>
  artifacts: (signal?: AbortSignal) => Promise<CoreArtifact[]>
}

export type CoreDownloadsSnapshot = {
  /** True once the first task-list attempt has settled (successfully or not). */
  initialized: boolean
  /** True while a task-list request is in flight. */
  listLoading: boolean
  /** Error from the latest task-list or task-poll request; known tasks are kept. */
  listError: CoreDownloadErrorKind | null
  active: CoreDownloadTask | null
  recent: readonly CoreDownloadTask[]
  artifacts: readonly CoreArtifact[]
  artifactsLoaded: boolean
  artifactsError: CoreDownloadErrorKind | null
  /** Error from the latest start/retry/cancel action. */
  actionError: CoreDownloadErrorKind | null
  /** The request currently being submitted, used to disable duplicate actions. */
  starting: CoreDownloadRequest | null
  /** Task id whose cancellation request is in flight. */
  cancelingId: string | null
}

export type CoreDownloadsControllerOptions = {
  pollIntervalMs?: number
  maxRecent?: number
}

export type CorePollState = {
  visible: boolean
  activeState: CoreDownloadState | null
  canceling?: boolean
}

/** Polling is only useful while a task is active and the page is visible. */
export function shouldPollCoreDownloads({
  visible,
  activeState,
  canceling = false,
}: CorePollState): boolean {
  return visible && !canceling && activeState !== null && isCoreTaskActiveState(activeState)
}

const INITIAL_SNAPSHOT: CoreDownloadsSnapshot = {
  initialized: false,
  listLoading: false,
  listError: null,
  active: null,
  recent: [],
  artifacts: [],
  artifactsLoaded: false,
  artifactsError: null,
  actionError: null,
  starting: null,
  cancelingId: null,
}

function errorKind(error: unknown): CoreDownloadErrorKind {
  return error instanceof CoreDownloadError ? error.kind : 'network'
}

export class CoreDownloadsController {
  private readonly transport: CoreDownloadsTransport
  private readonly pollIntervalMs: number
  private readonly maxRecent: number

  private snapshot: CoreDownloadsSnapshot = INITIAL_SNAPSHOT
  private readonly listeners = new Set<() => void>()

  private activated = false
  private visible = false

  private listGeneration = 0
  private artifactGeneration = 0
  private pollGeneration = 0
  private startGeneration = 0
  private cancelGeneration = 0
  /** Bumped whenever a newer task state is applied, to reject stale lists. */
  private stateVersion = 0

  private listAbort: AbortController | null = null
  private artifactAbort: AbortController | null = null
  private pollAbort: AbortController | null = null
  private startAbort: AbortController | null = null
  private cancelAbort: AbortController | null = null

  private pollTimer: ReturnType<typeof setTimeout> | null = null
  private pollInFlight = false
  /**
   * True after a failed cancellation whose follow-up task-list resync also
   * failed (or could not run). The last known active task may already have
   * stopped, so polling stays paused until the next authoritative list
   * response or applied task state.
   */
  private pollingBlocked = false

  constructor(transport: CoreDownloadsTransport, options: CoreDownloadsControllerOptions = {}) {
    this.transport = transport
    this.pollIntervalMs = options.pollIntervalMs ?? CORE_DOWNLOAD_POLL_INTERVAL_MS
    this.maxRecent = options.maxRecent ?? MAX_RECENT_TASKS
  }

  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener)
    return () => {
      this.listeners.delete(listener)
    }
  }

  getSnapshot = (): CoreDownloadsSnapshot => this.snapshot

  /**
   * Restores the task list and artifacts. Called when the page becomes
   * visible/mounted; it never starts a download.
   */
  async activate(): Promise<void> {
    this.activated = true
    if (this.visible) await this.refresh()
  }

  /** Aborts every in-flight request and stops polling when the page unmounts. */
  deactivate(): void {
    this.activated = false
    this.listGeneration += 1
    this.artifactGeneration += 1
    this.pollGeneration += 1
    this.startGeneration += 1
    this.cancelGeneration += 1
    this.abortAll()
    this.stopPollTimer()
    if (
      this.snapshot.listLoading ||
      this.snapshot.starting !== null ||
      this.snapshot.cancelingId !== null
    ) {
      this.update({ listLoading: false, starting: null, cancelingId: null })
    }
  }

  setVisible(visible: boolean): void {
    if (this.visible === visible) return
    this.visible = visible
    if (!visible) {
      this.pausePolling()
      return
    }
    if (this.activated) void this.refresh()
  }

  async refresh(): Promise<void> {
    if (!this.activated || !this.visible) return
    await Promise.all([this.loadList(), this.loadArtifacts()])
  }

  async start(arch: CoreArch, version: string): Promise<void> {
    if (!this.activated || this.snapshot.starting !== null) return
    const generation = ++this.startGeneration
    const request: CoreDownloadRequest = { arch, version }
    this.startAbort?.abort()
    const controller = new AbortController()
    this.startAbort = controller
    this.update({ starting: request, actionError: null })
    try {
      const result = await this.transport.create(request, controller.signal)
      if (!this.activated || controller.signal.aborted || generation !== this.startGeneration) return
      // A new task result supersedes any poll response for an older task.
      this.pollGeneration += 1
      this.pollAbort?.abort()
      this.applyTask(result.task)
      this.update({ starting: null, actionError: null })
      if (result.task.state === 'succeeded') void this.loadArtifacts()
      this.syncPolling()
    } catch (error) {
      if (!this.activated || controller.signal.aborted || generation !== this.startGeneration) return
      const kind = errorKind(error)
      this.update({ starting: null, actionError: kind })
      if (kind === 'download_busy') {
        // Show the task that currently holds the download slot.
        await this.loadList()
      }
      this.syncPolling()
    } finally {
      if (this.startAbort === controller) this.startAbort = null
    }
  }

  async retry(task: Pick<CoreDownloadTask, 'arch' | 'version'>): Promise<void> {
    await this.start(task.arch, task.version)
  }

  async cancel(id: string): Promise<void> {
    if (!this.activated || this.snapshot.cancelingId !== null) return
    const generation = ++this.cancelGeneration
    this.cancelAbort?.abort()
    const controller = new AbortController()
    this.cancelAbort = controller
    // Pause polling until the Controller reports the terminal state.
    this.pausePolling()
    this.update({ cancelingId: id, actionError: null })
    try {
      const task = await this.transport.cancel(id, controller.signal)
      if (!this.activated || controller.signal.aborted || generation !== this.cancelGeneration) return
      if (task.id !== id || !isCoreTaskTerminalState(task.state)) {
        // A 200 that still carries an active task (or a different task) is an
        // inconsistent response. Never treat it as a successful cancellation;
        // drop it and let the server's task list state win.
        this.update({ cancelingId: null, actionError: 'invalid_response' })
        await this.resyncAfterCancel()
        return
      }
      this.applyTask(task)
      this.update({ cancelingId: null, actionError: null })
      if (task.state === 'succeeded') void this.loadArtifacts()
      this.syncPolling()
    } catch (error) {
      if (!this.activated || controller.signal.aborted || generation !== this.cancelGeneration) return
      this.update({ cancelingId: null, actionError: errorKind(error) })
      // The cancellation outcome is unknown: the task may have reached a
      // terminal state in the meantime, or it may still be running. Replace
      // local state with the Controller's authoritative task list.
      await this.resyncAfterCancel()
    } finally {
      if (this.cancelAbort === controller) this.cancelAbort = null
    }
  }

  /**
   * Replaces local task state with the Controller task list after a
   * cancellation could not be confirmed. A successful list response resumes
   * polling only when the server still reports an active task. If the resync
   * itself fails, polling stays paused so a task that may have already
   * stopped is not queried forever; the next manual or visibility refresh
   * can recover.
   */
  private async resyncAfterCancel(): Promise<void> {
    await this.loadList({ stopPollingOnFailure: true })
  }

  private update(patch: Partial<CoreDownloadsSnapshot>): void {
    this.snapshot = { ...this.snapshot, ...patch }
    for (const listener of this.listeners) listener()
  }

  private abortAll(): void {
    this.listAbort?.abort()
    this.listAbort = null
    this.artifactAbort?.abort()
    this.artifactAbort = null
    this.pollAbort?.abort()
    this.pollAbort = null
    this.startAbort?.abort()
    this.startAbort = null
    this.cancelAbort?.abort()
    this.cancelAbort = null
  }

  private applyTask(task: CoreDownloadTask): void {
    this.pollingBlocked = false
    this.stateVersion += 1
    if (isCoreTaskActiveState(task.state)) {
      this.update({
        active: task,
        recent: this.snapshot.recent.filter((item) => item.id !== task.id),
        listError: null,
      })
      return
    }
    const current = this.snapshot.active
    const keepActive = current !== null && current.id !== task.id ? current : null
    const recent = [task, ...this.snapshot.recent.filter((item) => item.id !== task.id)].slice(
      0,
      this.maxRecent,
    )
    this.update({ active: keepActive, recent, listError: null, actionError: null })
  }

  private async loadList(options: { stopPollingOnFailure?: boolean } = {}): Promise<void> {
    if (!this.activated || !this.visible) {
      if (options.stopPollingOnFailure) this.pollingBlocked = true
      return
    }
    const generation = ++this.listGeneration
    const version = this.stateVersion
    this.listAbort?.abort()
    const controller = new AbortController()
    this.listAbort = controller
    // A list response replaces task state, so stop/invalidate any poll first.
    this.pausePolling()
    this.update({ listLoading: true })
    try {
      const list = await this.transport.list(controller.signal)
      if (!this.activated || controller.signal.aborted || generation !== this.listGeneration) return
      if (version !== this.stateVersion) {
        // A newer start/cancel/poll result landed while the list was in flight.
        this.pollingBlocked = false
        this.update({ initialized: true, listLoading: false })
        this.syncPolling()
        return
      }
      this.pollGeneration += 1
      this.pollingBlocked = false
      this.update({
        initialized: true,
        listLoading: false,
        listError: null,
        active: list.active,
        recent: list.recent,
      })
      this.syncPolling()
    } catch (error) {
      if (!this.activated || controller.signal.aborted || generation !== this.listGeneration) return
      this.update({ initialized: true, listLoading: false, listError: errorKind(error) })
      if (options.stopPollingOnFailure) {
        this.pollingBlocked = true
      } else {
        this.syncPolling()
      }
    } finally {
      if (this.listAbort === controller) this.listAbort = null
    }
  }

  private async loadArtifacts(): Promise<void> {
    if (!this.activated || !this.visible) return
    const generation = ++this.artifactGeneration
    this.artifactAbort?.abort()
    const controller = new AbortController()
    this.artifactAbort = controller
    try {
      const artifacts = await this.transport.artifacts(controller.signal)
      if (!this.activated || controller.signal.aborted || generation !== this.artifactGeneration) return
      this.update({ artifacts, artifactsLoaded: true, artifactsError: null })
    } catch (error) {
      if (!this.activated || controller.signal.aborted || generation !== this.artifactGeneration) return
      this.update({ artifactsLoaded: true, artifactsError: errorKind(error) })
    } finally {
      if (this.artifactAbort === controller) this.artifactAbort = null
    }
  }

  private stopPollTimer(): void {
    if (this.pollTimer !== null) {
      clearTimeout(this.pollTimer)
      this.pollTimer = null
    }
  }

  /** Stops polling and invalidates any in-flight poll response. */
  private pausePolling(): void {
    this.pollGeneration += 1
    this.stopPollTimer()
    this.pollAbort?.abort()
    this.pollAbort = null
  }

  private syncPolling(delay = this.pollIntervalMs): void {
    this.stopPollTimer()
    if (!this.activated || this.pollInFlight || this.snapshot.listLoading || this.pollingBlocked)
      return
    const active = this.snapshot.active
    if (
      !shouldPollCoreDownloads({
        visible: this.visible,
        activeState: active?.state ?? null,
        canceling: this.snapshot.cancelingId !== null,
      })
    ) {
      return
    }
    this.pollTimer = setTimeout(() => {
      this.pollTimer = null
      void this.pollOnce()
    }, delay)
  }

  private async pollOnce(): Promise<void> {
    if (!this.activated || !this.visible || this.pollInFlight) return
    const active = this.snapshot.active
    if (
      active === null ||
      !isCoreTaskActiveState(active.state) ||
      this.snapshot.listLoading ||
      this.snapshot.cancelingId !== null
    ) {
      return
    }
    this.pollInFlight = true
    const generation = this.pollGeneration
    const controller = new AbortController()
    this.pollAbort = controller
    try {
      const task = await this.transport.get(active.id, controller.signal)
      if (!this.activated || controller.signal.aborted || generation !== this.pollGeneration) return
      if (this.snapshot.active?.id !== active.id || this.snapshot.cancelingId !== null) return
      this.applyTask(task)
      if (task.state === 'succeeded') void this.loadArtifacts()
    } catch (error) {
      if (!this.activated || controller.signal.aborted || generation !== this.pollGeneration) return
      // Keep the last known progress; only surface the error.
      this.update({ listError: errorKind(error) })
    } finally {
      if (this.pollAbort === controller) this.pollAbort = null
      this.pollInFlight = false
      this.syncPolling()
    }
  }
}
