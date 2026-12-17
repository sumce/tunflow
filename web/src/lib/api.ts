/** Read-only Controller endpoints consumed by the WebUI. */
export const HEALTH_ENDPOINT = '/api/v1/health'

const HEALTH_TIMEOUT_MS = 5000

/** Shape returned by GET /api/v1/health. */
export type HealthResponse = {
  status: string
  name: string
  version: string
  time: string
}

export type HealthRequestErrorKind = 'timeout' | 'network' | 'http' | 'invalid'

export class HealthRequestError extends Error {
  readonly kind: HealthRequestErrorKind
  readonly httpStatus?: number

  constructor(kind: HealthRequestErrorKind, httpStatus?: number) {
    super(`Health request failed: ${kind}${httpStatus ? ` (HTTP ${httpStatus})` : ''}`)
    this.name = 'HealthRequestError'
    this.kind = kind
    this.httpStatus = httpStatus
  }
}

export function isHealthResponse(value: unknown): value is HealthResponse {
  if (typeof value !== 'object' || value === null) return false
  const candidate = value as Record<string, unknown>
  return (
    typeof candidate.status === 'string' &&
    typeof candidate.name === 'string' &&
    typeof candidate.version === 'string' &&
    typeof candidate.time === 'string'
  )
}

/**
 * Requests the Controller health endpoint. The request is aborted after a
 * short timeout and can also be cancelled through the optional signal.
 */
export async function fetchHealth(signal?: AbortSignal): Promise<HealthResponse> {
  const controller = new AbortController()
  let timedOut = false
  const timer = window.setTimeout(() => {
    timedOut = true
    controller.abort()
  }, HEALTH_TIMEOUT_MS)

  const forwardAbort = () => controller.abort()
  if (signal) {
    if (signal.aborted) controller.abort()
    else signal.addEventListener('abort', forwardAbort, { once: true })
  }

  try {
    const response = await fetch(HEALTH_ENDPOINT, {
      method: 'GET',
      headers: { Accept: 'application/json' },
      cache: 'no-store',
      signal: controller.signal,
    })
    if (!response.ok) throw new HealthRequestError('http', response.status)

    let payload: unknown
    try {
      payload = await response.json()
    } catch {
      throw new HealthRequestError('invalid')
    }
    if (!isHealthResponse(payload)) throw new HealthRequestError('invalid')
    return payload
  } catch (error) {
    if (error instanceof HealthRequestError) throw error
    if (timedOut) throw new HealthRequestError('timeout')
    if (signal?.aborted) throw error
    throw new HealthRequestError('network')
  } finally {
    window.clearTimeout(timer)
    signal?.removeEventListener('abort', forwardAbort)
  }
}

const CORE_RELEASE_ENDPOINT = '/api/v1/core/releases/resolve'
const CORE_RELEASE_TIMEOUT_MS = 15_000
const CORE_VERSION_PATTERN = /^v(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$/

export type CoreArch = 'amd64' | 'arm64'
export type CoreReleaseQuery = { arch: CoreArch; version?: string }

export type CoreRelease = {
  version: string
  os: 'linux'
  arch: CoreArch
  assetName: string
  sizeBytes: number
  sha256: string
}

// Only recognize a Controller error when both the code and HTTP status match.
const RELEASE_ERRORS = {
  invalid_request: 400,
  not_found: 404,
  release_not_found: 404,
  asset_not_found: 422,
  rate_limited: 429,
  internal_error: 500,
  upstream_error: 502,
  invalid_metadata: 502,
  upstream_timeout: 504,
} as const

export type CoreReleaseErrorKind =
  | keyof typeof RELEASE_ERRORS
  | 'network'
  | 'timeout'
  | 'invalid_json'
  | 'invalid_response'
  | 'http'

export class CoreReleaseError extends Error {
  readonly kind: CoreReleaseErrorKind

  constructor(kind: CoreReleaseErrorKind) {
    super(kind)
    this.name = 'CoreReleaseError'
    this.kind = kind
  }
}

export function isCoreVersion(value: unknown): boolean {
  return typeof value === 'string' && CORE_VERSION_PATTERN.test(value)
}

function isCoreRelease(value: unknown, query: CoreReleaseQuery): value is CoreRelease {
  if (!value || typeof value !== 'object') return false
  const data = value as Record<string, unknown>
  return (
    isCoreVersion(data.version) &&
    (query.version === undefined || data.version === query.version) &&
    data.os === 'linux' &&
    data.arch === query.arch &&
    typeof data.assetName === 'string' &&
    data.assetName.trim().length > 0 &&
    !/[/\\\r\n]/.test(data.assetName) &&
    data.assetName !== '.' &&
    data.assetName !== '..' &&
    typeof data.sizeBytes === 'number' &&
    Number.isSafeInteger(data.sizeBytes) &&
    data.sizeBytes > 0 &&
    typeof data.sha256 === 'string' &&
    /^[0-9a-f]{64}$/.test(data.sha256)
  )
}

function releaseErrorKind(status: number, body: unknown): CoreReleaseErrorKind {
  if (!body || typeof body !== 'object') return 'invalid_response'
  const { error, message } = body as Record<string, unknown>
  if (typeof error !== 'string' || typeof message !== 'string') return 'invalid_response'
  if (!Object.hasOwn(RELEASE_ERRORS, error)) return 'http'
  const code = error as keyof typeof RELEASE_ERRORS
  return RELEASE_ERRORS[code] === status ? code : 'invalid_response'
}

/** Look up a published Linux asset. Never expose the upstream message to the UI. */
export async function resolveCoreRelease(
  query: CoreReleaseQuery,
  signal?: AbortSignal,
): Promise<CoreRelease> {
  const { arch, version } = query
  if (arch !== 'amd64' && arch !== 'arm64') throw new CoreReleaseError('invalid_request')
  const params = new URLSearchParams({ arch })
  if (version !== undefined) {
    if (!isCoreVersion(version)) throw new CoreReleaseError('invalid_request')
    params.set('version', version)
  }

  const timeout = AbortSignal.timeout(CORE_RELEASE_TIMEOUT_MS)
  const requestSignal = signal ? AbortSignal.any([signal, timeout]) : timeout
  try {
    const response = await fetch(`${CORE_RELEASE_ENDPOINT}?${params}`, {
      method: 'GET',
      headers: { Accept: 'application/json' },
      cache: 'no-store',
      signal: requestSignal,
    })
    const body: unknown = await response.json()
    if (response.status !== 200) throw new CoreReleaseError(releaseErrorKind(response.status, body))
    if (!isCoreRelease(body, query)) throw new CoreReleaseError('invalid_response')
    return body
  } catch (error) {
    if (signal?.aborted) throw error
    if (timeout.aborted) throw new CoreReleaseError('timeout')
    if (error instanceof CoreReleaseError) throw error
    if (error instanceof SyntaxError) throw new CoreReleaseError('invalid_json')
    throw new CoreReleaseError('network')
  }
}
