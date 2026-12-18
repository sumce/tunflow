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
} from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { useMediaQuery } from '../../hooks/useMediaQuery'
import { useResolvedTheme } from '../../hooks/useTheme'
import { useI18n } from '../../i18n/useI18n'
import type { ProxyNode } from '../../lib/nodes'
import type { Layout, PolicyDocument, Point } from '../../lib/policy'

type Content = {
  kind: 'interface' | 'rule' | 'default' | 'exit'
  label: string
  title: string
  detail: string
  index?: number
  stacked?: boolean
}
type Block = Node<Content & { issue?: string; active: boolean; inspect: () => void }, 'block'>

function FlowBlock({ data }: NodeProps<Block>) {
  const Icon = data.kind === 'interface' ? Network : data.kind === 'exit' ? Globe2 : CornerDownRight
  return (
    <div
      className={['tf-block', data.kind, data.active && 'active', data.issue && 'issue']
        .filter(Boolean)
        .join(' ')}
    >
      {data.kind !== 'interface' && (
        <Handle type="target" position={Position.Left} isConnectable={data.kind === 'exit'} />
      )}
      <button type="button" className="tf-block-body" onClick={data.inspect} aria-pressed={data.active}>
        <span className="tf-block-label">
          {data.index ? <b>{String(data.index).padStart(2, '0')}</b> : <Icon size={16} />}
          {data.label}
          {data.issue && <AlertCircle size={16} className="ml-auto" />}
        </span>
        <strong title={data.title}>{data.title}</strong>
        <small>{data.issue || data.detail}</small>
      </button>
      {data.kind !== 'exit' && (
        <Handle type="source" position={data.stacked ? Position.Bottom : Position.Right} />
      )}
    </div>
  )
}

const types = { block: FlowBlock }
const fit = { padding: '5%' as const, maxZoom: 1.1, minZoom: 0.15 }
export const transferType = 'application/x-tunflow-node'

type Props = {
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
  const blocks: Block[] = []
  const edges: Edge[] = []
  const exits = new Map(library.map((n) => [n.id, n]))
  const step = 154
  const middleRow = (Math.max(draft.rules.length, mobile ? view.nodes.length - 1 : 0) * step) / 2
  const ruleX = mobile ? 44 : 316
  const offsetY = mobile ? step : 0
  const mid = middleRow + offsetY
  function block(id: string, x: number, y: number, data: Content) {
    blocks.push({
      id,
      type: 'block',
      position: view.positions[id] ?? { x, y },
      data: {
        ...data,
        issue: issue(id === 'default' ? 'interface' : id),
        active: selected === id,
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
      (fixed && draft.rules.some((r) => r.id === target && r.nodeId === selected && !!selected))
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
    block(r.id, ruleX, offsetY + i * step, {
      kind: 'rule',
      index: i + 1,
      title: r.cidr || t('canvas.newRule'),
      label: t(r.direction === 'source' ? 'canvas.source' : 'canvas.destination'),
      detail: exits.get(r.nodeId)?.name ?? t('canvas.disconnected'),
    })
    wire('interface', r.id)
    wire(r.id, r.nodeId)
  })
  block('default', ruleX, offsetY + draft.rules.length * step, {
    kind: 'default',
    label: t('canvas.default'),
    title: t('canvas.other'),
    detail: exits.get(draft.defaultNodeId)?.name ?? t('canvas.disconnected'),
  })
  wire('interface', 'default')
  wire('default', draft.defaultNodeId)
  const ordered = Array.from(
    new Set([...view.nodes, ...draft.rules.map((r) => r.nodeId), draft.defaultNodeId].filter(Boolean)),
  )
  ordered.forEach((id, i) => {
    const node = exits.get(id)
    block(id, mobile ? 300 : 638, mid + (i - (ordered.length - 1) / 2) * step, {
      kind: 'exit',
      title: node?.name ?? t('canvas.missing_node'),
      label: t('canvas.node'),
      detail: node
        ? node.type.toUpperCase() +
          '  ·  ' +
          (node.sources[0]?.subscriptionName ||
            (node.detached ? t('canvas.detached') : t('canvas.manual')))
        : id,
    })
  })

  useEffect(() => {
    const el = container.current
    if (!el) return
    const observer = new ResizeObserver(() => {
      const api = flow.current
      if (!api) return
      if (!view.viewport) {
        void api.fitView(fit)
        return
      }
      if (!selected) return
      const node = api.getNode(selected)
      if (!node) return
      const { x, y, zoom } = api.getViewport()
      const left = x + node.position.x * zoom
      const top = y + node.position.y * zoom
      const dx = Math.max(12 - left, 0) + Math.min(el.clientWidth - 12 - left - 218 * zoom, 0)
      const dy = Math.max(12 - top, 0) + Math.min(el.clientHeight - 60 - top - 108 * zoom, 0)
      if (dx || dy) void api.setViewport({ x: x + dx, y: y + dy, zoom })
    })
    observer.observe(el)
    return () => observer.disconnect()
  }, [selected, blocks.length, view.viewport, mobile])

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
        minZoom={0.15}
        maxZoom={2}
        deleteKeyCode={null}
        multiSelectionKeyCode={null}
        onNodesChange={(changes) => {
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
          view.nodes.includes(c.target) &&
          (c.source === 'interface' ||
            c.source === 'default' ||
            draft.rules.some((r) => r.id === c.source))
        }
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
            const nodes = Array.from(
              new Set(
                [...draft.rules.map((r) => r.nodeId), draft.defaultNodeId, ...view.nodes].filter(
                  Boolean,
                ),
              ),
            )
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
