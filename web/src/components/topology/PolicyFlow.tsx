import { pathNames } from './paths'
import {
  Background,
  Handle,
  MarkerType,
  Position,
  ReactFlow,
  type Edge,
  type Node,
  type NodeProps,
  type ReactFlowInstance,
} from '@xyflow/react'
import {
  AlertCircle,
  CornerDownRight,
  Globe2,
  Network,
  Scan,
  Minus,
  Plus,
  LayoutGrid,
  Layers,
  Link2,
  Route,
  ChevronDown,
  ArrowRight,
} from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { useMediaQuery } from '../../hooks/useMediaQuery'
import { useResolvedTheme } from '../../hooks/useTheme'
import { useI18n } from '../../i18n/useI18n'
import type { ProxyNode } from '../../lib/nodes'
import {
  condition,
  dependencies,
  targets,
  isIP,
  type Layout,
  type PolicyDocument,
  type Rule,
  type Point,
} from '../../lib/policy'
import { Condition } from './Condition'
import { type Pick } from './TargetPicker'

type Content = {
  kind: 'interface' | 'rule' | 'default' | 'exit' | 'group' | 'chain' | 'action'
  label: string
  title: string
  detail: string
  index?: number
  stacked?: boolean
  rule?: Rule
  patch?: (next: Partial<Rule>) => void
  editing?: boolean
  focus?: (value: string) => void
  pick?: Pick
  hops?: { name: string; id: string; open: () => void }[]
  pending?: boolean
  previous?: string
  unused?: boolean
}
type Block = Node<Content & { issue?: string; active: boolean; inspect: () => void }, 'block'>

function FlowBlock({ data, id }: NodeProps<Block>) {
  const { t } = useI18n()
  const Icon =
    data.kind === 'interface'
      ? Network
      : data.kind === 'group'
        ? Layers
        : data.kind === 'chain'
          ? Link2
          : data.kind === 'action'
            ? Route
            : data.kind === 'exit'
              ? Globe2
              : CornerDownRight
  const destination = !!data.pick
  const isExit = !destination && data.kind !== 'interface'
  return (
    <div
      className={[
        'tf-block',
        data.kind,
        data.active && 'active',
        data.issue && 'issue',
        data.unused && 'unused',
      ]
        .filter(Boolean)
        .join(' ')}
    >
      {data.kind !== 'interface' && (
        <Handle type="target" position={Position.Left} isConnectable={isExit} />
      )}
      <div className="tf-block-body">
        {data.editing && data.rule && data.patch ? (
          <Condition compact focus rule={data.rule} patch={data.patch} done={() => data.focus?.('')} />
        ) : (
          <>
            <button
              type="button"
              className="tf-block-label"
              onClick={data.inspect}
              aria-pressed={data.active}
              title={t('canvas.inspect')}
            >
              {data.index ? <b>{String(data.index).padStart(2, '0')}</b> : <Icon size={16} />}
              {data.label}
              {data.issue ? (
                <AlertCircle size={15} className="ml-auto" />
              ) : data.pending ? (
                <em>{t('canvas.candidate')}</em>
              ) : data.unused ? (
                <em>{t('canvas.unused')}</em>
              ) : null}
            </button>
            <button
              type="button"
              className="tf-heading"
              title={data.title}
              onClick={data.rule ? () => data.focus?.(id) : data.inspect}
            >
              <strong>{data.title}</strong>
            </button>
            {destination ? (
              <button
                className="tf-route nodrag"
                onClick={(e) => data.pick?.(id, e.currentTarget.getBoundingClientRect())}
                title={data.previous || data.detail}
              >
                <span>{data.detail}</span>
                <ChevronDown size={14} />
              </button>
            ) : data.hops?.length ? (
              <div className="tf-hop-strip">
                {data.hops.map((hop, i) => (
                  <button key={i} className="nodrag" onClick={hop.open} title={hop.name}>
                    {i > 0 && <ArrowRight size={12} />}
                    <span>{hop.name}</span>
                  </button>
                ))}
              </div>
            ) : (
              <small title={data.detail}>{data.detail}</small>
            )}
          </>
        )}
      </div>
      {!isExit && <Handle type="source" position={data.stacked ? Position.Bottom : Position.Right} />}
    </div>
  )
}

const types = { block: FlowBlock }
const fit = { padding: '5%' as const, maxZoom: 1.1, minZoom: 0.15 }
export const transferType = 'application/x-tunflow-node'

