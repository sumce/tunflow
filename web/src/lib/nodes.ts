/**
 * Node endpoints consumed by the WebUI.
 *
 * The Controller never returns node credentials or protocol configuration.
 * Only a new manual node's typed input is sent, and response records are
 * validated field by field before they reach React state. Error bodies only
 * contribute a stable error code; upstream messages are never displayed.
 */

export type NodeSourceKind = 'subscription' | 'manual'

export type NodeSource = {
  kind: NodeSourceKind
  subscriptionId: string
  subscriptionName: string
  originName: string
}

export type ProxyNode = {
  id: string
  name: string
  type: string
  server: string
  port: number
  sources: NodeSource[]
  manual: boolean
  detached: boolean
  createdAt: string
  updatedAt: string
}

export type CreateNodeInput = {
  name: string
  type: string
  server: string
  port: number
  config: Record<string, unknown>
}

export type NodeDelayResult = {
  nodeId: string
  delayMs: number
  testedAt: string
}

const NODES_ENDPOINT = '/api/v1/nodes'

const READ_TIMEOUT_MS = 15_000
const WRITE_TIMEOUT_MS = 30_000
const DELETE_TIMEOUT_MS = 15_000
// A real Mihomo proxy delay check can wait on the upstream node.
const DELAY_TIMEOUT_MS = 30_000

// Only recognize a Controller error when both the code and HTTP status match.
const NODE_ERROR_STATUS = {
  invalid_request: 400,
  forbidden: 403,
  not_found: 404,
  node_not_found: 404,
  node_in_use: 409,
  node_managed: 409,
  core_not_prepared: 409,
  internal_error: 500,
  delay_timeout: 504,
  delay_unavailable: 502,
  delay_failed: 502,
} as const

type KnownNodeErrorCode = keyof typeof NODE_ERROR_STATUS

export type NodeErrorKind =
  | KnownNodeErrorCode
  | 'network'
  | 'timeout'
  | 'invalid_json'
  | 'invalid_response'
  | 'http'

export class NodeApiError extends Error {
  readonly kind: NodeErrorKind

  constructor(kind: NodeErrorKind) {
    // Never include an upstream error message.
    super(kind)
    this.name = 'NodeApiError'
    this.kind = kind
  }
}

const ISO_DATE_TIME_PATTERN =
  /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})$/

const RESERVED_CONFIG_KEYS = ['name', 'type', 'server', 'port', '__proto__'] as const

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

function isPort(value: unknown): value is number {
  return typeof value === 'number' && Number.isSafeInteger(value) && value >= 1 && value <= 65535
}

function isSourceKind(value: unknown): value is NodeSourceKind {
  return value === 'subscription' || value === 'manual'
}

export function isNodeSource(value: unknown): value is NodeSource {
  if (!isRecord(value)) return false
  if (!isSourceKind(value.kind)) return false
  if (
    typeof value.subscriptionId !== 'string' ||
    typeof value.subscriptionName !== 'string' ||
    typeof value.originName !== 'string'
  ) {
    return false
  }
  if (value.kind === 'subscription') {
    return value.subscriptionId.trim().length > 0 && value.subscriptionName.trim().length > 0
  }
  return true
}

export function isProxyNode(value: unknown): value is ProxyNode {
  if (!isRecord(value)) return false
  return (
    isId(value.id) &&
    isNonEmptyText(value.name) &&
    isNonEmptyText(value.type) &&
    isNonEmptyText(value.server) &&
    !/\s/.test(value.server) &&
    isPort(value.port) &&
    Array.isArray(value.sources) &&
    value.sources.every((source) => isNodeSource(source)) &&
    typeof value.manual === 'boolean' &&
    typeof value.detached === 'boolean' &&
    isIsoDateTime(value.createdAt) &&
    isIsoDateTime(value.updatedAt)
  )
}

export function isNodeList(value: unknown): value is { nodes: ProxyNode[] } {
  return (
    isRecord(value) &&
    Array.isArray(value.nodes) &&
    value.nodes.every((node) => isProxyNode(node))
  )
}

export function isNodeDelayResult(value: unknown): value is NodeDelayResult {
  return (
    isRecord(value) &&
    isId(value.nodeId) &&
    typeof value.delayMs === 'number' &&
    Number.isSafeInteger(value.delayMs) &&
    value.delayMs >= 0 &&
    isIsoDateTime(value.testedAt)
  )
}

/** True when the node has at least one manual source, all manual. */
export function isDeletableNode(node: Pick<ProxyNode, 'manual' | 'sources'>): boolean {
  return (
    node.manual &&
    node.sources.length > 0 &&
    node.sources.every((source) => source.kind === 'manual')
  )
}

function normalizeName(value: unknown): string {
  if (!isNonEmptyText(value)) throw new NodeApiError('invalid_request')
  return value.trim()
}

function normalizeType(value: unknown): string {
  if (typeof value !== 'string') throw new NodeApiError('invalid_request')
  const candidate = value.trim()
  if (!/^[a-z0-9][a-z0-9-]{0,31}$/.test(candidate)) throw new NodeApiError('invalid_request')
  return candidate
}

