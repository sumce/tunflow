import { interfaceRequest } from './interfaces'

export type Rule = {
  id: string
  direction: 'source' | 'destination' | 'domain' | 'suffix' | 'keyword' | 'geoip'
  value?: string
  cidr: string
  nodeId: string
}

export const modes = ['select', 'url-test', 'fallback', 'load-balance'] as const
export type Group = {
  id: string
  name: string
  mode: (typeof modes)[number]
  members: string[]
  selected?: string
}
export type Chain = { id: string; name: string; hops: string[] }
export type Published = { interfaceId: string; interfaceName: string; revision: number; group: Group }
export type GroupStatus = {
  id: string
  chainId?: string
  current?: string
  availability: Record<string, boolean>
}
export type Policy = {
  name: string
  defaultNodeId: string
  rules: Rule[]
  groups?: Group[]
  chains?: Chain[]
}
export const isIP = (r: Rule) => r.direction === 'source' || r.direction === 'destination'
export const condition = (r: Rule) => (isIP(r) ? r.cidr : (r.value ?? ''))
export const actionIds = ['action:direct', 'action:reject', 'action:original'] as const
export function isNode(id: string) {
  return !!id && !id.includes(':')
}
export function targets(p: Policy) {
  return [...new Set([...p.rules.map((r) => r.nodeId), p.defaultNodeId].filter(Boolean))]
}
export function dependencies(p: Policy, id: string): string[] {
  const path = p.chains?.find((c) => c.id === id)?.hops ?? [id]
  return [
    ...new Set([
      id,
      ...path.flatMap((hop) => [hop, ...(p.groups?.find((g) => g.id === hop)?.members ?? [])]),
    ]),
  ]
}
export type RouteResult = {
  device: string
  expected: 'tun' | 'original'
  match: boolean
  revision: number
}
export function traceRoute(id: string, source: string, destination: string, ingress: string) {
  return interfaceRequest(
    '/api/v1/interfaces/' + encodeURIComponent(id) + '/policy/trace',
    { method: 'POST', body: JSON.stringify({ source, destination, ingress }) },
    (value): value is RouteResult => {
      const r = value as RouteResult
      return (
        !!r &&
        typeof r.device === 'string' &&
        typeof r.match === 'boolean' &&
        Number.isInteger(r.revision)
      )
    },
  )
}
export type Point = { x: number; y: number }
export type Layout = {
  bends?: Record<string, Point[]>
  nodes: string[]
  positions: Record<string, Point>
  viewport?: Point & { zoom: number }
}
export type Issue = {
  object: string
  code:
    | 'missing_target'
    | 'missing_node'
    | 'invalid_cidr'
    | 'invalid_name'
    | 'duplicate_name'
    | 'shadowed'
    | 'invalid_domain'
    | 'ingress_conflict'
    | 'invalid_country'
    | 'missing_geoip'
    | 'empty_group'
    | 'duplicate_member'
    | 'missing_selection'
    | 'invalid_mode'
    | 'invalid_hop'
    | 'cycle'
    | 'short_chain'
    | 'incompatible_hop'
  hop?: number
  shadowedBy?: string
}
export type PolicyDocument = {
  version: number
  revision: number
  runningRevision: number
  logicalName: string
  enabled: boolean
  draft: Policy
  applied: Policy | null
  layout: Layout
  issues: Issue[]
  published?: Published[]
  groupStatus?: GroupStatus[]
}

function isDocument(value: unknown): value is PolicyDocument {
  const doc = value as PolicyDocument
  return (
    !!doc &&
    Number.isInteger(doc.version) &&
    Number.isInteger(doc.revision) &&
    Number.isInteger(doc.runningRevision) &&
    typeof doc.logicalName === 'string' &&
    typeof doc.draft?.name === 'string' &&
    Array.isArray(doc.draft.rules) &&
    Array.isArray(doc.layout?.nodes) &&
    !!doc.layout.positions &&
    Array.isArray(doc.issues)
  )
}

export function policyRequest(
  id: string,
  action: 'read' | 'save' | 'validate' | 'apply',
  doc?: PolicyDocument,
) {
  const suffix = action === 'validate' || action === 'apply' ? '/' + action : ''
  const method = action === 'read' ? 'GET' : action === 'save' ? 'PUT' : 'POST'
  const body =
    doc &&
    JSON.stringify(
      action === 'apply'
        ? { version: doc.version }
        : { version: doc.version, draft: doc.draft, layout: doc.layout },
    )
  return interfaceRequest(
    '/api/v1/interfaces/' + encodeURIComponent(id) + '/policy' + suffix,
    { method, body },
    isDocument,
    120_000,
  )
}
