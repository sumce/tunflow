export type InterfaceState = 'stopped' | 'running' | 'error'
export type InterfaceExitMode = 'socks5' | 'node' | 'policy'

export type VirtualInterface = {
  id: string
  name: string
  sourceIp: string
  logicalName?: string
  configuredIPv4?: string
  tunIPv4?: string
  tunIPv6?: string
  tunMTU?: number
  netifdProtocol?: 'tunflow' | 'none'
  revision?: number
  ruleCount?: number
  exitMode: InterfaceExitMode
  nodeId: string
  nodeName: string
  socks5Host: string
  socks5Port: number
  hasCredentials: boolean
  state: InterfaceState
  lastError: string
  coreVersion: string
  device: string
  createdAt: string
  updatedAt: string
}

export type CoreRuntimeStatus = {
  ready: boolean
  version: string
  arch: string
  running: boolean
  runningInterfaces: number
  runningVersion: string
}

export type DiagnosticStatus = 'ok' | 'failed' | 'skipped'
export type DiagnosticOverall = 'healthy' | 'degraded' | 'failed' | 'stopped'

export type InterfaceDiagnosticCheck = {
  id: string
  status: DiagnosticStatus
  message: string
  latencyMs?: number
}

export type InterfaceDiagnostics = {
  interfaceId: string
  state: InterfaceState
  overall: DiagnosticOverall
  checkedAt: string
  checks: InterfaceDiagnosticCheck[]
}

export type InterfaceInput = {
  tunIPv4?: string
  name: string
  sourceIp?: string
  /** Omitted on create means socks5; omitted on update keeps the current mode. */
  exitMode?: InterfaceExitMode
  nodeId?: string
  socks5Host?: string
  socks5Port?: number
  socks5Username?: string
  socks5Password?: string
}

export type InterfaceErrorKind =
  | 'isolation_change'
  | 'stale_policy'
  | 'invalid_tun_address'
  | 'tun_address_in_use'
  | 'native_not_ready'
  | 'invalid_policy'
  | 'invalid_request'
  | 'forbidden'
  | 'interface_not_found'
  | 'interface_exists'
  | 'node_not_found'
  | 'node_in_use'
  | 'core_not_prepared'
  | 'exit_unavailable'
  | 'apply_failed_restored'
  | 'rollback_failed'
  | 'internal_error'
  | 'network'
  | 'timeout'
  | 'invalid_response'
  | 'http'

export class InterfaceApiError extends Error {
  readonly kind: InterfaceErrorKind

  constructor(kind: InterfaceErrorKind) {
    super(`interface request failed: ${kind}`)
    this.name = 'InterfaceApiError'
    this.kind = kind
  }
}

const ERROR_BY_STATUS: Record<number, Partial<Record<string, InterfaceErrorKind>>> = {
  400: { invalid_request: 'invalid_request', invalid_tun_address: 'invalid_tun_address' },
  403: { forbidden: 'forbidden' },
  404: {
    interface_not_found: 'interface_not_found',
    node_not_found: 'node_not_found',
  },
  409: {
    isolation_change: 'isolation_change',
    stale_policy: 'stale_policy',
    invalid_policy: 'invalid_policy',
    native_not_ready: 'native_not_ready',
    tun_address_in_use: 'tun_address_in_use',
    interface_exists: 'interface_exists',
    node_in_use: 'node_in_use',
    core_not_prepared: 'core_not_prepared',
    exit_unavailable: 'exit_unavailable',
    apply_failed_restored: 'apply_failed_restored',
  },
  500: { internal_error: 'internal_error', rollback_failed: 'rollback_failed' },
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null
}

export function isVirtualInterface(value: unknown): value is VirtualInterface {
  if (!isRecord(value)) return false
  return (
    typeof value.id === 'string' &&
    typeof value.name === 'string' &&
    (value.configuredIPv4 === undefined || typeof value.configuredIPv4 === 'string') &&
    (value.tunIPv4 === undefined || typeof value.tunIPv4 === 'string') &&
    (value.tunIPv6 === undefined || typeof value.tunIPv6 === 'string') &&
    (value.tunMTU === undefined || typeof value.tunMTU === 'number') &&
    (value.netifdProtocol === undefined || value.netifdProtocol === 'tunflow' || value.netifdProtocol === 'none') &&
    typeof value.sourceIp === 'string' &&
    (value.exitMode === 'socks5' || value.exitMode === 'node' || value.exitMode === 'policy') &&
    typeof value.nodeId === 'string' &&
    typeof value.nodeName === 'string' &&
    typeof value.socks5Host === 'string' &&
    typeof value.socks5Port === 'number' &&
    typeof value.hasCredentials === 'boolean' &&
    (value.state === 'stopped' || value.state === 'running' || value.state === 'error') &&
    typeof value.lastError === 'string' &&
    typeof value.coreVersion === 'string' &&
    typeof value.device === 'string' &&
    typeof value.createdAt === 'string' &&
    typeof value.updatedAt === 'string'
  )
}

export function isCoreRuntimeStatus(value: unknown): value is CoreRuntimeStatus {
  return (
    isRecord(value) &&
    typeof value.ready === 'boolean' &&
    typeof value.version === 'string' &&
    typeof value.arch === 'string' &&
    typeof value.running === 'boolean' &&
    typeof value.runningInterfaces === 'number' &&
    Number.isSafeInteger(value.runningInterfaces) &&
    value.runningInterfaces >= 0 &&
    typeof value.runningVersion === 'string'
  )
}

