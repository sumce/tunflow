/**
 * Subscription endpoints consumed by the WebUI.
 *
 * The Controller never returns raw subscription URLs or local YAML content, so
 * this module only deals with redacted records. Request bodies include either
 * a new URL or new YAML content, never a stored source. Responses are checked
 * field by field before they reach React state; error bodies only contribute a
 * stable error code and the upstream message is never exposed.
 */

export type SubscriptionKind = 'url' | 'yaml'
export type SubscriptionStatus = 'ok' | 'error' | 'never'

export type Subscription = {
  id: string
  name: string
  kind: SubscriptionKind
  sourceHost: string
  status: SubscriptionStatus
  lastError: string
  lastAttemptAt: string
  lastSuccessAt: string
  nodeCount: number
  skippedCount: number
  createdAt: string
  updatedAt: string
}

export type CreateSubscriptionInput = {
  name: string
  kind: SubscriptionKind
  url?: string
  content?: string
}

export type UpdateSubscriptionInput = {
  name?: string
  url?: string
  content?: string
}

const SUBSCRIPTIONS_ENDPOINT = '/api/v1/subscriptions'

// A manual refresh imports an upstream subscription; the Controller may need
// to fetch and parse a remote document before it can reply.
const READ_TIMEOUT_MS = 15_000
const IMPORT_TIMEOUT_MS = 60_000
const DELETE_TIMEOUT_MS = 15_000

// Only recognize a Controller error when both the code and HTTP status match.
const SUBSCRIPTION_ERROR_STATUS = {
  invalid_request: 400,
  forbidden: 403,
  subscription_not_found: 404,
  not_found: 404,
  subscription_in_use: 409,
  internal_error: 500,
  subscription_refresh_failed: 502,
} as const

type KnownSubscriptionErrorCode = keyof typeof SUBSCRIPTION_ERROR_STATUS

export type SubscriptionErrorKind =
  | KnownSubscriptionErrorCode
  | 'network'
  | 'timeout'
  | 'invalid_json'
  | 'invalid_response'
  | 'http'

export class SubscriptionApiError extends Error {
  readonly kind: SubscriptionErrorKind

  constructor(kind: SubscriptionErrorKind) {
    // Never include an upstream error message.
    super(kind)
    this.name = 'SubscriptionApiError'
    this.kind = kind
  }
}

const ISO_DATE_TIME_PATTERN =
  /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})$/

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function isId(value: unknown): value is string {
  return typeof value === 'string' && value.trim().length > 0
}

function isNonEmptyText(value: unknown): value is string {
  return typeof value === 'string' && value.trim().length > 0
}

function isIsoDateTime(value: unknown): value is string {
  return (
    typeof value === 'string' &&
    ISO_DATE_TIME_PATTERN.test(value) &&
    !Number.isNaN(Date.parse(value))
  )
}

function isDateTimeOrEmpty(value: unknown): value is string {
  return value === '' || isIsoDateTime(value)
}

function isNonNegativeInteger(value: unknown): value is number {
  return typeof value === 'number' && Number.isSafeInteger(value) && value >= 0
}

function isSourceKind(value: unknown): value is SubscriptionKind {
  return value === 'url' || value === 'yaml'
}

function isSubscriptionStatus(value: unknown): value is SubscriptionStatus {
  return value === 'ok' || value === 'error' || value === 'never'
}

/**
 * A URL source identifies its origin only by host: never by userinfo, path or
 * query. Local YAML sources have no host at all.
 */
