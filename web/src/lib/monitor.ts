import type { VirtualInterface } from './interfaces'

export const DASHBOARD_RANGES = ['1m', '5m', '1h', '24h'] as const
export type DashboardRange = (typeof DASHBOARD_RANGES)[number]

export type InterfaceActivity = {
  open: number
  tcp: number
  udp: number
  rules: Record<string, number>
}

export type DashboardSummary = {
  uploadBytesPerSec: number | null
  downloadBytesPerSec: number | null
  todayUploadBytes: number
  todayDownloadBytes: number
  totalUploadBytes: number
  totalDownloadBytes: number
  connections: number | null
  activeInterfaces: number
  totalInterfaces: number
  availableNodes: number | null
  abnormalNodes: number | null
  untestedNodes: number | null
}

export type RatePoint = {
  at: number
  uploadBytesPerSec: number
  downloadBytesPerSec: number
}

export type DashboardInterface = VirtualInterface & {
  uploadBytesPerSec: number | null
  downloadBytesPerSec: number | null
  connections: InterfaceActivity | null
  uptimeSeconds?: number
  runningSince?: string
  currentExit?: string
  currentExitId?: string
}

export type DashboardEvent = {
  id: string
  at: string
  type: string
  severity: 'info' | 'warning' | 'error' | string
  targetKind: string
  targetId?: string
  targetName?: string
  code?: string
}

export type HostStatus = {
  available: boolean
  hostname?: string
  osName?: string
  kernelVersion?: string
  arch?: string
  uptimeSeconds?: number
  cpuPercent?: number
  cpuCount?: number
  memoryTotalBytes?: number
  memoryUsedBytes?: number
  memoryAvailableBytes?: number
  memoryPercent?: number
  load1?: number
}

export type ControllerStatus = {
  startedAt: string
  uptimeSeconds: number
  goVersion: string
  goroutines: number
  allocBytes: number
  sysBytes: number
}

export type MihomoStatus = {
  available: boolean
  ready: boolean
  version?: string
  running: boolean
  runningInterfaces: number
  runningVersion?: string
}

export type NetifdStatus = {
  probed: boolean
  loaded: boolean
  compatibilityMode: boolean
}

export type SystemStatus = {
  collectedAt: string
  host: HostStatus
  controller: ControllerStatus
  mihomo: MihomoStatus
  netifd: NetifdStatus
}

export type Coverage = { from?: string; to?: string; partial: boolean }

export type TrafficSeries = {
  interfaceId: string
  range: DashboardRange
  points: RatePoint[]
  coverage: Coverage
}

export type DashboardResponse = {
  generatedAt: string
  range: DashboardRange
  summary: DashboardSummary
  traffic: TrafficSeries
  interfaces: DashboardInterface[]
  system: SystemStatus
  events: DashboardEvent[]
}

export type SystemInfo = {
  name: string
  version: string
  packageRevision?: string
  webUIVersion?: string
  commit?: string
  buildTime?: string
  goVersion: string
  os: string
  arch: string
  webUIEmbedded: boolean
  webUISource: string
}

export type DashboardErrorKind = 'timeout' | 'network' | 'http' | 'invalid' | 'aborted'

export class DashboardRequestError extends Error {
  readonly kind: DashboardErrorKind
  readonly status?: number
  constructor(kind: DashboardErrorKind, status?: number) {
    super(`Dashboard request failed: ${kind}${status ? ` (${status})` : ''}`)
    this.name = 'DashboardRequestError'
    this.kind = kind
    this.status = status
  }
}

