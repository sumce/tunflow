import { interfaceRequest } from './interfaces'

export type Rule = {
  id: string
  direction: 'source' | 'destination'
  cidr: string
  nodeId: string
}

export type Policy = { name: string; defaultNodeId: string; rules: Rule[] }
export type Point = { x: number; y: number }
export type Layout = {
  nodes: string[]
  positions: Record<string, Point>
  viewport?: Point & { zoom: number }
}
export type Issue = {
  object: string
  code:
    'missing_target' | 'missing_node' | 'invalid_cidr' | 'invalid_name' | 'duplicate_name' | 'shadowed'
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
