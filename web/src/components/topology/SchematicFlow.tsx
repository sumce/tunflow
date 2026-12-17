import {
  Background,
  BackgroundVariant,
  Controls,
  Handle,
  MarkerType,
  Position,
  ReactFlow,
  type Edge,
  type Node,
  type NodeProps,
  type NodeTypes,
} from '@xyflow/react'
import {
  Cable,
  GitBranch,
  Globe,
  Laptop,
  Layers,
  Route,
  Server,
  type LucideIcon,
} from 'lucide-react'
import { useMemo } from 'react'
import { useMediaQuery } from '../../hooks/useMediaQuery'
import { useResolvedTheme } from '../../hooks/useTheme'
import { useI18n } from '../../i18n/useI18n'
import { cn } from '../../lib/cn'

type SchematicIconKey = 'laptop' | 'layers' | 'route' | 'cable' | 'server' | 'branch' | 'globe'
type SchematicTone = 'entry' | 'process' | 'tun' | 'egress'

type SchematicNodeData = {
  title: string
  subtitle: string
  icon: SchematicIconKey
  tone: SchematicTone
}

type SchematicNode = Node<SchematicNodeData, 'schematic'>

const ICONS: Record<SchematicIconKey, LucideIcon> = {
  laptop: Laptop,
  layers: Layers,
  route: Route,
  cable: Cable,
  server: Server,
  branch: GitBranch,
  globe: Globe,
}

const TONE_STYLES: Record<SchematicTone, { card: string; icon: string }> = {
  entry: { card: 'border-accent/35', icon: 'bg-accent-soft text-accent-strong' },
  process: { card: 'border-border-strong', icon: 'bg-surface-2 text-muted' },
  tun: { card: 'border-indigo/40', icon: 'bg-indigo-soft text-indigo' },
  egress: { card: 'border-accent/30', icon: 'bg-accent-soft text-accent-strong' },
}

/**
 * Fixed schematic positions. Desktop uses two rows (top row left-to-right,
 * bottom row right-to-left); narrow screens stack the same path vertically so
 * the nodes stay readable. These positions are static and never reflect live
 * Controller state.
 */
const DESKTOP_POSITIONS = {
  lan: { x: 0, y: 0 },
  classify: { x: 240, y: 0 },
  routing: { x: 480, y: 0 },
  tun: { x: 720, y: 0 },
  listener: { x: 720, y: 176 },
  egress: { x: 480, y: 176 },
  upstream: { x: 240, y: 176 },
} satisfies Record<string, { x: number; y: number }>

const MOBILE_POSITIONS = {
  lan: { x: 0, y: 0 },
  classify: { x: 0, y: 88 },
  routing: { x: 0, y: 176 },
  tun: { x: 0, y: 264 },
  listener: { x: 0, y: 352 },
  egress: { x: 0, y: 440 },
  upstream: { x: 0, y: 528 },
} satisfies Record<string, { x: number; y: number }>

const NARROW_QUERY = '(max-width: 639px)'

/**
 * Custom node card. Handles only anchor edges at card edges; they are
 * intentionally invisible because the diagram is static.
 */
function SchematicNodeView({ data }: NodeProps<SchematicNode>) {
  const Icon = ICONS[data.icon]
  const tone = TONE_STYLES[data.tone]

  return (
    <div
      className={cn(
        'w-[200px] rounded-xl border bg-surface/95 p-3 text-left shadow-[0_18px_40px_-24px_rgba(0,0,0,0.55)] backdrop-blur-sm',
        tone.card,
      )}
    >
      <div className="flex items-start gap-2.5">
        <span
          className={cn(
            'flex h-8 w-8 shrink-0 items-center justify-center rounded-lg',
            tone.icon,
          )}
        >
          <Icon className="h-4 w-4" aria-hidden="true" />
        </span>
        <div className="min-w-0">
          <p className="text-xs font-semibold leading-4 text-foreground">{data.title}</p>
          <p className="mt-0.5 break-words text-[10px] leading-4 text-faint">{data.subtitle}</p>
        </div>
      </div>

      <Handle
        type="source"
        id="source-left"
        position={Position.Left}
        isConnectable={false}
        className="tf-handle"
      />
      <Handle
        type="source"
        id="source-right"
        position={Position.Right}
        isConnectable={false}
        className="tf-handle"
      />
      <Handle
        type="source"
        id="source-bottom"
        position={Position.Bottom}
        isConnectable={false}
        className="tf-handle"
      />
      <Handle
        type="target"
        id="target-left"
        position={Position.Left}
        isConnectable={false}
        className="tf-handle"
      />
      <Handle
        type="target"
        id="target-right"
        position={Position.Right}
        isConnectable={false}
        className="tf-handle"
      />
      <Handle
        type="target"
        id="target-top"
        position={Position.Top}
        isConnectable={false}
        className="tf-handle"
      />
    </div>
  )
}

const NODE_TYPES = { schematic: SchematicNodeView } satisfies NodeTypes

