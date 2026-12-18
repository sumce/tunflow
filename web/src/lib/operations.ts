export type Schedules = {
  refreshMinutes: Record<string, number>
  coreIntervalHours: number
  autoDownload: boolean
  autoActivate: boolean
}
export type Operations = {
  config: Schedules
  arch: string
  core: { selected: string; previous: string; running: Record<string, string> }
  latest: { at: string; version: string; status: string }
  schedule: Record<string, { next: string; failures: number }>
}

export type ExitInfo = { ip: string; country: string; region: string; elapsedMs: number }
export type Sample = { at: number; up: number; down: number }
export type Traffic = {
  id: string
  device: string
  version: string
  dedicated: boolean
  history: Sample[]
  connections: null | { open: number; tcp: number; udp: number; rules: Record<string, number> }
}

export async function operation<T>(path: string, method = 'GET', data?: unknown): Promise<T> {
  const r = await fetch('/api/v1/' + path, {
    method,
    credentials: 'same-origin',
    cache: 'no-store',
    headers: data ? { 'Content-Type': 'application/json' } : {},
    body: data ? JSON.stringify(data) : undefined,
    signal: AbortSignal.timeout(method === 'GET' ? 15000 : 180000),
  })
  const value = await r.json()
  if (!r.ok) throw new Error(typeof value?.error === 'string' ? value.error : 'operation_failed')
  if (!value || typeof value !== 'object' || Array.isArray(value)) throw new Error('invalid_response')
  return value as T
}
