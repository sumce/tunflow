import { capture, instantiate, missingBindings } from './subgraphs'
import { uid } from './editing'
import { FrameDialog, RepairDialog } from './FrameDialog'
import type { Frame, Template } from '../../lib/policy'
import { setKinds, type MatchSet } from '../../lib/policy'
import { CanvasMenu, type Choice, type Menu } from './CanvasMenu'
import { copyRules, moveRule, type History } from './editing'
import { Wire } from './Wire'
import { Ellipsis, Undo2, Redo2 } from 'lucide-react'
import type { Policy } from '../../lib/policy'
import { pathNames } from './paths'
import {
  ConnectionLineType,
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
  more?: (at: Point) => void
  compatible?: boolean
  memberCompatible?: boolean
  frame?: Frame
  kind: 'frame' | 'interface' | 'rule' | 'default' | 'exit' | 'group' | 'chain' | 'action'
  label: string
  title: string
  detail: string
  index?: number
  stacked?: boolean
  sets?: MatchSet[]
  rule?: Rule
  patch?: (next: Partial<Rule>) => void
  editing?: boolean
  focus?: (value: string) => void
  pick?: Pick
  hops?: { name: string; id: string; open: () => void }[]
  pending?: boolean
  previous?: string
  unused?: boolean
  expanded?: boolean
  toggleMembers?: () => void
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
        <Handle
          className={data.compatible ? 'tf-compatible' : ''}
          id="in"
          type="target"
          position={Position.Left}
          isConnectable={isExit && (!data.frame || !!data.frame.input)}
        />
      )}
      <button
        type="button"
        className="tf-more nodrag"
        aria-label={t('canvas.more')}
        onClick={(e) => {
          e.stopPropagation()
          const rect = e.currentTarget.getBoundingClientRect()
          data.more?.({ x: rect.left, y: rect.bottom })
        }}
      >
        <Ellipsis size={17} />
      </button>
      <div className="tf-block-body">
        {data.editing && data.rule && data.patch ? (
          <Condition
            sets={data.sets}
            compact
            focus
            rule={data.rule}
            patch={data.patch}
            done={() => data.focus?.('')}
          />
        ) : (
          <>
            <button
              type="button"
              className="tf-block-label"
              onClick={(e) => {
                if (!e.ctrlKey && !e.metaKey && !e.shiftKey) data.inspect()
              }}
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
              onClick={(e) => {
                if (!e.ctrlKey && !e.metaKey && !e.shiftKey) {
                  if (data.rule) data.focus?.(id)
                  else data.inspect()
                }
              }}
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
            ) : data.kind === 'group' && data.toggleMembers ? (
              <button
                type="button"
                className="tf-group-toggle nodrag focus-ring flex max-w-full items-center gap-1 text-xs text-muted hover:text-foreground"
                aria-expanded={!!data.expanded}
                title={data.expanded ? t('canvas.collapseMembers') : t('canvas.expandMembers')}
                onClick={(event) => {
                  event.stopPropagation()
                  data.toggleMembers?.()
                }}
              >
                <span className="truncate">
                  {data.detail} · {t(data.expanded ? 'canvas.collapseMembers' : 'canvas.expandMembers')}
                </span>
                <ChevronDown size={13} className={data.expanded ? 'shrink-0 rotate-180 transition-transform' : 'shrink-0 transition-transform'} aria-hidden="true" />
              </button>
            ) : (
              <small title={data.detail}>{data.detail}</small>
            )}
          </>
        )}
      </div>
      {(data.rule || data.kind === 'default') && (
        <Handle id="order" type="target" position={Position.Top} isConnectable={false} />
      )}
      {data.rule && (
        <>
          <Handle
            id="miss"
            type="source"
            title={t('canvas.miss')}
            position={Position.Bottom}
            isConnectable={false}
          />
          <small className="tf-miss">{t('canvas.miss')}</small>
        </>
      )}
      {data.kind !== 'action' && (
        <Handle
          id="out"
          type="source"
          title={data.rule ? t('canvas.hit') : t('canvas.addHop')}
          position={data.stacked ? Position.Bottom : Position.Right}
          isConnectable={!isExit || data.kind === 'chain' || !!data.frame?.output}
        />
      )}
      {data.kind === 'group' && (
        <Handle
          id="member"
          className="tf-member"
          type="source"
          title={t('canvas.memberPort')}
          position={Position.Bottom}
        />
      )}
      {data.kind === 'exit' && (
        <Handle
          id="member-in"
          className={data.memberCompatible ? 'tf-member tf-compatible' : 'tf-member'}
          type="target"
          position={Position.Top}
          title={t('canvas.memberPort')}
        />
      )}
    </div>
  )
}

const edgeTypes = { orthogonal: Wire }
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
  layout: (layout: Layout, dirty?: boolean, drag?: boolean) => void
  endDrag: () => void
  history: History
  undo: (redo?: boolean) => void
  edit: (p: Policy, l?: Layout) => void
  removeMany: (ids: string[], replace?: boolean) => void
  addObject: (k: 'group' | 'chain', point?: Point) => void
  addRule: (point?: Point, d?: Rule['direction']) => void
  dropNode: (id: string, point: Point) => void
  issue: (id: string) => string | undefined
}