export function isInterfaceDiagnostics(value: unknown): value is InterfaceDiagnostics {
  if (!isRecord(value)) return false
  const statuses = new Set(['ok', 'failed', 'skipped'])
  const overall = new Set(['healthy', 'degraded', 'failed', 'stopped'])
  return (
    typeof value.interfaceId === 'string' &&
    (value.state === 'stopped' || value.state === 'running' || value.state === 'error') &&
    typeof value.overall === 'string' &&
    overall.has(value.overall) &&
    typeof value.checkedAt === 'string' &&
    Array.isArray(value.checks) &&
    value.checks.every(
      (check) =>
        isRecord(check) &&
        typeof check.id === 'string' &&
        typeof check.status === 'string' &&
        statuses.has(check.status) &&
        typeof check.message === 'string' &&
        (check.latencyMs === undefined ||
          (typeof check.latencyMs === 'number' &&
            Number.isSafeInteger(check.latencyMs) &&
            check.latencyMs >= 0)),
    )
  )
}

export async function interfaceRequest<T>(
  path: string,
  init: RequestInit,
  validate: (value: unknown) => value is T,
  timeoutMs = 30_000,
  allowEmpty = false,
): Promise<T> {
  const controller = new AbortController()
  let timedOut = false
  const timer = globalThis.setTimeout(() => {
    timedOut = true
    controller.abort()
  }, timeoutMs)
  try {
    const method = init.method ?? 'GET'
    const headers = new Headers(init.headers)
    headers.set('Accept', 'application/json')
    if (method !== 'GET' && method !== 'HEAD') headers.set('Content-Type', 'application/json')
    const response = await fetch(path, {
      ...init,
      headers,
      cache: 'no-store',
      signal: controller.signal,
    })
    if (!response.ok) {
      let code = ''
      try {
        const payload: unknown = await response.json()
        if (isRecord(payload) && typeof payload.error === 'string') code = payload.error
      } catch {
        // The status mapping below still provides a bounded error kind.
      }
      const kind = ERROR_BY_STATUS[response.status]?.[code] ?? 'http'
      throw new InterfaceApiError(kind)
    }
    if (allowEmpty && response.status === 204) return undefined as T
    let payload: unknown
    try {
      payload = await response.json()
    } catch {
      throw new InterfaceApiError('invalid_response')
    }
    if (!validate(payload)) throw new InterfaceApiError('invalid_response')
    return payload
  } catch (error) {
    if (error instanceof InterfaceApiError) throw error
    if (timedOut) throw new InterfaceApiError('timeout')
    throw new InterfaceApiError('network')
  } finally {
    globalThis.clearTimeout(timer)
  }
}

function isInterfaceList(value: unknown): value is { interfaces: VirtualInterface[] } {
  return isRecord(value) && Array.isArray(value.interfaces) && value.interfaces.every(isVirtualInterface)
}

export function fetchInterfaces(): Promise<VirtualInterface[]> {
  return interfaceRequest(
    '/api/v1/interfaces',
    { method: 'GET' },
    (value): value is { interfaces: VirtualInterface[] } => isInterfaceList(value),
    15_000,
  ).then((value) => value.interfaces)
}

export function fetchCoreRuntime(): Promise<CoreRuntimeStatus> {
  return interfaceRequest('/api/v1/core/runtime', { method: 'GET' }, isCoreRuntimeStatus, 15_000)
}

export function prepareCore(version?: string): Promise<CoreRuntimeStatus> {
  const body = version ? JSON.stringify({ version }) : '{}'
  return interfaceRequest(
    '/api/v1/core/runtime/prepare',
    { method: 'POST', body },
    isCoreRuntimeStatus,
    120_000,
  )
}

export function createInterface(input: InterfaceInput): Promise<VirtualInterface> {
  return interfaceRequest(
    '/api/v1/interfaces',
    { method: 'POST', body: JSON.stringify(input) },
    isVirtualInterface,
  )
}

export function updateInterface(id: string, input: InterfaceInput): Promise<VirtualInterface> {
  return interfaceRequest(
    `/api/v1/interfaces/${encodeURIComponent(id)}`,
    { method: 'PUT', body: JSON.stringify(input) },
    isVirtualInterface,
    120_000,
  )
}

export function deleteInterface(id: string): Promise<void> {
  return interfaceRequest<void>(
    `/api/v1/interfaces/${encodeURIComponent(id)}`,
    { method: 'DELETE' },
    (_value): _value is void => true,
    15_000,
    true,
  )
}

export function startInterface(id: string): Promise<VirtualInterface> {
  return interfaceRequest(
    `/api/v1/interfaces/${encodeURIComponent(id)}/start`,
    { method: 'POST', body: '{}' },
    isVirtualInterface,
    120_000,
  )
}

export function stopInterface(id: string): Promise<VirtualInterface> {
  return interfaceRequest(
    `/api/v1/interfaces/${encodeURIComponent(id)}/stop`,
    { method: 'POST', body: '{}' },
    isVirtualInterface,
  )
}

export function restartInterface(id: string): Promise<VirtualInterface> {
  return interfaceRequest(
    `/api/v1/interfaces/${encodeURIComponent(id)}/restart`,
    { method: 'POST', body: '{}' },
    isVirtualInterface,
    120_000,
  )
}

export function diagnoseInterface(id: string): Promise<InterfaceDiagnostics> {
  return interfaceRequest(
    `/api/v1/interfaces/${encodeURIComponent(id)}/diagnostics`,
    { method: 'GET' },
    isInterfaceDiagnostics,
    45_000,
  )
}