type Props = {
  pick: Pick
  patchRule: (id: string, r: Partial<Rule>) => void
  focus: string
  focusRule: (id: string) => void
  doc: PolicyDocument
  library: ProxyNode[]
  selected: string
  inspect: (id: string) => void
  connect: (source: string, target: string) => void
  layout: (layout: Layout, dirty?: boolean) => void
  dropNode: (id: string, point: Point) => void
  issue: (id: string) => string | undefined
}

export function PolicyFlow({
  pick,
  patchRule,
  focus,
  focusRule,
  doc,
  library,
  selected,
  inspect,
  connect,
  layout,
  dropNode,
  issue,
}: Props) {
  const { t } = useI18n()
  const theme = useResolvedTheme()
  const { draft, layout: view } = doc
  const mobile = useMediaQuery('(max-width: 639px)')
  const flow = useRef<ReactFlowInstance<Block, Edge> | null>(null)
  const container = useRef<HTMLDivElement>(null)
  const [zoom, setZoom] = useState(view.viewport?.zoom ?? 1)
  const [edge, setEdge] = useState('')
  // React Flow uses measured sizes to keep handle bounds across controlled
  // node updates. Keep these transient dimensions out of the saved layout.
  const [measured, setMeasured] = useState(() => new Map<string, NonNullable<Block['measured']>>())
  const blocks: Block[] = []
  const edges: Edge[] = []
  const exits = new Map(library.map((n) => [n.id, n]))
  const name = pathNames(draft, library, t)
  const previous = pathNames(doc.applied ?? draft, library, t)
  const used = targets(draft)
  const paths = new Map(used.map((id) => [id, dependencies(draft, id)]))
  const inChains = new Set(draft.chains?.flatMap((c) => c.hops))
  const ordered = Array.from(
    new Set([
      ...used,
      ...(draft.chains ?? []).map((c) => c.id),
      ...(draft.groups ?? []).filter((g) => !inChains.has(g.id)).map((g) => g.id),
      ...view.nodes,
    ]),
  )
  const roots = new Set(used.filter((id) => paths.get(id)?.includes(selected)))
  const selectedRule = draft.rules.find((r) => r.id === selected)
  const highlighted = selectedRule?.nodeId ?? (selected === 'default' ? draft.defaultNodeId : '')
  const step = mobile ? 142 : 146
  const ruleX = mobile ? 36 : 294
  const offsetY = mobile ? step : 0
  const mid = offsetY + (Math.max(draft.rules.length, ordered.length - 1) * step) / 2
  const ruleStart = mid - (draft.rules.length * step) / 2
  const oldRules = new Map(doc.applied?.rules.map((r) => [r.id, r]))
  function targetDetail(id: string) {
    const g = draft.groups?.find((g) => g.id === id)
    return g ? g.name + ' · ' + t(`canvas.${g.mode}`) : name(id)
  }
  function block(id: string, x: number, y: number, data: Content) {
    blocks.push({
      id,
      type: 'block',
      measured: measured.get(id),
      position: view.positions[id] ?? { x, y },
      data: {
        ...data,
        issue:
          data.rule && !condition(data.rule).trim()
            ? t('canvas.fill')
            : issue(id === 'default' ? 'interface' : id),
        active:
          selected === id ||
          highlighted === id ||
          !!(highlighted && paths.get(highlighted)?.includes(id)) ||
          roots.has(id),
        inspect: () => {
          setEdge('')
          inspect(id)
        },
      },
      ariaLabel: data.label + ' ' + data.title,
      focusable: false,
      deletable: false,
    })
  }
  function wire(source: string, target: string) {
    if (!target) return
    const fixed = source === 'interface'
    const id = source + ':' + target
    const active =
      edge === id ||
      [source, target].includes(selected) ||
      (selected === 'interface' && source === 'default') ||
      roots.has(target) ||
      (fixed &&
        (target === 'default'
          ? roots.has(draft.defaultNodeId)
          : draft.rules.some((r) => r.id === target && roots.has(r.nodeId))))
    const color = active ? 'var(--accent)' : 'var(--wire)'
    edges.push({
      id,
      source,
      target,
      type: 'default',
      reconnectable: fixed ? false : 'target',
      deletable: false,
      selectable: !fixed,
      selected: edge === id,
      focusable: !fixed,
      style: {
        stroke: color,
        strokeWidth: active ? 2.5 : 1.7,
        strokeDasharray: target === 'default' ? '5 4' : undefined,
      },
      markerEnd: { type: MarkerType.ArrowClosed, color, width: 16, height: 16 },
    })
  }
  block('interface', 0, mobile ? 0 : mid, {
    stacked: mobile,
    kind: 'interface',
    title: draft.name || '—',
    label: t('nav.interfaces'),
    detail: doc.logicalName,
  })
  draft.rules.forEach((r, i) => {
    const old = oldRules.get(r.id)
    const empty = !condition(r).trim()
    block(r.id, ruleX, ruleStart + i * step, {
      kind: 'rule',
      index: i + 1,
      rule: r,
      patch: (next) => patchRule(r.id, next),
      editing: focus === r.id,
      focus: focusRule,
      pick,
      title: condition(r) || (isIP(r) ? t('canvas.newRule') : t('canvas.fill')),
      label: t(`canvas.${r.direction}`),
      detail: issue(r.id) || targetDetail(r.nodeId),
      previous:
        old && doc.runningRevision ? t('canvas.activePath') + ' · ' + previous(old.nodeId) : undefined,
      pending:
        !empty && (JSON.stringify(r) !== JSON.stringify(old) || doc.applied?.rules[i]?.id !== r.id),
    })
    wire('interface', r.id)
    wire(r.id, r.nodeId)
  })
  block('default', ruleX, ruleStart + draft.rules.length * step, {
    kind: 'default',
    label: t('canvas.default'),
    title: t('canvas.other'),
    pick,
    pending: draft.defaultNodeId !== doc.applied?.defaultNodeId,
    previous:
      doc.runningRevision && doc.applied
        ? t('canvas.activePath') + ' · ' + previous(doc.applied.defaultNodeId)
        : undefined,
    detail: targetDetail(draft.defaultNodeId),
  })
  wire('interface', 'default')
  wire('default', draft.defaultNodeId)
  ordered.forEach((id, i) => {
    const node = exits.get(id)
    const g = draft.groups?.find((x) => x.id === id)
    const chain = draft.chains?.find((x) => x.id === id)
    const status = doc.groupStatus?.find((x) => x.id === id && !x.chainId)
    const action = id.startsWith('action:')
    const kind = g ? 'group' : chain ? 'chain' : action ? 'action' : 'exit'
    const detail = g
      ? g.members.map(name).join(' / ') || t('canvas.empty_group')
      : chain
        ? t('canvas.short_chain')
        : node
          ? node.type.toUpperCase() +
            ' · ' +
            (node.sources[0]?.subscriptionName || t(node.detached ? 'canvas.detached' : 'canvas.manual'))
          : id === 'action:direct'
            ? 'DIRECT'
            : id === 'action:reject'
              ? 'REJECT'
              : id === 'action:original'
                ? t('canvas.notReady')
                : t('canvas.missing_node')
    block(id, mobile ? 292 : 606, mid + (i - (ordered.length - 1) / 2) * step, {
      kind,
      title: name(id),
      label: g
        ? t('canvas.group') +
          ' · ' +
          t(`canvas.${g.mode}`) +
          (status?.current ? ' · ' + name(status.current) : '')
        : chain
          ? t('canvas.chain') + ' · ' + chain.hops.length
          : action
            ? t('canvas.action')
            : t('canvas.node'),
      detail: issue(id) || detail,
      unused: ![...paths.values()].some((ids) => ids.includes(id)),
      hops: chain?.hops.map((h) => ({ id: h, name: name(h), open: () => inspect(h || id) })),
    })
  })
  // Removal need not generate another dimensions event. Prune explicitly.
  const present = new Set(blocks.map((b) => b.id))
  if ([...measured.keys()].some((id) => !present.has(id))) {
    setMeasured(new Map([...measured].filter(([id]) => present.has(id))))
  }
  const hasViewport = !!view.viewport
  const lastCount = useRef(blocks.length)
  useEffect(() => {
    const el = container.current
    if (!el) return
    const added = lastCount.current < blocks.length
    lastCount.current = blocks.length
    if (added && !hasViewport && !selected) requestAnimationFrame(() => void flow.current?.fitView(fit))
    const observer = new ResizeObserver(() => {
      const api = flow.current
      if (!api) return
      if (!selected && !focus) return
      const node = api.getNode(focus || selected)
      if (!node) return
      const { x, y, zoom } = api.getViewport()
      const left = x + node.position.x * zoom
      const top = y + node.position.y * zoom
      const dx =
        Math.max(12 - left, 0) +
        Math.min(el.clientWidth - 12 - left - (node.measured?.width ?? 218) * zoom, 0)
      const dy =
        Math.max(12 - top, 0) +
        Math.min(el.clientHeight - 60 - top - (node.measured?.height ?? 108) * zoom, 0)
      if (dx || dy) void api.setViewport({ x: x + dx, y: y + dy, zoom })
    })
    observer.observe(el)
    return () => observer.disconnect()
  }, [selected, focus, blocks.length, hasViewport, mobile])

  const fitAll = () => {
    void flow.current?.fitView(fit)
  }
  const zoomBy = async (increase: boolean) => {
    const api = flow.current
    if (!api) return
    if (increase) await api.zoomIn()
    else await api.zoomOut()
    layout({ ...view, viewport: api.getViewport() }, false)
  }
  return (
    <div
      className="tf-flow"
      ref={container}
      onDragOver={(e) => {
        if (e.dataTransfer.types.includes(transferType)) e.preventDefault()
      }}
      onDrop={(e) => {
        const id = e.dataTransfer.getData(transferType)
        if (!flow.current || !exits.has(id)) return
        e.preventDefault()
        dropNode(id, flow.current.screenToFlowPosition({ x: e.clientX, y: e.clientY }))
      }}
    >
      <ReactFlow<Block, Edge>
        nodes={blocks}
        edges={edges}
        nodeTypes={types}
        forceColorMode={theme}
        onInit={(api) => {
          flow.current = api
          setZoom(api.getZoom())
        }}
        fitView={!view.viewport}
        fitViewOptions={fit}
        defaultViewport={view.viewport}
        autoPanOnNodeDrag={false}
        minZoom={0.15}
        maxZoom={2}
        deleteKeyCode={null}
        multiSelectionKeyCode={null}
        onNodesChange={(changes) => {
          const resized = changes.getByType('dimensions')
          if (resized.length) {
            setMeasured((prev) => {
              const next = new Map(prev)

              for (const { id, dimensions } of resized) {
                if (dimensions && present.has(id)) next.set(id, dimensions)
              }
              return next
            })
          }
          const positions = { ...view.positions }
          let moved = false
          for (const c of changes) {
            if (c.type === 'position' && c.position) {
              positions[c.id] = c.position
              moved = true
            }
          }
          if (moved) layout({ ...view, positions })
        }}
        onMove={(_, v) => setZoom(v.zoom)}
        onMoveEnd={(event, viewport) => {
          if (event) layout({ ...view, viewport }, false)
        }}
        onPaneClick={() => {
          setEdge('')
          inspect('')
        }}
        onEdgeClick={(_, e) => {
          if (e.source !== 'interface') {
            setEdge(e.id)
            inspect(e.source)
          }
        }}
        isValidConnection={(c) =>
          !!c.target &&
          ordered.includes(c.target) &&
          (c.source === 'interface' ||
            c.source === 'default' ||
            draft.rules.some((r) => r.id === c.source))
        }
        onConnectEnd={(event, state) => {
          if (!state.fromNode || state.fromHandle?.type !== 'source' || state.toNode || !flow.current)
            return
          const pointer = 'changedTouches' in event ? event.changedTouches[0] : event
          if (!pointer) return
          const pane = document.elementFromPoint(pointer.clientX, pointer.clientY)
          if (!pane?.closest('.react-flow__pane') || pane.closest('.react-flow__node')) return
          const point = flow.current.screenToFlowPosition({ x: pointer.clientX, y: pointer.clientY })
          pick(state.fromNode.id, new DOMRect(pointer.clientX, pointer.clientY, 0, 0), point)
        }}
        onConnect={(c) => {
          setEdge('')
          connect(c.source, c.target)
        }}
        onReconnect={(old, c) => {
          setEdge('')
          connect(old.source, c.target)
        }}
        reconnectRadius={14}
        aria-label={t('canvas.title')}
      >
        <Background color="var(--dots)" gap={19} size={1.25} />
      </ReactFlow>
      <div className="tf-zoom">
        <button title={t('canvas.zoomOut')} onClick={() => void zoomBy(false)}>
          <Minus size={16} />
        </button>
        <span>{Math.round(zoom * 100)}%</span>
        <button title={t('canvas.zoomIn')} onClick={() => void zoomBy(true)}>
          <Plus size={16} />
        </button>
        <button
          title={t('canvas.fit')}
          onClick={() => {
            layout({ ...view, viewport: undefined }, false)
            fitAll()
          }}
        >
          <Scan size={17} />
        </button>
        <button
          title={t('canvas.arrange')}
          onClick={() => {
            const nodes = view.nodes.slice()
            layout({ nodes, positions: {} })
            requestAnimationFrame(fitAll)
          }}
        >
          <LayoutGrid size={16} />
        </button>
        {edge && edges.some((e) => e.id === edge) && (
          <button
            onClick={() => {
              connect(edge.split(':')[0], '')
              setEdge('')
            }}
          >
            {t('canvas.disconnect')}
          </button>
        )}
      </div>
    </div>
  )
}
