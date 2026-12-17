/**
 * Core archive download and artifact endpoints consumed by the WebUI.
 *
 * The controller contract (api/openapi.yaml) is validated strictly: every
 * response is checked for field presence, types, enum values and timestamps
 * before it reaches React state. Error bodies only contribute a stable error
 * code; the upstream message is never stored or displayed.
 */
import { isCoreVersion, type CoreArch } from './api.ts'

export type { CoreArch }

const CORE_DOWNLOADS_ENDPOINT = '/api/v1/core/downloads'
const CORE_ARTIFACTS_ENDPOINT = '/api/v1/core/artifacts'

const READ_TIMEOUT_MS = 15_000
// Creating a task resolves release metadata upstream; cancellation waits for
// the Controller to observe the terminal state before it replies.
const WRITE_TIMEOUT_MS = 30_000

// Only recognize a Controller error when both the code and HTTP status match.
const DOWNLOAD_ERROR_STATUS = {
  invalid_request: 400,
  forbidden: 403,
  download_busy: 409,
  download_not_found: 404,
  not_found: 404,
  internal_error: 500,
} as const

type KnownDownloadErrorCode = keyof typeof DOWNLOAD_ERROR_STATUS

export type CoreDownloadErrorKind =
  | KnownDownloadErrorCode
  | 'network'
  | 'timeout'
  | 'invalid_json'
  | 'invalid_response'
  | 'http'

export class CoreDownloadError extends Error {
  readonly kind: CoreDownloadErrorKind

  constructor(kind: CoreDownloadErrorKind) {
    // Never include the upstream error message.
    super(kind)
    this.name = 'CoreDownloadError'
    this.kind = kind
  }
}

const CORE_TASK_STATES = [
  'resolving',
  'downloading',
  'verifying',
  'succeeded',
  'failed',
  'canceled',
] as const

export type CoreDownloadState = (typeof CORE_TASK_STATES)[number]

export const CORE_TASK_ERROR_CODES = [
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
] as const

export type CoreTaskErrorCode = (typeof CORE_TASK_ERROR_CODES)[number]

export type CoreDownloadTask = {
  id: string
  version: string
  os: 'linux'
  arch: CoreArch
  assetName: string
  state: CoreDownloadState
  bytesDownloaded: number
  bytesTotal: number | null
  errorCode: CoreTaskErrorCode | null
  createdAt: string
  updatedAt: string
}

export type CoreDownloadList = {
  active: CoreDownloadTask | null
  recent: CoreDownloadTask[]
}

export type CoreArtifact = {
  version: string
  os: 'linux'
  arch: CoreArch
  assetName: string
  sizeBytes: number
  sha256: string
  downloadedAt: string
}

export type CoreDownloadRequest = {
  arch: CoreArch
  version: string
}

export type CreateCoreDownloadResult = {
  task: CoreDownloadTask
  /** True when the Controller accepted a new task (HTTP 202). */
  created: boolean
}

const ISO_DATE_TIME_PATTERN =
  /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})$/

export function isCoreDateTime(value: unknown): value is string {
  return (
    typeof value === 'string' &&
    ISO_DATE_TIME_PATTERN.test(value) &&
    !Number.isNaN(Date.parse(value))
  )
}

function isTaskId(value: unknown): value is string {
  return typeof value === 'string' && value.trim().length > 0
}

function isArch(value: unknown): value is CoreArch {
  return value === 'amd64' || value === 'arm64'
}

function isSafeAssetName(value: unknown, allowEmpty: boolean): value is string {
  if (typeof value !== 'string') return false
  if (value.length === 0) return allowEmpty
  return (
    value.trim().length > 0 &&
    !/[/\\\r\n]/.test(value) &&
    value !== '.' &&
    value !== '..'
  )
}

export function isCoreDownloadState(value: unknown): value is CoreDownloadState {
  return typeof value === 'string' && (CORE_TASK_STATES as readonly string[]).includes(value)
}

export function isCoreTaskErrorCode(value: unknown): value is CoreTaskErrorCode {
  return (
    typeof value === 'string' && (CORE_TASK_ERROR_CODES as readonly string[]).includes(value)
  )
}