/**
 * Static React Flow schematic of the TunFlow data path. It validates the
 * React Flow integration; it is NOT a live topology and is always labeled as a
 * schematic wherever it is rendered.
 */
export function SchematicFlow() {
  const { t } = useI18n()
  const resolvedTheme = useResolvedTheme()
  const isNarrow = useMediaQuery(NARROW_QUERY)
  const positions = isNarrow ? MOBILE_POSITIONS : DESKTOP_POSITIONS

  const nodes = useMemo<SchematicNode[]>(
    () => [
      {
        id: 'lan',
        type: 'schematic',
        position: positions.lan,
        data: {
          title: t('topology.flow.1'),
          subtitle: t('topology.flow.1.sub'),
          icon: 'laptop',
          tone: 'entry',
        },
      },
      {
        id: 'classify',
        type: 'schematic',
        position: positions.classify,
        data: {
          title: t('topology.flow.2'),
          subtitle: t('topology.flow.2.sub'),
          icon: 'layers',
          tone: 'process',
        },
      },
      {
        id: 'routing',
        type: 'schematic',
        position: positions.routing,
        data: {
          title: t('topology.flow.3'),
          subtitle: t('topology.flow.3.sub'),
          icon: 'route',
          tone: 'process',
        },
      },
      {
        id: 'tun',
        type: 'schematic',
        position: positions.tun,
        data: {
          title: t('topology.flow.4'),
          subtitle: t('topology.flow.4.sub'),
          icon: 'cable',
          tone: 'tun',
        },
      },
      {
        id: 'listener',
        type: 'schematic',
        position: positions.listener,
        data: {
          title: t('topology.flow.5'),
          subtitle: t('topology.flow.5.sub'),
          icon: 'server',
          tone: 'tun',
        },
      },
      {
        id: 'egress',
        type: 'schematic',
        position: positions.egress,
        data: {
          title: t('topology.flow.6'),
          subtitle: t('topology.flow.6.sub'),
          icon: 'branch',
          tone: 'egress',
        },
      },
      {
        id: 'upstream',
        type: 'schematic',
        position: positions.upstream,
        data: {
          title: t('topology.flow.7'),
          subtitle: t('topology.flow.7.sub'),
          icon: 'globe',
          tone: 'egress',
        },
      },
    ],
    [t, positions],
  )

  const edges = useMemo<Edge[]>(() => {
    const stroke = resolvedTheme === 'dark' ? '#4a6790' : '#93a8c3'
    const markerEnd = { type: MarkerType.ArrowClosed, width: 14, height: 14, color: stroke }
    const style = { stroke, strokeWidth: 1.5 }

    const edge = (
      id: string,
      source: string,
      target: string,
      sourceHandle: string,
      targetHandle: string,
    ): Edge => ({
      id,
      source,
      target,
      sourceHandle,
      targetHandle,
      type: 'smoothstep',
      style,
      markerEnd,
    })

    const steps: ReadonlyArray<readonly [string, string]> = [
      ['lan', 'classify'],
      ['classify', 'routing'],
      ['routing', 'tun'],
      ['tun', 'listener'],
      ['listener', 'egress'],
      ['egress', 'upstream'],
    ]

    if (isNarrow) {
      return steps.map(([source, target]) =>
        edge(`${source}-${target}`, source, target, 'source-bottom', 'target-top'),
      )
    }

    const horizontal: ReadonlyArray<readonly [string, string]> = [
      ['lan', 'classify'],
      ['classify', 'routing'],
      ['routing', 'tun'],
    ]
    const reversed: ReadonlyArray<readonly [string, string]> = [
      ['listener', 'egress'],
      ['egress', 'upstream'],
    ]

    return [
      ...horizontal.map(([source, target]) =>
        edge(`${source}-${target}`, source, target, 'source-right', 'target-left'),
      ),
      edge('tun-listener', 'tun', 'listener', 'source-bottom', 'target-top'),
      ...reversed.map(([source, target]) =>
        edge(`${source}-${target}`, source, target, 'source-left', 'target-right'),
      ),
    ]
  }, [resolvedTheme, isNarrow])

  const backgroundDotColor = resolvedTheme === 'dark' ? '#243651' : '#c3d0e0'

  return (
    <ReactFlow
      key={isNarrow ? 'narrow' : 'wide'}
      nodes={nodes}
      edges={edges}
      nodeTypes={NODE_TYPES}
      fitView
      fitViewOptions={{ padding: '6%' }}
      minZoom={0.35}
      maxZoom={1.8}
      nodesDraggable={false}
      nodesConnectable={false}
      elementsSelectable={false}
      nodesFocusable={false}
      edgesFocusable={false}
      zoomOnScroll={false}
      zoomOnDoubleClick={false}
      preventScrolling={false}
      forceColorMode={resolvedTheme}
      attributionPosition="bottom-right"
      className="tf-flow"
      aria-label={t('topology.canvas.aria')}
    >
      <Background variant={BackgroundVariant.Dots} gap={22} size={1.2} color={backgroundDotColor} />
      <Controls position="bottom-left" showInteractive={false} />
    </ReactFlow>
  )
}