export function PolicyFlow({
  edit,
  removeMany,
  addObject,
  addRule,
  undo,
  history,
  endDrag,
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
  const [flow, setFlow] = useState<ReactFlowInstance<Block, Edge> | null>(null)
  const container = useRef<HTMLDivElement>(null)
  const [zoom, setZoom] = useState(view.viewport?.zoom ?? 1)
  const [edge, setEdge] = useState('')
  // Large proxy groups are rendered as one compact card by default. Expanding
  // is a view-only preference and never changes policy semantics or layout.
  const [expandedGroups, setExpandedGroups] = useState<string[]>([])
  // React Flow uses measured sizes to keep handle bounds across controlled
  // node updates. Keep these transient dimensions out of the saved layout.
  const [measured, setMeasured] = useState(() => new Map<string, NonNullable<Block['measured']>>())
  const blocks: Block[] = []
  // Deterministic fallback geometry for every rendered card. Saved positions
  // normally win; the explicit Auto layout action deliberately uses this map
  // for all cards so a manual layout is never overwritten without a click.
  const autoPositions: Record<string, Point> = {}
  const edges: Edge[] = []
  const exits = new Map(library.map((n) => [n.id, n]))
  const [menu, showMenu] = useState<Menu>()
  const [multi, setMulti] = useState<string[]>([])
  const [starting, setStarting] = useState('')
  const [clipboard, setClipboard] = useState<Rule[]>([])
  const cancelled = useRef(false)
  const selectedIds = multi.length ? multi : selected ? [selected] : []
  const atFlow = (p: Point) => flow?.screenToFlowPosition(p) ?? p
  const changePoint = (id: string, points: Point[], drag = false) => {
    layout({ ...view, bends: { ...view.bends, [id]: points } }, true, drag)
  }
  const [frameEditor, editFrame] = useState<Frame>()
  const frames = view.frames ?? []
  const templates = view.templates ?? []
  const frameById = (id: string) => frames.find((f) => f.id === id)
  const inbound = (id: string) => frameById(id)?.input ?? id
  const outbound = (id: string) => frameById(id)?.output ?? id
  const ruleById = (id: string) => draft.rules.find((r) => r.id === id)
  const ports = (items: string[]) => ({
    inputs: items
      .filter((id) => !ruleById(id))
      .sort((a, b) => Number(b.startsWith('chain:')) - Number(a.startsWith('chain:'))),
    outputs: items.filter((id) => ruleById(id) || id.startsWith('chain:')),
  })
  function createFrame(ids: string[]) {
    const items = ids.filter((id) => id !== 'interface' && id !== 'default' && !id.startsWith('frame:'))
    for (const c of draft.chains ?? []) {
      if (c.hops.length >= 2 && c.hops.every((h) => items.includes(h)) && !items.includes(c.id))
        items.push(c.id)
    }
    if (!items.length) return
    for (const id of [...items]) {
      if (!id.startsWith('group:') && !id.startsWith('chain:')) continue
      for (const dep of dependencies(draft, id)) if (dep && !items.includes(dep)) items.push(dep)
    }
    const { inputs, outputs } = ports(items)
    editFrame({
      id: uid('frame:'),
      name: t('canvas.chain') + ' ' + (frames.length + 1),
      collapsed: true,
      items,
      input: inputs[0] ?? '',
      output: outputs[0] ?? '',
      inLabel: t('canvas.inputPort'),
      outLabel: t('canvas.outputPort'),
    })
  }
  function putFrame(f: Frame) {
    const updated = frameById(f.id) ? frames.map((x) => (x.id === f.id ? f : x)) : [...frames, f]
    const anchor = flow?.getNode(f.input || f.items[0])?.position ?? { x: 0, y: 0 }
    layout({
      ...view,
      frames: updated,
      positions: {
        ...view.positions,
        [f.id]: view.positions[f.id] ?? { ...anchor, y: anchor.y - (f.collapsed ? 0 : 135) },
      },
    })
    editFrame(undefined)
    setMulti([])
    inspect('')
  }
  const [repair, setRepair] = useState<{ template: Template; point: Point }>()
  function insertTemplate(tpl: Template, point: Point) {
    if (missingBindings(tpl, exits).size) {
      setRepair({ template: tpl, point })
      return
    }
    const { frame, draft: next } = instantiate(tpl, draft)
    const nodes = [...new Set([...view.nodes, ...frame.items.filter((id) => exits.has(id))])]
    edit(next, {
      ...view,
      nodes,
      frames: [...frames, frame],
      positions: { ...view.positions, [frame.id]: point },
    })
    inspect('')
    setMulti([])
  }
  const arrange = () => {
    const positions = { ...view.positions, ...autoPositions }
    layout({ ...view, positions, viewport: undefined, bends: {} })
    requestAnimationFrame(fitVisible)
  }
  // Hidden group members still have planned coordinates. Never let them expand
  // the fit bounds while collapsed, otherwise a small summary graph would be
  // drawn tiny in the middle of a mostly empty canvas.
  function fitVisible() {
    void flow?.fitView({ ...fit, nodes: blocks.filter((b) => !b.hidden).map(({ id }) => ({ id })) })
  }
  function copy(ids: string[]) {
    setClipboard(copyRules(draft.rules, ids))
  }
  function paste(point?: Point) {
    if (!clipboard.length) return
    const extra = copyRules(
      clipboard,
      clipboard.map((r) => r.id),
    )
    const positions = { ...view.positions }
    if (point)
      extra.forEach((r, i) => {
        positions[r.id] = { x: point.x, y: point.y + 146 * i }
      })
    edit({ ...draft, rules: [...draft.rules, ...extra] }, { ...view, positions })
    inspect('')
    setMulti(extra.map((r) => r.id))
    setEdge('')
  }
  const cards = (at: Point) => {
    const point = atFlow(at)
    const choices: Choice[] = [
      ...(['source', 'destination', 'domain', 'suffix', 'keyword', 'geoip', ...setKinds] as const).map(
        (d) => ({
          label: t('canvas.rule') + ' · ' + t(d === 'device' ? 'canvas.deviceSet' : `canvas.${d}`),
          run: () => addRule(point, d),
        }),
      ),
      { label: t('canvas.addGroup'), run: () => addObject('group', point) },
      { label: t('canvas.addChain'), run: () => addObject('chain', point) },
      ...(['direct', 'reject'] as const).map((kind) => ({
        label: t('canvas.action') + ' · ' + t(`canvas.${kind}`),
        run: () => layout({ ...view, positions: { ...view.positions, ['action:' + kind]: point } }),
      })),
      ...templates.map((tpl) => ({
        label: t('canvas.template') + ' · ' + tpl.frame.name,
        run: () => insertTemplate(tpl, point),
      })),
      ...library.map((n) => ({
        label: n.name + ' · ' + n.type.toUpperCase(),
        run: () => dropNode(n.id, point),
      })),
    ]
    showMenu({ at, search: true, choices })
  }
  function open(at: Point, id = '', wire?: Edge, selection?: string[]) {
    const choices: Choice[] = []
    const ids = selection ?? (id ? [id] : [])
    const ruleIndex = draft.rules.findIndex((r) => r.id === id)
    const point = atFlow(at)
    setEdge(wire?.id ?? '')
    setMulti(ids)
    const frame = frameById(id)
    const enclosed = frames.filter((f) => f.items.some((x) => ids.includes(x)))
    if (frame) {
      choices.push(
        {
          label: t(frame.collapsed ? 'canvas.expandFrame' : 'canvas.collapseFrame'),
          run: () => putFrame({ ...frame, collapsed: !frame.collapsed }),
        },
        { label: t('canvas.portNames'), run: () => editFrame(frame) },
        {
          label: t('canvas.saveTemplate'),
          disabled: templates.length >= 64,
          run: () =>
            layout({
              ...view,
              templates: [...templates.filter((x) => x.frame.id !== frame.id), capture(frame, draft)],
            }),
        },
        {
          label: t('canvas.unframe'),
          run: () => {
            const positions = { ...view.positions }
            delete positions[frame.id]
            layout({ ...view, positions, frames: frames.filter((x) => x.id !== id) })
          },
        },
      )
    } else if (wire) {
      const points = view.bends?.[wire.id] ?? []
      const insert = wire.data?.insert
      if (typeof insert === 'function')
        choices.push({ label: t('canvas.insertHop'), run: () => insert() })
      choices.push({
        label: t('canvas.bend'),
        run: () => changePoint(wire.id, [...points, point]),
        disabled: points.length >= 16,
      })
      if (points.length)
        choices.push({ label: t('canvas.clearBends'), run: () => changePoint(wire.id, []) })
      if (wire.selectable)
        choices.push({
          label: t('canvas.disconnect'),
          key: 'Del',
          danger: true,
          run: () => disconnect(wire),
        })
    } else if (ids.length) {
      if (
        ids.filter((x) => !['interface', 'default'].includes(x)).length > 1 ||
        id.startsWith('chain:') ||
        id.startsWith('group:')
      )
        choices.push({ label: t('canvas.frame'), run: () => createFrame(ids) })
      for (const f of enclosed)
        choices.push({
          label: t(f.collapsed ? 'canvas.expandFrame' : 'canvas.collapseFrame') + ' · ' + f.name,
          run: () => putFrame({ ...f, collapsed: !f.collapsed }),
        })
      if (id) choices.push({ label: t('canvas.inspect'), run: () => inspect(id) })
      if (id.startsWith('group:'))
        choices.push({ label: t('canvas.addMember'), run: () => pick('member/' + id) })
      if (ruleIndex >= 0) {
        for (const step of [-1, 1])
          choices.push({
            label: t(step === -1 ? 'canvas.up' : 'canvas.down'),
            disabled: !draft.rules[ruleIndex + step],
            run: () => edit(moveRule(draft, id, step)),
          })
      }
      if (draft.rules.some((r) => ids.includes(r.id)))
        choices.push({ label: t('canvas.copy'), key: 'Ctrl C', run: () => copy(ids) })
      if (ruleIndex >= 0 || id === 'default') {
        choices.push({ label: t('canvas.replaceNode'), run: () => pick(id) })
        if (ruleIndex >= 0 ? draft.rules[ruleIndex].nodeId : draft.defaultNodeId)
          choices.push({ label: t('canvas.disconnect'), run: () => connect(id, '') })
      } else if (id && id !== 'interface') {
        choices.push({ label: t('canvas.refsTitle'), run: () => inspect(id) })
        if (exits.has(id))
          choices.push({ label: t('canvas.replaceNode'), run: () => removeMany([id], true) })
      }
      if (ids.some((key) => key !== 'default' && key !== 'interface'))
        choices.push({
          label: t(
            selection ? 'canvas.deleteSelection' : ruleIndex >= 0 ? 'canvas.delete' : 'canvas.remove',
          ),
          key: 'Del',
          danger: true,
          run: () => {
            removeMany(ids)
            setMulti([])
          },
        })
    } else {
      inspect('')
      for (const tpl of templates)
        choices.push(
          {
            label: t('canvas.template') + ' · ' + tpl.frame.name,
            run: () => insertTemplate(tpl, point),
          },
          {
            label: t('canvas.deleteTemplate') + ' · ' + tpl.frame.name,
            danger: true,
            run: () => layout({ ...view, templates: templates.filter((x) => x !== tpl) }),
          },
        )
      choices.push(
        { label: t('canvas.cards'), run: () => cards(at) },
        { label: t('canvas.addRule'), run: () => addRule(point) },
        {
          label: t('canvas.paste'),
          disabled: !clipboard.length,
          key: 'Ctrl V',
          run: () => paste(point),
        },
        { label: t('canvas.arrange'), run: arrange },
      )
    }
    showMenu({ at, choices })
  }
  function disconnect(w: Edge) {
    setEdge('')
    const source = String(w.data?.originalSource ?? w.source)
    const target = String(w.data?.originalTarget ?? w.target)
    if (w.data?.member) {
      edit({
        ...draft,
        groups: draft.groups?.map((g) =>
          g.id === source
            ? {
                ...g,
                members: g.members.filter((x) => x !== target),
                selected: g.selected === target ? undefined : g.selected,
              }
            : g,
        ),
      })
    } else if (w.data?.chain) {
      edit({
        ...draft,
        chains: draft.chains?.map((c) =>
          c.id === w.data?.chain
            ? { ...c, hops: c.hops.map((h, i) => (i === w.data?.index ? '' : h)) }
            : c,
        ),
      })
    } else connect(source, '')
  }
  function shortcuts(e: KeyboardEvent) {
    if (
      e.defaultPrevented ||
      e.isComposing ||
      menu ||
      document.querySelector('[role=dialog],.tf-board[aria-busy=true]') ||
      (e.target instanceof HTMLElement &&
        (e.target.isContentEditable || e.target.closest('input,textarea,select,[role=textbox]')))
    )
      return
    const k = e.key.toLowerCase()
    const mod = e.ctrlKey || e.metaKey
    if (k === 'escape') {
      cancelled.current = true
      setStarting('')
      setMulti([])
      setEdge('')
      return
    }
    if (mod && (k === 'z' || k === 'y')) {
      undo(k === 'y' || e.shiftKey)
      setMulti([])
      setEdge('')
    } else if (mod && k === 'c' && !window.getSelection()?.toString()) copy(selectedIds)
    else if (mod && k === 'v') paste()
    else if (mod && k === 'a') setMulti(blocks.filter((b) => !b.hidden).map((b) => b.id))
    else if (k === 'delete') {
      const wire = edges.find((w) => w.id === edge)
      if (wire?.selectable) disconnect(wire)
      else if (!wire) {
        removeMany(selectedIds.filter((x) => !x.startsWith('frame:')))
        setMulti([])
      }
    } else return
    e.preventDefault()
  }
  const name = pathNames(draft, library, t)
  const previous = pathNames(doc.applied ?? draft, library, t)
  const used = targets(draft)
  const paths = new Map(used.map((id) => [id, dependencies(draft, id)]))
  function accepts(source: string, target: string, handle?: string | null) {
    source = outbound(source)
    target = inbound(target)
    if (!source || !target || source === target || !ordered.includes(target)) return false
    const group = draft.groups?.find((g) => g.id === source)
    if (group)
      return exits.has(target) && !group.members.includes(target) && (!handle || handle === 'member-in')
    if (handle === 'member-in') return false
    const chain = draft.chains?.find((c) => c.id === source)
    if (chain) {
      const seen = new Set(dependencies(draft, chain.id))
      return (
        chain.hops.length < 8 &&
        !target.startsWith('chain:') &&
        !target.startsWith('action:') &&
        dependencies(draft, target).every(
          (id) =>
            !seen.has(id) &&
            (!chain.hops.length || !['tuic', 'hysteria2'].includes(exits.get(id)?.type ?? '')),
        )
      )
    }
    return source === 'interface' || source === 'default' || draft.rules.some((r) => r.id === source)
  }
  function attach(source: string, target: string) {
    source = outbound(source)
    target = inbound(target)
    if (source.startsWith('group:'))
      edit({
        ...draft,
        groups: draft.groups?.map((g) =>
          g.id === source
            ? {
                ...g,
                members: [...g.members, target],
                selected: g.mode === 'select' ? g.selected || target : undefined,
              }
            : g,
        ),
      })
    else if (source.startsWith('chain:'))
      edit({
        ...draft,
        chains: draft.chains?.map((c) => (c.id === source ? { ...c, hops: [...c.hops, target] } : c)),
      })
    else connect(source, target)
  }
  const levels = new Map<string, number>()
  for (const c of draft.chains ?? [])
    c.hops.forEach((id, i) => {
      if (id) levels.set(id, Math.max(levels.get(id) ?? 0, i + 1))
    })
  for (const g of draft.groups ?? [])
    for (const id of g.members)
      levels.set(id, Math.max((levels.get(g.id) ?? 0) + 1, levels.get(id) ?? 0))

  const ordered = Array.from(
    new Set([
      ...used,
      ...(draft.chains ?? []).map((c) => c.id),
      ...(draft.groups ?? []).map((g) => g.id),
      ...levels.keys(),
      ...Object.keys(view.positions).filter((x) => x === 'action:direct' || x === 'action:reject'),
      ...view.nodes,
    ]),
  )
  const roots = new Set(used.filter((id) => paths.get(id)?.includes(selected)))
  const selectedRule = draft.rules.find((r) => r.id === selected)
  const highlighted = selectedRule?.nodeId ?? (selected === 'default' ? draft.defaultNodeId : '')
  const step = mobile ? 142 : 146
  const ruleX = mobile ? 36 : 294
  const offsetY = mobile ? step : 0
  const columns = new Map<number, string[]>()
  for (const id of ordered) {
    const depth = levels.get(id) ?? 0
    columns.set(depth, [...(columns.get(depth) ?? []), id])
  }
  // Large groups expand into a readable grid instead of one very tall column.
  // Eight cards per lane keep the canvas useful; collapsed groups render only
  // their summary card until the user explicitly expands them.
  const rowsPerLane = 8
  const depthX = new Map<number, number>()
  let nextColumnX = mobile ? 292 : 606
  for (const depth of Array.from(columns.keys()).sort((a, b) => a - b)) {
    depthX.set(depth, nextColumnX)
    const lanes = Math.max(1, Math.ceil((columns.get(depth)?.length ?? 0) / rowsPerLane))
    nextColumnX += lanes * 312
  }
  const mid =
    offsetY +
    (Math.max(draft.rules.length, ...Array.from(columns.values(), (c) => c.length - 1)) * step) / 2
  const ruleStart = mid - (draft.rules.length * step) / 2
  const oldRules = new Map(doc.applied?.rules.map((r) => [r.id, r]))
  function targetDetail(id: string) {
    const g = draft.groups?.find((g) => g.id === id)
    return g ? g.name + ' · ' + t(`canvas.${g.mode}`) : name(id)
  }
  function block(id: string, x: number, y: number, data: Content) {
    autoPositions[id] = { x, y }
    blocks.push({
      id,
      type: 'block',
      measured: measured.get(id),
      selected: multi.includes(id),
      position: view.positions[id] ?? { x, y },
      data: {
        ...data,
        more: (at) => open(at, id),
        compatible: accepts(starting, id, 'in'),
        memberCompatible: accepts(starting, id, 'member-in'),
        sets: draft.sets,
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
          setMulti([id])
          inspect(id)
        },
      },
      ariaLabel: data.label + ' ' + data.title,
      focusable: false,
      deletable: false,
    })
  }
  function wire(
    source: string,
    target: string,
    kind: 'route' | 'member' | 'miss' | 'hop' = 'route',
    chain?: string,
    index = 0,
  ) {
    if (!target) return
    if (!source) return
    const fixed = source === 'interface' || kind === 'miss'
    const member = kind === 'member'
    const id =
      (chain ? chain + '/' + index + '/' : member ? 'member/' : kind === 'miss' ? 'miss/' : '') +
      source +
      '/' +
      target
    const insert =
      chain && index > 0 && (draft.chains?.find((c) => c.id === chain)?.hops.length ?? 8) < 8
        ? () => pick('insert/' + chain, undefined, undefined, index)
        : undefined
    const active =
      edge === id ||
      [source, target].includes(selected) ||
      (selected === 'interface' && source === 'default') ||
      roots.has(target) ||
      (fixed &&
        (target === 'default'
          ? roots.has(draft.defaultNodeId)
          : draft.rules.some((r) => r.id === target && roots.has(r.nodeId))))
    const color = active ? 'var(--accent)' : member ? 'var(--tf-member)' : 'var(--wire)'
    edges.push({
      id,
      source,
      target,
      type: 'orthogonal',
      sourceHandle: member ? 'member' : kind === 'miss' ? 'miss' : 'out',
      targetHandle: member ? 'member-in' : kind === 'miss' ? 'order' : 'in',
      data: {
        member,
        chain,
        index,
        insert,
        originalSource: source,
        originalTarget: target,
        points: view.bends?.[id] ?? [],
        stop: endDrag,
        move: (i: number, x: number, y: number) =>
          changePoint(
            id,
            (view.bends?.[id] ?? []).map((p, j) => (i === j ? atFlow({ x, y }) : p)),
            true,
          ),
      },
      reconnectable: fixed || chain || member ? false : 'target',
      deletable: false,
      selectable: !fixed,
      selected: edge === id,
      focusable: !fixed,
      style: {
        stroke: color,
        strokeWidth: active ? 2.5 : 1.7,
        strokeDasharray: member ? '5 4' : undefined,
      },
      markerEnd: member ? undefined : { type: MarkerType.ArrowClosed, color, width: 16, height: 16 },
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
      title:
        draft.sets?.find((s) => s.id === r.value)?.name ||
        condition(r) ||
        (isIP(r) ? t('canvas.newRule') : t('canvas.fill')),
      label: t(r.direction === 'device' ? 'canvas.deviceSet' : `canvas.${r.direction}`),
      detail: (r.nodeId && issue(r.id)) || targetDetail(r.nodeId),
      previous:
        old && doc.runningRevision ? t('canvas.activePath') + ' · ' + previous(old.nodeId) : undefined,
      pending:
        !empty && (JSON.stringify(r) !== JSON.stringify(old) || doc.applied?.rules[i]?.id !== r.id),
    })
    if (i === 0) wire('interface', r.id)
    wire(r.id, draft.rules[i + 1]?.id ?? 'default', 'miss')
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
  if (!draft.rules.length) wire('interface', 'default')
  wire('default', draft.defaultNodeId)
  for (const group of draft.groups ?? [])
    for (const member of group.members) wire(group.id, member, 'member')
  for (const chain of draft.chains ?? [])
    chain.hops.forEach((h, i) => wire(i ? chain.hops[i - 1] : chain.id, h, 'hop', chain.id, i))
  ordered.forEach((id) => {
    const depth = levels.get(id) ?? 0
    const column = columns.get(depth)!
    const i = column.indexOf(id)
    const lane = Math.floor(i / rowsPerLane)
    const row = i % rowsPerLane
    const rows = Math.min(rowsPerLane, column.length - lane * rowsPerLane)
    const depthStart = depthX.get(depth) ?? (mobile ? 292 : 606)
    const node = exits.get(id)
    const g = draft.groups?.find((x) => x.id === id)
    const chain = draft.chains?.find((x) => x.id === id)
    const status = doc.groupStatus?.find((x) => x.id === id && !x.chainId)
    const action = id.startsWith('action:')
    const kind = g ? 'group' : chain ? 'chain' : action ? 'action' : 'exit'
    const groupExpanded = g ? expandedGroups.includes(id) : false
    const detail = g
      ? g.members.length === 0
        ? t('canvas.empty_group')
        : t('canvas.groupMemberCount', { count: g.members.length })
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
    block(id, depthStart + lane * 312, mid + (row - (rows - 1) / 2) * step, {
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
      expanded: g ? groupExpanded : undefined,
      toggleMembers: g
        ? () =>
            setExpandedGroups((current) =>
              current.includes(id) ? current.filter((value) => value !== id) : [...current, id],
            )
        : undefined,
    })
  })
  // A group shows one compact summary card by default, even when it contains
  // dozens of members. Only a node with no other visible reference is hidden;
  // expanding the group or selecting it reveals its members again.
  const groupHidden = new Map<string, string>()
  const usedOutsideGroups = new Set<string>([
    ...used,
    ...(draft.chains ?? []).flatMap((c) => c.hops),
    ...(draft.groups ?? [])
      .filter((g) => expandedGroups.includes(g.id))
      .flatMap((g) => g.members),
  ])
  if (selected) usedOutsideGroups.add(selected)
  const collapsedGroups = new Set<string>()
  for (const g of draft.groups ?? []) {
    if (expandedGroups.includes(g.id)) continue
    collapsedGroups.add(g.id)
    for (const member of g.members) {
      if (!usedOutsideGroups.has(member) && !groupHidden.has(member)) groupHidden.set(member, g.id)
    }
  }
  for (const w of edges) {
    if (w.data?.member && (collapsedGroups.has(w.source) || groupHidden.has(w.target))) w.hidden = true
  }
  const hiddenBy = new Map<string, string>()
  frames.forEach((f, i) => {
    const chain = draft.chains?.find((c) => f.items.includes(c.id))
    const output = chain?.hops.at(-1)
    const details = chain
      ? chain.hops.length + ' → ' + name(output ?? '')
      : f.items.length + ' · ' + t('canvas.references')
    if (f.collapsed)
      for (const id of f.items) {
        const external =
          !id.startsWith('chain:') &&
          (draft.defaultNodeId === id ||
            draft.rules.some((r) => r.nodeId === id && !f.items.includes(r.id)) ||
            draft.groups?.some((g) => g.members.includes(id) && !f.items.includes(g.id)) ||
            draft.chains?.some((c) => c.hops.includes(id) && !f.items.includes(c.id)))
        if (!external && !hiddenBy.has(id) && !frames.some((x) => x.id !== f.id && x.items.includes(id)))
          hiddenBy.set(id, f.id)
      }
    block(f.id, ruleX + 312, mid + step * (i + 1), {
      kind: 'frame',
      frame: f,
      title: f.name,
      label: details,
      detail: f.inLabel + ' → ' + f.outLabel,
    })
    const b = blocks.at(-1)!
    b.data.inspect = () => setMulti([f.id])
    if (!f.collapsed) {
      const anchor = blocks.find((x) => x.id === (f.input || f.items[0]))
      if (anchor) {
        b.position = { x: anchor.position.x, y: anchor.position.y - 132 }
        autoPositions[f.id] = {
          x: autoPositions[anchor.id]?.x ?? anchor.position.x,
          y: (autoPositions[anchor.id]?.y ?? anchor.position.y) - 132,
        }
      }
    }
  })
  for (const b of blocks) if (hiddenBy.has(b.id) || groupHidden.has(b.id)) b.hidden = true
  const obstacles = blocks
    .filter((b) => !b.hidden)
    .map((b) => ({
      id: b.id,
      ...b.position,
      width: b.measured?.width ?? (mobile ? 218 : 244),
      height: b.measured?.height ?? (mobile ? 120 : 108),
    }))
  for (const w of edges) {
    if (w.data) w.data.obstacles = obstacles
    const a = hiddenBy.get(w.source),
      b = hiddenBy.get(w.target)
    if (a && a === b) {
      w.hidden = true
      continue
    }
    if (a) {
      w.source = a
      w.sourceHandle = 'out'
      w.reconnectable = false
    }
    if (b) {
      w.target = b
      w.targetHandle = 'in'
    }
  }
  useEffect(() => {
    window.addEventListener('keydown', shortcuts)
    return () => window.removeEventListener('keydown', shortcuts)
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
    if (added && !hasViewport && !selected) requestAnimationFrame(() => void flow?.fitView(fit))
    const observer = new ResizeObserver(() => {
      const api = flow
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
  }, [selected, focus, blocks.length, hasViewport, mobile, flow])

  const fitAll = () => {
    fitVisible()
  }
  const zoomBy = async (increase: boolean) => {
    const api = flow
    if (!api) return
    if (increase) await api.zoomIn()
    else await api.zoomOut()
    layout({ ...view, viewport: api.getViewport() }, false)
  }
  return (
    <div
      onDoubleClick={(e) => {
        if (e.target instanceof Element && e.target.classList.contains('react-flow__pane'))
          cards({ x: e.clientX, y: e.clientY })
      }}
      className="tf-flow"
      ref={container}
      onDragOver={(e) => {
        if (e.dataTransfer.types.includes(transferType)) e.preventDefault()
      }}
      onDrop={(e) => {
        const id = e.dataTransfer.getData(transferType)
        if (!flow || !exits.has(id)) return
        e.preventDefault()
        dropNode(id, flow.screenToFlowPosition({ x: e.clientX, y: e.clientY }))
      }}
    >
      <ReactFlow<Block, Edge>
        nodes={blocks}
        edges={edges}
        nodeTypes={types}
        edgeTypes={edgeTypes}
        connectionLineType={ConnectionLineType.Step}
        zoomOnDoubleClick={false}
        onPaneContextMenu={(e) => {
          e.preventDefault()
          open({ x: e.clientX, y: e.clientY })
        }}
        onNodeContextMenu={(e, n) => {
          e.preventDefault()
          open({ x: e.clientX, y: e.clientY }, n.id)
        }}
        onSelectionContextMenu={(e, nodes) => {
          e.preventDefault()
          open(
            { x: e.clientX, y: e.clientY },
            '',
            undefined,
            nodes.map((n) => n.id),
          )
        }}
        onEdgeContextMenu={(e, w) => {
          e.preventDefault()
          open({ x: e.clientX, y: e.clientY }, '', w)
        }}
        onNodeDoubleClick={(_, node) => {
          const f = frameById(node.id)
          if (f) putFrame({ ...f, collapsed: !f.collapsed })
        }}
        onNodeDragStop={endDrag}
        onSelectionDragStop={endDrag}
        onConnectStart={(_, info) => {
          cancelled.current = false
          setStarting(info.nodeId ?? '')
        }}
        onReconnectStart={(_, w) => {
          cancelled.current = false
          setStarting(w.source)
        }}
        onReconnectEnd={() => setStarting('')}
        forceColorMode={theme}
        onInit={(api) => {
          setFlow(api)
          setZoom(api.getZoom())
        }}
        fitView={!view.viewport}
        fitViewOptions={fit}
        defaultViewport={view.viewport}
        autoPanOnNodeDrag={false}
        minZoom={0.15}
        maxZoom={2}
        deleteKeyCode={null}
        multiSelectionKeyCode={['Control', 'Meta']}
        selectionKeyCode="Shift"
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
          const selection = changes.getByType('select')
          if (selection.length) {
            setMulti((prev) => {
              const next = new Set(prev)
              for (const change of selection) {
                if (change.selected) next.add(change.id)
                else next.delete(change.id)
              }
              return [...next]
            })
            setEdge('')
          }
          const positions = { ...view.positions }
          let moved = false
          for (const c of changes) {
            if (c.type === 'position' && c.position) {
              let y = c.position.y
              let distance = 9 / zoom
              if (changes.getByType('position').length === 1)
                for (const w of edges) {
                  const from = w.source === c.id
                  if (
                    w.sourceHandle === 'miss' ||
                    w.sourceHandle === 'member' ||
                    (!from && w.target !== c.id)
                  )
                    continue
                  const neighbor = blocks.find((b) => b.id === (from ? w.target : w.source))
                  if (!neighbor) continue
                  const anchor = (id: string, src: boolean) => {
                    const handles =
                      flow?.getInternalNode(id)?.internals.handleBounds?.[src ? 'source' : 'target']
                    const h =
                      handles?.find((h) => h.id === (src ? w.sourceHandle : w.targetHandle)) ??
                      handles?.[0]
                    return h ? h.y + h.height / 2 : (measured.get(id)?.height ?? 108) / 2
                  }
                  const aligned = neighbor.position.y + anchor(neighbor.id, !from) - anchor(c.id, from)
                  if (Math.abs(c.position.y - aligned) < distance) {
                    distance = Math.abs(c.position.y - aligned)
                    y = aligned
                  }
                }
              positions[c.id] = { ...c.position, y }
              moved = true
            }
          }
          if (moved) layout({ ...view, positions }, true, true)
        }}
        onMove={(_, v) => setZoom(v.zoom)}
        onMoveEnd={(event, viewport) => {
          if (event) layout({ ...view, viewport }, false)
        }}
        onPaneClick={() => {
          setMulti([])
          setEdge('')
          inspect('')
        }}
        onEdgeClick={(_, e) => {
          if (e.selectable) {
            setEdge(e.id)
            setMulti([])
          }
        }}
        isValidConnection={(c) => accepts(c.source, c.target, c.targetHandle)}
        onConnectEnd={(event, state) => {
          setStarting('')
          if (cancelled.current) return
          if (!state.fromNode || state.fromHandle?.type !== 'source' || state.toNode || !flow) return
          const pointer = 'changedTouches' in event ? event.changedTouches[0] : event
          if (!pointer) return
          const pane = document.elementFromPoint(pointer.clientX, pointer.clientY)
          if (!pane?.closest('.react-flow__pane') || pane.closest('.react-flow__node')) return
          const point = flow.screenToFlowPosition({ x: pointer.clientX, y: pointer.clientY })
          const source = outbound(state.fromNode.id)
          const hop = draft.chains?.find((c) => c.id === source)?.hops.length
          if (hop === 8) return
          pick(
            source.startsWith('group:') ? 'member/' + source : source,
            new DOMRect(pointer.clientX, pointer.clientY, 0, 0),
            point,
            hop,
          )
        }}
        onConnect={(c) => {
          setEdge('')
          if (!cancelled.current) attach(c.source, c.target)
        }}
        onReconnect={(old, c) => {
          setEdge('')
          if (!cancelled.current)
            connect(String(old.data?.originalSource ?? old.source), inbound(c.target))
        }}
        reconnectRadius={14}
        aria-label={t('canvas.title')}
      >
        <Background color="var(--dots)" gap={19} size={1.25} />
      </ReactFlow>
      {repair && (
        <RepairDialog
          template={repair.template}
          library={exits}
          close={() => setRepair(undefined)}
          insert={(repaired) => {
            setRepair(undefined)
            insertTemplate(repaired, repair.point)
          }}
        />
      )}
      {frameEditor && (
        <FrameDialog
          initial={frameEditor}
          {...ports(frameEditor.items)}
          name={(id) => {
            const r = ruleById(id)
            return r ? condition(r) : name(id)
          }}
          save={putFrame}
          close={() => editFrame(undefined)}
        />
      )}
      {menu && <CanvasMenu key={String(menu.search)} menu={menu} close={() => showMenu(undefined)} />}
      <div className="tf-zoom">
        <button
          title={t('canvas.undo')}
          disabled={!history.past.length}
          onClick={() => {
            setMulti([])
            setEdge('')
            undo()
          }}
        >
          <Undo2 size={16} />
        </button>
        <button
          title={t('canvas.redo')}
          disabled={!history.future.length}
          onClick={() => {
            setMulti([])
            setEdge('')
            undo(true)
          }}
        >
          <Redo2 size={16} />
        </button>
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
        <button title={t('canvas.arrange')} onClick={arrange}>
          <LayoutGrid size={16} />
        </button>
        {edge && edges.some((e) => e.id === edge && e.selectable) && (
          <button
            onClick={() => {
              const w = edges.find((w) => w.id === edge)
              if (w?.selectable) disconnect(w)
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