function normalizeServer(value: unknown): string {
  if (!isNonEmptyText(value)) throw new NodeApiError('invalid_request')
  const server = value.trim()
  if (/\s/.test(server)) throw new NodeApiError('invalid_request')
  return server
}

function normalizeConfig(value: unknown): Record<string, unknown> {
  if (!isRecord(value)) throw new NodeApiError('invalid_request')
  const config: Record<string, unknown> = {}
  for (const [key, entry] of Object.entries(value)) {
    if ((RESERVED_CONFIG_KEYS as readonly string[]).includes(key)) {
      throw new NodeApiError('invalid_request')
    }
    config[key] = entry
  }
  return config
}

function nodeErrorKind(status: number, body: unknown): NodeErrorKind {
  if (!isRecord(body)) return 'invalid_response'
  const { error, message } = body
  if (typeof error !== 'string' || typeof message !== 'string') return 'invalid_response'
  if (!Object.hasOwn(NODE_ERROR_STATUS, error)) return 'http'
  const code = error as KnownNodeErrorCode
  return NODE_ERROR_STATUS[code] === status ? code : 'invalid_response'
}

type RequestSpec = {
  method: 'GET' | 'POST' | 'DELETE'
  write: boolean
  body?: string
  timeoutMs: number
}

async function requestNodeJson(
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
      throw new NodeApiError('invalid_json')
    }
    return { status: response.status, body }
  } catch (error) {
    if (error instanceof NodeApiError) throw error
    if (signal?.aborted) throw error
    if (timedOut) throw new NodeApiError('timeout')
    throw new NodeApiError('network')
  } finally {
    globalThis.clearTimeout(timer)
    signal?.removeEventListener('abort', forwardAbort)
  }
}

export async function fetchNodes(signal?: AbortSignal): Promise<ProxyNode[]> {
  const { status, body } = await requestNodeJson(
    NODES_ENDPOINT,
    { method: 'GET', write: false, timeoutMs: READ_TIMEOUT_MS },
    signal,
  )
  if (status !== 200) throw new NodeApiError(nodeErrorKind(status, body))
  if (!isNodeList(body)) throw new NodeApiError('invalid_response')
  return body.nodes
}

export async function fetchNode(id: string, signal?: AbortSignal): Promise<ProxyNode> {
  if (!isId(id)) throw new NodeApiError('invalid_request')
  const { status, body } = await requestNodeJson(
    `${NODES_ENDPOINT}/${encodeURIComponent(id)}`,
    { method: 'GET', write: false, timeoutMs: READ_TIMEOUT_MS },
    signal,
  )
  if (status !== 200) throw new NodeApiError(nodeErrorKind(status, body))
  if (!isProxyNode(body) || body.id !== id) throw new NodeApiError('invalid_response')
  return body
}

/**
 * Adds a manual node. The Controller replies 201 for a new node, or 200 when
 * the same proxy configuration already existed and a manual source was added.
 */
export async function createNode(
  input: CreateNodeInput,
  signal?: AbortSignal,
): Promise<ProxyNode> {
  if (!isRecord(input)) throw new NodeApiError('invalid_request')
  const name = normalizeName(input.name)
  const type = normalizeType(input.type)
  const server = normalizeServer(input.server)
  if (!isPort(input.port)) throw new NodeApiError('invalid_request')
  const config = normalizeConfig(input.config)

  const { status, body } = await requestNodeJson(
    NODES_ENDPOINT,
    {
      method: 'POST',
      write: true,
      body: JSON.stringify({ name, type, server, port: input.port, config }),
      timeoutMs: WRITE_TIMEOUT_MS,
    },
    signal,
  )
  if (status !== 200 && status !== 201) {
    throw new NodeApiError(nodeErrorKind(status, body))
  }
  if (!isProxyNode(body)) throw new NodeApiError('invalid_response')
  return body
}

export async function deleteNode(id: string, signal?: AbortSignal): Promise<void> {
  if (!isId(id)) throw new NodeApiError('invalid_request')
  const { status, body } = await requestNodeJson(
    `${NODES_ENDPOINT}/${encodeURIComponent(id)}`,
    { method: 'DELETE', write: true, timeoutMs: DELETE_TIMEOUT_MS },
    signal,
  )
  if (status !== 204) throw new NodeApiError(nodeErrorKind(status, body))
}

/** Runs a real Mihomo proxy delay check through the Controller. */
export async function testNodeDelay(
  id: string,
  signal?: AbortSignal,
): Promise<NodeDelayResult> {
  if (!isId(id)) throw new NodeApiError('invalid_request')
  const { status, body } = await requestNodeJson(
    `${NODES_ENDPOINT}/${encodeURIComponent(id)}/delay`,
    { method: 'POST', write: true, body: '{}', timeoutMs: DELAY_TIMEOUT_MS },
    signal,
  )
  if (status !== 200) throw new NodeApiError(nodeErrorKind(status, body))
  if (!isNodeDelayResult(body) || body.nodeId !== id) {
    throw new NodeApiError('invalid_response')
  }
  return body
}
