/** Asynchronous, real Mihomo delay and download-speed probe contracts. */

export type QualityKind = 'delay' | 'speed'
export type QualityState = 'queued' | 'running' | 'succeeded' | 'failed' | 'canceled'

export type QualityTask = {
  id: string
  nodeId: string
  kind: QualityKind
  state: QualityState
  progressBytes: number
  downloadBytesPerSecond: number
  latencyMs: number
  ttfbMs: number
  elapsedMs: number
  startedAt: string | null
  finishedAt: string | null
  createdAt: string
  updatedAt: string
  errorCode: string
}

export type QualityErrorKind =
  | 'invalid_request'
  | 'node_not_found'
  | 'task_not_found'
  | 'quality_unavailable'
  | 'forbidden'
  | 'network'
  | 'timeout'
  | 'invalid_json'
  | 'invalid_response'
  | 'http'

const ERROR_STATUS: Partial<Record<QualityErrorKind, number>> = {
  invalid_request: 400,
  forbidden: 403,
  node_not_found: 404,
  task_not_found: 404,
  quality_unavailable: 503,
}

export class QualityApiError extends Error {
  readonly kind: QualityErrorKind
  constructor(kind: QualityErrorKind) {
    super(kind)
    this.name = 'QualityApiError'
    this.kind = kind
  }
}

function record(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function isTime(value: unknown): value is string | null {
  return value === null || (typeof value === 'string' && !Number.isNaN(Date.parse(value)))
}

function isTask(value: unknown): value is QualityTask {
  if (!record(value)) return false
  return (
    typeof value.id === 'string' &&
    typeof value.nodeId === 'string' &&
    (value.kind === 'delay' || value.kind === 'speed') &&
    ['queued', 'running', 'succeeded', 'failed', 'canceled'].includes(String(value.state)) &&
    typeof value.progressBytes === 'number' &&
    typeof value.downloadBytesPerSecond === 'number' &&
    typeof value.latencyMs === 'number' &&
    typeof value.ttfbMs === 'number' &&
    typeof value.elapsedMs === 'number' &&
    isTime(value.startedAt) &&
    isTime(value.finishedAt) &&
    typeof value.createdAt === 'string' &&
    typeof value.updatedAt === 'string' &&
    typeof value.errorCode === 'string'
  )
}

function errorKind(status: number, body: unknown): QualityErrorKind {
  if (!record(body) || typeof body.error !== 'string' || typeof body.message !== 'string') return 'invalid_response'
  const code = body.error as QualityErrorKind
  if (ERROR_STATUS[code] === status) return code
  return 'http'
}

async function request(
  path: string,
  init: { method: 'GET' | 'POST'; body?: string; timeoutMs: number },
  signal?: AbortSignal,
): Promise<{ status: number; body: unknown }> {
  const timeout = AbortSignal.timeout(init.timeoutMs)
  const combined = signal ? AbortSignal.any([signal, timeout]) : timeout
  let response: Response
  try {
    response = await fetch(path, {
      method: init.method,
      headers: init.body === undefined ? { Accept: 'application/json' } : { Accept: 'application/json', 'Content-Type': 'application/json' },
      body: init.body,
      cache: 'no-store',
      signal: combined,
    })
  } catch {
    if (signal?.aborted) throw new QualityApiError('invalid_request')
    throw new QualityApiError(timeout.aborted ? 'timeout' : 'network')
  }
  let body: unknown
  try {
    body = await response.json()
  } catch {
    throw new QualityApiError('invalid_json')
  }
  return { status: response.status, body }
}

export async function startNodeTest(nodeId: string, kind: QualityKind, signal?: AbortSignal): Promise<{ task: QualityTask; created: boolean }> {
  if (!nodeId.trim()) throw new QualityApiError('invalid_request')
  const { status, body } = await request('/api/v1/node-tests', { method: 'POST', body: JSON.stringify({ nodeId, kind }), timeoutMs: 15_000 }, signal)
  if (status !== 200 && status !== 202) throw new QualityApiError(errorKind(status, body))
  if (!isTask(body)) throw new QualityApiError('invalid_response')
  return { task: body, created: status === 202 }
}

export async function startSpeedtest(nodeId: string, signal?: AbortSignal): Promise<{ task: QualityTask; created: boolean }> {
  if (!nodeId.trim()) throw new QualityApiError('invalid_request')
  const { status, body } = await request(`/api/v1/nodes/${encodeURIComponent(nodeId)}/speedtest`, { method: 'POST', body: '{}', timeoutMs: 15_000 }, signal)
  if (status !== 200 && status !== 202) throw new QualityApiError(errorKind(status, body))
  if (!isTask(body) || body.kind !== 'speed') throw new QualityApiError('invalid_response')
  return { task: body, created: status === 202 }
}

export async function fetchNodeTests(
  options: { nodeId?: string; kind?: QualityKind; limit?: number } = {},
  signal?: AbortSignal,
): Promise<QualityTask[]> {
  const query = new URLSearchParams()
  if (options.nodeId) query.set('nodeId', options.nodeId)
  if (options.kind) query.set('kind', options.kind)
  if (options.limit) query.set('limit', String(options.limit))
  const suffix = query.toString() ? `?${query.toString()}` : ''
  const { status, body } = await request(`/api/v1/node-tests${suffix}`, { method: 'GET', timeoutMs: 10_000 }, signal)
  if (status !== 200) throw new QualityApiError(errorKind(status, body))
  if (!record(body) || !Array.isArray(body.tasks) || !body.tasks.every(isTask)) throw new QualityApiError('invalid_response')
  return body.tasks
}

export async function fetchNodeTest(id: string, signal?: AbortSignal): Promise<QualityTask> {
  if (!id.trim()) throw new QualityApiError('invalid_request')
  const { status, body } = await request(`/api/v1/node-tests/${encodeURIComponent(id)}`, { method: 'GET', timeoutMs: 10_000 }, signal)
  if (status !== 200) throw new QualityApiError(errorKind(status, body))
  if (!isTask(body)) throw new QualityApiError('invalid_response')
  return body
}

export async function cancelNodeTest(id: string, signal?: AbortSignal): Promise<QualityTask> {
  if (!id.trim()) throw new QualityApiError('invalid_request')
  const { status, body } = await request(`/api/v1/node-tests/${encodeURIComponent(id)}/cancel`, { method: 'POST', body: '{}', timeoutMs: 15_000 }, signal)
  if (status !== 200 && status !== 202) throw new QualityApiError(errorKind(status, body))
  if (!isTask(body)) throw new QualityApiError('invalid_response')
  return body
}

export function isActiveQualityTask(task: QualityTask): boolean {
  return task.state === 'queued' || task.state === 'running'
}

/** Newest usable delay/speed result per node from a newest-first history. */
export function latestNodeQuality(tasks: QualityTask[]): Map<string, { delay?: QualityTask; speed?: QualityTask }> {
  const out = new Map<string, { delay?: QualityTask; speed?: QualityTask }>()
  for (const task of tasks) {
    if (isActiveQualityTask(task) || task.state === 'canceled') continue
    const item = out.get(task.nodeId) ?? {}
    if (task.kind === 'delay' && !item.delay) item.delay = task
    if (task.kind === 'speed' && !item.speed) item.speed = task
    out.set(task.nodeId, item)
  }
  return out
}