function record(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function numberOrNull(value: unknown): value is number | null {
  return value === null || (typeof value === 'number' && Number.isFinite(value))
}

function finite(value: unknown): value is number {
  return typeof value === 'number' && Number.isFinite(value)
}

function optString(value: unknown): value is string | undefined {
  return value === undefined || typeof value === 'string'
}

function validActivity(value: unknown): value is InterfaceActivity {
  return (
    record(value) &&
    finite(value.open) &&
    finite(value.tcp) &&
    finite(value.udp) &&
    record(value.rules)
  )
}

function validSystem(value: unknown): value is SystemStatus {
  if (!record(value) || !record(value.host) || !record(value.controller)) return false
  const host = value.host
  const controller = value.controller
  if (typeof host.available !== 'boolean') return false
  if (
    !['hostname', 'osName', 'kernelVersion', 'arch'].every((key) => optString(host[key])) ||
    !['uptimeSeconds', 'cpuPercent', 'memoryTotalBytes', 'memoryUsedBytes', 'memoryAvailableBytes', 'memoryPercent', 'load1'].every(
      (key) => host[key] === undefined || finite(host[key]),
    ) ||
    !(host.cpuCount === undefined || finite(host.cpuCount))
  )
    return false
  if (
    typeof controller.startedAt !== 'string' ||
    !finite(controller.uptimeSeconds) ||
    typeof controller.goVersion !== 'string' ||
    !finite(controller.goroutines) ||
    !finite(controller.allocBytes) ||
    !finite(controller.sysBytes)
  )
    return false
  if (!record(value.mihomo) || typeof value.mihomo.available !== 'boolean') return false
  if (!record(value.netifd) || typeof value.netifd.probed !== 'boolean') return false
  return true
}

function validDashboard(value: unknown, range: DashboardRange, interfaceId: string): value is DashboardResponse {
  if (!record(value) || typeof value.generatedAt !== 'string' || value.range !== range) return false
  const summary = value.summary
  if (!record(summary)) return false
  if (
    !numberOrNull(summary.uploadBytesPerSec) ||
    !numberOrNull(summary.downloadBytesPerSec) ||
    !numberOrNull(summary.connections) ||
    !numberOrNull(summary.availableNodes) ||
    !numberOrNull(summary.abnormalNodes) ||
    !numberOrNull(summary.untestedNodes)
  )
    return false
  for (const key of [
    'todayUploadBytes',
    'todayDownloadBytes',
    'totalUploadBytes',
    'totalDownloadBytes',
    'activeInterfaces',
    'totalInterfaces',
  ] as const)
    if (!finite(summary[key]) || summary[key] < 0) return false
  const traffic = value.traffic
  if (!record(traffic) || traffic.range !== range || traffic.interfaceId !== interfaceId) return false
  if (!Array.isArray(traffic.points) || !record(traffic.coverage) || typeof traffic.coverage.partial !== 'boolean') return false
  for (const point of traffic.points) {
    if (!record(point) || !finite(point.at) || !finite(point.uploadBytesPerSec) || !finite(point.downloadBytesPerSec)) return false
  }
  if (!Array.isArray(value.interfaces) || !Array.isArray(value.events)) return false
  if (!validSystem(value.system)) return false
  for (const item of value.interfaces) {
    if (!record(item) || typeof item.id !== 'string' || typeof item.name !== 'string' || typeof item.state !== 'string') return false
    if (!numberOrNull(item.uploadBytesPerSec) || !numberOrNull(item.downloadBytesPerSec)) return false
    if (!(item.connections === null || validActivity(item.connections))) return false
  }
  return true
}

async function getJSON(path: string, signal?: AbortSignal, timeoutMs = 8000): Promise<unknown> {
  if (signal?.aborted) throw new DashboardRequestError('aborted')
  const timeout = AbortSignal.timeout(timeoutMs)
  const combined = signal ? AbortSignal.any([signal, timeout]) : timeout
  let response: Response
  try {
    response = await fetch(path, { headers: { Accept: 'application/json' }, cache: 'no-store', signal: combined })
  } catch {
    if (signal?.aborted) throw new DashboardRequestError('aborted')
    if (timeout.aborted) throw new DashboardRequestError('timeout')
    throw new DashboardRequestError('network')
  }
  if (!response.ok) throw new DashboardRequestError('http', response.status)
  try {
    return await response.json()
  } catch {
    throw new DashboardRequestError('invalid')
  }
}

export async function fetchDashboard(
  range: DashboardRange,
  interfaceId: string,
  signal?: AbortSignal,
): Promise<DashboardResponse> {
  const query = new URLSearchParams({ range, interface: interfaceId || 'all' })
  const payload = await getJSON(`/api/v1/dashboard?${query.toString()}`, signal)
  if (!validDashboard(payload, range, interfaceId || 'all')) throw new DashboardRequestError('invalid')
  return payload
}

export async function fetchSystemStatus(signal?: AbortSignal): Promise<SystemStatus> {
  const payload = await getJSON('/api/v1/system/status', signal)
  if (!validSystem(payload)) throw new DashboardRequestError('invalid')
  return payload
}

export function isSystemInfo(value: unknown): value is SystemInfo {
  if (!record(value)) return false
  return (
    typeof value.name === 'string' &&
    typeof value.version === 'string' &&
    typeof value.goVersion === 'string' &&
    typeof value.os === 'string' &&
    typeof value.arch === 'string' &&
    typeof value.webUIEmbedded === 'boolean' &&
    typeof value.webUISource === 'string' &&
    optString(value.packageRevision) &&
    optString(value.webUIVersion) &&
    optString(value.commit) &&
    optString(value.buildTime)
  )
}

export async function fetchSystemInfo(signal?: AbortSignal): Promise<SystemInfo> {
  const payload = await getJSON('/api/v1/system/info', signal)
  if (!isSystemInfo(payload)) throw new DashboardRequestError('invalid')
  return payload
}