export function isSourceHost(value: unknown, kind: SubscriptionKind): value is string {
  if (typeof value !== 'string') return false
  if (kind === 'yaml') return value === ''
  return value.length > 0 && !/[\s/?#@\\]/.test(value)
}

export function isSubscription(value: unknown): value is Subscription {
  if (!isRecord(value)) return false
  const { kind } = value
  if (!isSourceKind(kind)) return false
  return (
    isId(value.id) &&
    isNonEmptyText(value.name) &&
    isSourceHost(value.sourceHost, kind) &&
    isSubscriptionStatus(value.status) &&
    typeof value.lastError === 'string' &&
    isDateTimeOrEmpty(value.lastAttemptAt) &&
    isDateTimeOrEmpty(value.lastSuccessAt) &&
    isNonNegativeInteger(value.nodeCount) &&
    isNonNegativeInteger(value.skippedCount) &&
    isIsoDateTime(value.createdAt) &&
    isIsoDateTime(value.updatedAt)
  )
}

export function isSubscriptionList(value: unknown): value is { subscriptions: Subscription[] } {
  return (
    isRecord(value) &&
    Array.isArray(value.subscriptions) &&
    value.subscriptions.every((subscription) => isSubscription(subscription))
  )
}

/** True for an absolute HTTPS URL that can be stored as a subscription source. */
export function isSubscriptionUrl(value: unknown): value is string {
  if (typeof value !== 'string') return false
  const candidate = value.trim()
  if (candidate.length === 0) return false
  try {
    return new URL(candidate).protocol === 'https:'
  } catch {
    return false
  }
}

/**
 * A redacted source label safe for display. It never reconstructs the stored
 * URL beyond the scheme and host reported by the Controller.
 */
export function subscriptionSourcePreview(
  subscription: Pick<Subscription, 'kind' | 'sourceHost'>,
): string {
  if (subscription.kind !== 'url' || subscription.sourceHost.length === 0) return ''
  return `https://${subscription.sourceHost}/…`
}

function normalizeName(value: unknown): string {
  if (!isNonEmptyText(value)) throw new SubscriptionApiError('invalid_request')
  return value.trim()
}

function normalizeUrl(value: unknown): string {
  if (!isSubscriptionUrl(value)) throw new SubscriptionApiError('invalid_request')
  return value.trim()
}

function normalizeContent(value: unknown): string {
  if (!isNonEmptyText(value)) throw new SubscriptionApiError('invalid_request')
  return value
}

function subscriptionErrorKind(status: number, body: unknown): SubscriptionErrorKind {
  if (!isRecord(body)) return 'invalid_response'
  const { error, message } = body
  if (typeof error !== 'string' || typeof message !== 'string') return 'invalid_response'
  if (!Object.hasOwn(SUBSCRIPTION_ERROR_STATUS, error)) return 'http'
  const code = error as KnownSubscriptionErrorCode
  return SUBSCRIPTION_ERROR_STATUS[code] === status ? code : 'invalid_response'
}

type RequestSpec = {
  method: 'GET' | 'POST' | 'PUT' | 'DELETE'
  write: boolean
  body?: string
  timeoutMs: number
}

async function requestSubscriptionJson(
  path: string,
  spec: RequestSpec,
  signal?: AbortSignal,
): Promise<{ status: number; body: unknown }> {
  const controller = new AbortController()
  let timedOut = false
  const timer = globalThis.setTimeout(() => {
    timedOut = true
    controller.abort()
  }, spec.timeoutMs)

  const forwardAbort = () => controller.abort()
  if (signal) {
    if (signal.aborted) controller.abort()
    else signal.addEventListener('abort', forwardAbort, { once: true })
  }

  try {
    const headers: Record<string, string> = { Accept: 'application/json' }
    if (spec.write) headers['Content-Type'] = 'application/json'
    const init: RequestInit = {
      method: spec.method,
      headers,
      cache: 'no-store',
      signal: controller.signal,
    }
    if (spec.body !== undefined) init.body = spec.body

    const response = await fetch(path, init)
    if (response.status === 204) return { status: 204, body: null }

    let body: unknown
    try {
      body = await response.json()
    } catch (error) {
      if (signal?.aborted || timedOut) throw error
      throw new SubscriptionApiError('invalid_json')
    }
    return { status: response.status, body }
  } catch (error) {
    if (error instanceof SubscriptionApiError) throw error
    if (signal?.aborted) throw error
    if (timedOut) throw new SubscriptionApiError('timeout')
    throw new SubscriptionApiError('network')
  } finally {
    globalThis.clearTimeout(timer)
    signal?.removeEventListener('abort', forwardAbort)
  }
}

export async function fetchSubscriptions(signal?: AbortSignal): Promise<Subscription[]> {
  const { status, body } = await requestSubscriptionJson(
    SUBSCRIPTIONS_ENDPOINT,
    { method: 'GET', write: false, timeoutMs: READ_TIMEOUT_MS },
    signal,
  )
  if (status !== 200) throw new SubscriptionApiError(subscriptionErrorKind(status, body))
  if (!isSubscriptionList(body)) throw new SubscriptionApiError('invalid_response')
  return body.subscriptions
}

export async function fetchSubscription(
  id: string,
  signal?: AbortSignal,
): Promise<Subscription> {
  if (!isId(id)) throw new SubscriptionApiError('invalid_request')
  const { status, body } = await requestSubscriptionJson(
    `${SUBSCRIPTIONS_ENDPOINT}/${encodeURIComponent(id)}`,
    { method: 'GET', write: false, timeoutMs: READ_TIMEOUT_MS },
    signal,
  )
  if (status !== 200) throw new SubscriptionApiError(subscriptionErrorKind(status, body))
  if (!isSubscription(body) || body.id !== id) {
    throw new SubscriptionApiError('invalid_response')
  }
  return body
}

/**
 * Stores a new subscription and lets the Controller attempt its initial
 * import. The Controller replies 201 even when that first import fails; the
 * returned record carries status "error" and lastError in that case.
 */
export async function createSubscription(
  input: CreateSubscriptionInput,
  signal?: AbortSignal,
): Promise<Subscription> {
  if (!isRecord(input)) throw new SubscriptionApiError('invalid_request')
  const name = normalizeName(input.name)
  const kind = input.kind
  if (!isSourceKind(kind)) throw new SubscriptionApiError('invalid_request')

  const payload: Record<string, string> = { name, kind }
  if (kind === 'url') payload.url = normalizeUrl(input.url)
  else payload.content = normalizeContent(input.content)

  const { status, body } = await requestSubscriptionJson(
    SUBSCRIPTIONS_ENDPOINT,
    { method: 'POST', write: true, body: JSON.stringify(payload), timeoutMs: IMPORT_TIMEOUT_MS },
    signal,
  )
  if (status !== 201) throw new SubscriptionApiError(subscriptionErrorKind(status, body))
  if (!isSubscription(body) || body.kind !== kind) {
    throw new SubscriptionApiError('invalid_response')
  }
  return body
}

/**
 * Updates the name and optionally replaces the source. The kind cannot be
 * changed; only a non-empty replacement source is sent.
 */
export async function updateSubscription(
  id: string,
  input: UpdateSubscriptionInput,
  signal?: AbortSignal,
): Promise<Subscription> {
  if (!isId(id)) throw new SubscriptionApiError('invalid_request')
  if (!isRecord(input)) throw new SubscriptionApiError('invalid_request')

  const payload: Record<string, string> = {}
  if (input.name !== undefined) payload.name = normalizeName(input.name)
  if (input.url !== undefined) payload.url = normalizeUrl(input.url)
  if (input.content !== undefined) payload.content = normalizeContent(input.content)

  const hasUrl = Object.hasOwn(payload, 'url')
  const hasContent = Object.hasOwn(payload, 'content')
  if (Object.keys(payload).length === 0 || (hasUrl && hasContent)) {
    throw new SubscriptionApiError('invalid_request')
  }

  const { status, body } = await requestSubscriptionJson(
    `${SUBSCRIPTIONS_ENDPOINT}/${encodeURIComponent(id)}`,
    { method: 'PUT', write: true, body: JSON.stringify(payload), timeoutMs: IMPORT_TIMEOUT_MS },
    signal,
  )
  if (status !== 200) throw new SubscriptionApiError(subscriptionErrorKind(status, body))
  if (!isSubscription(body) || body.id !== id) {
    throw new SubscriptionApiError('invalid_response')
  }
  return body
}

export async function deleteSubscription(id: string, signal?: AbortSignal): Promise<void> {
  if (!isId(id)) throw new SubscriptionApiError('invalid_request')
  const { status, body } = await requestSubscriptionJson(
    `${SUBSCRIPTIONS_ENDPOINT}/${encodeURIComponent(id)}`,
    { method: 'DELETE', write: true, timeoutMs: DELETE_TIMEOUT_MS },
    signal,
  )
  if (status !== 204) throw new SubscriptionApiError(subscriptionErrorKind(status, body))
}

/**
 * Re-imports a subscription. A fetch or parse failure replies 502 with
 * `subscription_refresh_failed` while keeping the previous nodes; callers must
 * reload the list so the updated error state becomes visible.
 */
export async function refreshSubscription(
  id: string,
  signal?: AbortSignal,
): Promise<Subscription> {
  if (!isId(id)) throw new SubscriptionApiError('invalid_request')
  const { status, body } = await requestSubscriptionJson(
    `${SUBSCRIPTIONS_ENDPOINT}/${encodeURIComponent(id)}/refresh`,
    { method: 'POST', write: true, body: '{}', timeoutMs: IMPORT_TIMEOUT_MS },
    signal,
  )
  if (status !== 200) throw new SubscriptionApiError(subscriptionErrorKind(status, body))
  if (!isSubscription(body) || body.id !== id) {
    throw new SubscriptionApiError('invalid_response')
  }
  return body
}
