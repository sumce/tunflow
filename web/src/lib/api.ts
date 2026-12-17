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