export function isCoreTaskActiveState(state: CoreDownloadState): boolean {
  return state === 'resolving' || state === 'downloading' || state === 'verifying'
}

export function isCoreTaskTerminalState(state: CoreDownloadState): boolean {
  return state === 'succeeded' || state === 'failed' || state === 'canceled'
}

export function isCoreDownloadTask(value: unknown): value is CoreDownloadTask {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) return false
  const task = value as Record<string, unknown>
  return (
    isTaskId(task.id) &&
    isCoreVersion(task.version) &&
    task.os === 'linux' &&
    isArch(task.arch) &&
    isSafeAssetName(task.assetName, true) &&
    isCoreDownloadState(task.state) &&
    typeof task.bytesDownloaded === 'number' &&
    Number.isSafeInteger(task.bytesDownloaded) &&
    task.bytesDownloaded >= 0 &&
    (task.bytesTotal === null ||
      (typeof task.bytesTotal === 'number' &&
        Number.isSafeInteger(task.bytesTotal) &&
        task.bytesTotal >= 1)) &&
    (task.errorCode === null || isCoreTaskErrorCode(task.errorCode)) &&
    isCoreDateTime(task.createdAt) &&
    isCoreDateTime(task.updatedAt)
  )
}

export function isCoreDownloadList(value: unknown): value is CoreDownloadList {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) return false
  const list = value as Record<string, unknown>
  if (list.active !== null && !isCoreDownloadTask(list.active)) return false
  return (
    Array.isArray(list.recent) &&
    list.recent.length <= 20 &&
    list.recent.every((task) => isCoreDownloadTask(task))
  )
}

export function isCoreArtifact(value: unknown): value is CoreArtifact {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) return false
  const artifact = value as Record<string, unknown>
  return (
    isCoreVersion(artifact.version) &&
    artifact.os === 'linux' &&
    isArch(artifact.arch) &&
    isSafeAssetName(artifact.assetName, false) &&
    typeof artifact.sizeBytes === 'number' &&
    Number.isSafeInteger(artifact.sizeBytes) &&
    artifact.sizeBytes > 0 &&
    typeof artifact.sha256 === 'string' &&
    /^[0-9a-f]{64}$/.test(artifact.sha256) &&
    isCoreDateTime(artifact.downloadedAt)
  )
}

export function isCoreArtifactList(value: unknown): value is { artifacts: CoreArtifact[] } {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) return false
  const { artifacts } = value as Record<string, unknown>
  return Array.isArray(artifacts) && artifacts.every((artifact) => isCoreArtifact(artifact))
}

export function findCoreArtifact(
  artifacts: readonly CoreArtifact[],
  version: string,
  arch: CoreArch,
): CoreArtifact | null {
  return artifacts.find((artifact) => artifact.version === version && artifact.arch === arch) ?? null
}

function downloadErrorKind(status: number, body: unknown): CoreDownloadErrorKind {
  if (typeof body !== 'object' || body === null || Array.isArray(body)) return 'invalid_response'
  const { error, message } = body as Record<string, unknown>
  if (typeof error !== 'string' || typeof message !== 'string') return 'invalid_response'
  if (!Object.hasOwn(DOWNLOAD_ERROR_STATUS, error)) return 'http'
  const code = error as KnownDownloadErrorCode
  return DOWNLOAD_ERROR_STATUS[code] === status ? code : 'invalid_response'
}

type CoreDownloadRequestSpec = {
  method: 'GET' | 'POST'
  write: boolean
  body?: string
  timeoutMs: number
}

async function requestCoreJson(
  path: string,
  spec: CoreDownloadRequestSpec,
  signal?: AbortSignal,
): Promise<{ status: number; body: unknown }> {
  const timeout = AbortSignal.timeout(spec.timeoutMs)
  const requestSignal = signal ? AbortSignal.any([signal, timeout]) : timeout
  try {
    const init: RequestInit = {
      method: spec.method,
      headers: spec.write
        ? { Accept: 'application/json', 'Content-Type': 'application/json' }
        : { Accept: 'application/json' },
      cache: 'no-store',
      signal: requestSignal,
    }
    if (spec.body !== undefined) init.body = spec.body
    const response = await fetch(path, init)
    const body: unknown = await response.json()
    return { status: response.status, body }
  } catch (error) {
    if (signal?.aborted) throw error
    if (timeout.aborted) throw new CoreDownloadError('timeout')
    if (error instanceof CoreDownloadError) throw error
    if (error instanceof SyntaxError) throw new CoreDownloadError('invalid_json')
    throw new CoreDownloadError('network')
  }
}

/**
 * Starts (or reuses) a download for the exact stable release version shown to
 * the user. Only `arch` and `version` are sent; clients never supply a URL,
 * file name or digest.
 */
export async function createCoreDownload(
  request: CoreDownloadRequest,
  signal?: AbortSignal,
): Promise<CreateCoreDownloadResult> {
  const { arch, version } = request
  if (!isArch(arch) || !isCoreVersion(version)) throw new CoreDownloadError('invalid_request')
  const { status, body } = await requestCoreJson(
    CORE_DOWNLOADS_ENDPOINT,
    {
      method: 'POST',
      write: true,
      body: JSON.stringify({ arch, version }),
      timeoutMs: WRITE_TIMEOUT_MS,
    },
    signal,
  )
  if (status !== 200 && status !== 202) {
    throw new CoreDownloadError(downloadErrorKind(status, body))
  }
  if (
    !isCoreDownloadTask(body) ||
    body.version !== version ||
    body.arch !== arch ||
    body.os !== 'linux'
  ) {
    throw new CoreDownloadError('invalid_response')
  }
  return { task: body, created: status === 202 }
}

export async function fetchCoreDownloads(signal?: AbortSignal): Promise<CoreDownloadList> {
  const { status, body } = await requestCoreJson(
    CORE_DOWNLOADS_ENDPOINT,
    { method: 'GET', write: false, timeoutMs: READ_TIMEOUT_MS },
    signal,
  )
  if (status !== 200) throw new CoreDownloadError(downloadErrorKind(status, body))
  if (!isCoreDownloadList(body)) throw new CoreDownloadError('invalid_response')
  return body
}

export async function fetchCoreDownload(
  id: string,
  signal?: AbortSignal,
): Promise<CoreDownloadTask> {
  if (!isTaskId(id)) throw new CoreDownloadError('invalid_request')
  const { status, body } = await requestCoreJson(
    `${CORE_DOWNLOADS_ENDPOINT}/${encodeURIComponent(id)}`,
    { method: 'GET', write: false, timeoutMs: READ_TIMEOUT_MS },
    signal,
  )
  if (status !== 200) throw new CoreDownloadError(downloadErrorKind(status, body))
  if (!isCoreDownloadTask(body) || body.id !== id) {
    throw new CoreDownloadError('invalid_response')
  }
  return body
}

/**
 * Cancels a task. The Controller replies only after the task is terminal; a
 * 200 that still carries an active state is rejected as `invalid_response`.
 */
export async function cancelCoreDownload(
  id: string,
  signal?: AbortSignal,
): Promise<CoreDownloadTask> {
  if (!isTaskId(id)) throw new CoreDownloadError('invalid_request')
  const { status, body } = await requestCoreJson(
    `${CORE_DOWNLOADS_ENDPOINT}/${encodeURIComponent(id)}/cancel`,
    { method: 'POST', write: true, timeoutMs: WRITE_TIMEOUT_MS },
    signal,
  )
  if (status !== 200) throw new CoreDownloadError(downloadErrorKind(status, body))
  // The Controller replies only after the task reached a terminal state; a
  // 200 carrying an active task is an inconsistent response, not a success.
  if (!isCoreDownloadTask(body) || body.id !== id || !isCoreTaskTerminalState(body.state)) {
    throw new CoreDownloadError('invalid_response')
  }
  return body
}

export async function fetchCoreArtifacts(signal?: AbortSignal): Promise<CoreArtifact[]> {
  const { status, body } = await requestCoreJson(
    CORE_ARTIFACTS_ENDPOINT,
    { method: 'GET', write: false, timeoutMs: READ_TIMEOUT_MS },
    signal,
  )
  if (status !== 200) throw new CoreDownloadError(downloadErrorKind(status, body))
  if (!isCoreArtifactList(body)) throw new CoreDownloadError('invalid_response')
  return body.artifacts
}
