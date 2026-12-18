import { capture, instantiate, missingBindings } from './subgraphs'
import { uid } from './editing'
import { FrameDialog, RepairDialog } from './FrameDialog'
import type { Frame, Template } from '../../lib/policy'
import { setKinds } from '../../lib/policy'
import { CanvasMenu, type Choice, type Menu } from './CanvasMenu'
import { copyRules, moveRule, type History } from './editing'
import { Wire } from './Wire'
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
  Globe2,
  Scan,
  Minus,
  Plus,
  LayoutGrid,
  Layers,
  Route,
  Undo2,
  Redo2,
  ShieldBan,
  ArrowUpRight,
  Box,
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
import {
  InterfaceCard,
  ChainCard,
  More,
  type RouteList,
  type HopList,
  type RouteRow,
} from './RouteCards'
import {
  arrangeTargets,
  chainHeight,
  firstPort,
  portSource,
  rowHeight,
  targetHeight,
  targetX,
  visibleTargets,
} from './canvasLayout'
import { type Pick } from './TargetPicker'

type Content = {
  more?: (at: Point) => void
  compatible?: boolean
  stacked?: boolean
  frame?: Frame
  kind: 'frame' | 'interface' | 'exit' | 'group' | 'chain' | 'action'
  label: string
  title: string
  detail: string
  routes?: RouteList
  path?: HopList
  unused?: boolean
}
type Block = Node<Content & { issue?: string; active: boolean; inspect: () => void }, 'block'>

function FlowBlock({ data, id }: NodeProps<Block>) {
  const { t } = useI18n()
  const Icon = data.frame
    ? Box
    : data.kind === 'group'
      ? Layers
      : data.kind === 'exit'
        ? Globe2
        : id === 'action:direct'
          ? ArrowUpRight
          : id === 'action:reject'
            ? ShieldBan
            : Route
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
      {!data.routes && (
        <Handle
          className={data.compatible ? 'tf-compatible' : ''}
          id="in"
          type="target"
          position={data.stacked ? Position.Right : Position.Left}
          isConnectable={!data.frame || !!data.frame.input}
        />
      )}
      {data.routes ? (
        <InterfaceCard {...data} routes={data.routes} id={id} />
      ) : data.path ? (
        <ChainCard {...data} path={data.path} id={id} />
      ) : (
        <div className="tf-destination">
          <span className="tf-symbol" title={data.label}>
            <Icon size={18} />
          </span>
          <button
            type="button"
            title={data.label + ' · ' + data.title + ' · ' + data.detail}
            onClick={(e) => {
              if (!e.ctrlKey && !e.metaKey && !e.shiftKey) data.inspect()
            }}
            aria-pressed={data.active}
          >
            <strong>{data.title}</strong>
            <small>{data.detail}</small>
          </button>
          {data.issue && <AlertCircle size={15} className="text-warning" />}
          {data.unused && <span className="sr-only">{t('canvas.unused')}</span>}
          <More open={data.more} label={data.title} />
        </div>
      )}
      {data.frame?.output && (
        <Handle id="out" type="source" position={Position.Right} title={data.frame.outLabel} />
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
  addRule: (d?: Rule['direction']) => void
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
  const [folded, setFolded] = useState<Record<string, boolean>>({})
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
  const outbound = (id: string, handle?: string | null) =>
    frameById(id)?.output ?? portSource(id, handle)
  const ruleById = (id: string) => draft.rules.find((r) => r.id === id)
  const ports = (items: string[]) => ({
    inputs: items
      .filter((id) => !ruleById(id))
      .sort((a, b) => Number(b.startsWith('chain:')) - Number(a.startsWith('chain:'))),
    outputs: items.filter((id) => ruleById(id) || id.startsWith('chain:')),
  })
  function createFrame(ids: string[]) {
    const items = ids.filter(
      (id) => id !== 'interface' && id !== 'default' && !id.startsWith('frame:'),
    )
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
  // Collapsed frames and internal chain hops must not expand the fit bounds.
  function fitVisible() {
    void flow?.fitView({ ...fit, nodes: blocks.filter((b) => !b.hidden).map(({ id }) => ({ id })) })
  }
  function copy(ids: string[]) {
    setClipboard(copyRules(draft.rules, ids))
  }
  function paste() {
    if (!clipboard.length) return
    const extra = copyRules(
      clipboard,
      clipboard.map((r) => r.id),
    )
    edit({ ...draft, rules: [...draft.rules, ...extra] })
    inspect('')
    setMulti(extra.map((r) => r.id))
    setEdge('')
  }
  const cards = (at: Point) => {
    const point = atFlow(at)
    const choices: Choice[] = [
      ...(
        ['source', 'destination', 'domain', 'suffix', 'keyword', 'geoip', ...setKinds] as const
      ).map((d) => ({
        label: t('canvas.rule') + ' · ' + t(d === 'device' ? 'canvas.deviceSet' : `canvas.${d}`),
        run: () => addRule(d),
      })),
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
              templates: [
                ...templates.filter((x) => x.frame.id !== frame.id),
                capture(frame, draft),
              ],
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
            selection
              ? 'canvas.deleteSelection'
              : ruleIndex >= 0
                ? 'canvas.delete'
                : 'canvas.remove',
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
        { label: t('canvas.addRule'), run: () => addRule() },
        {
          label: t('canvas.paste'),
          disabled: !clipboard.length,
          key: 'Ctrl V',
          run: paste,
        },
        { label: t('canvas.arrange'), run: arrange },
      )
    }
    showMenu({ at, choices })
  }
  function disconnect(w: Edge) {
    setEdge('')
    connect(String(w.data?.originalSource ?? w.source), '')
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
    else if (mod && k === 'a')
      setMulti([
        ...blocks.filter((b) => !b.hidden).map((b) => b.id),
        ...draft.rules.map((r) => r.id),
      ])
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
    target = inbound(target)
    if (!source || !target || source === target || !ordered.includes(target)) return false
    if (handle && handle !== 'in') return false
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
    return source === 'default' || draft.rules.some((r) => r.id === source)
  }
  function attach(source: string, target: string) {
    target = inbound(target)
    if (source.startsWith('chain:'))
      edit({
        ...draft,
        chains: draft.chains?.map((c) =>
          c.id === source ? { ...c, hops: [...c.hops, target] } : c,
        ),
      })
    else connect(source, target)
  }
  const ordered = visibleTargets(draft, used, view.nodes, view.positions)
  const roots = new Set(used.filter((id) => paths.get(id)?.includes(selected)))
  const selectedRule = draft.rules.find((r) => r.id === selected)
  const highlighted = selectedRule?.nodeId ?? (selected === 'default' ? draft.defaultNodeId : '')
  const rows = [...draft.rules.map((r) => r.nodeId), draft.defaultNodeId]
  const sizes = new Map(
    (draft.chains ?? []).map((c) => [
      c.id,
      chainHeight(c.hops.length, c.hops.length > 0 && !!folded[c.id]),
    ]),
  )
  const positions = arrangeTargets(
    rows,
    ordered.map((id) => ({ id, height: sizes.get(id) ?? targetHeight })),
    mobile,
  )
  const oldRules = new Map(doc.applied?.rules.map((r) => [r.id, r]))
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
        stacked:
          mobile &&
          !data.frame &&
          (view.positions[id]?.x ?? x) < (view.positions.interface?.x ?? 0) + 350,
        compatible: accepts(starting, id, 'in'),
        issue: id === 'interface' ? undefined : issue(id),
        active: selected === id || highlighted === id || roots.has(id),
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
  function wire(source: string, target: string) {
    if (!target) return
    const id = source + '/' + target
    const active =
      edge === id ||
      [source, target, 'interface'].includes(selected) ||
      multi.includes(source) ||
      (!highlighted && roots.has(target))
    const color = active ? 'var(--accent)' : 'var(--wire)'
    edges.push({
      id,
      source: 'interface',
      target,
      type: 'orthogonal',
      sourceHandle: source,
      targetHandle: 'in',
      data: {
        originalSource: source,
        lane: Math.max(0, used.length - 1 - used.indexOf(target)),
        points: view.bends?.[id] ?? [],
        stop: endDrag,
        move: (i: number, x: number, y: number) =>
          changePoint(
            id,
            (view.bends?.[id] ?? []).map((p, j) => (j === i ? atFlow({ x, y }) : p)),
            true,
          ),
      },
      reconnectable: 'target',
      deletable: false,
      selectable: true,
      selected: edge === id,
      focusable: true,
      style: { stroke: color, strokeWidth: active ? 2.25 : 1.7 },
      markerEnd: { type: MarkerType.ArrowClosed, color, width: 14, height: 14 },
    })
  }
  function route(r: Rule | undefined, i: number): RouteRow {
    const id = r?.id ?? 'default'
    const target = r ? r.nodeId : draft.defaultNodeId
    const old = r ? oldRules.get(id) : undefined
    const before = r ? old?.nodeId : doc.applied?.defaultNodeId
    const error = r && !condition(r).trim() ? t('canvas.fill') : issue(r ? id : 'interface')
    wire(id, target)
    return {
      id,
      rule: r,
      target,
      label: r
        ? t(r.direction === 'device' ? 'canvas.deviceSet' : `canvas.${r.direction}`)
        : t('canvas.default'),
      title: r
        ? draft.sets?.find((s) => s.id === r.value)?.name ||
          condition(r) ||
          (isIP(r) ? t('canvas.newRule') : t('canvas.fill'))
        : t('canvas.other'),
      detail: name(target),
      previous:
        doc.runningRevision && before
          ? t('canvas.activePath') + ' · ' + previous(before)
          : undefined,
      pending: r
        ? JSON.stringify(r) !== JSON.stringify(old) || doc.applied?.rules[i]?.id !== r.id
        : target !== before,
      issue: error,
      editing: focus === id,
      edit: r && !setKinds.some((kind) => kind === r.direction) ? () => focusRule(id) : undefined,
      patch: (next) => patchRule(id, next),
      active:
        selected === id ||
        multi.includes(id) ||
        edge === id + '/' + target ||
        (!!target && !highlighted && roots.has(target)),
      inspect: (extend) => {
        setEdge('')
        if (extend) {
          setMulti((ids) => (ids.includes(id) ? ids.filter((x) => x !== id) : [...ids, id]))
        } else {
          setMulti([id])
          inspect(id)
        }
      },
      more: (at) => open(at, id),
    }
  }
  block('interface', 0, 0, {
    kind: 'interface',
    title: draft.name || '—',
    label: t('nav.interfaces'),
    detail: doc.logicalName,
    routes: {
      rows: [...draft.rules.map(route), route(undefined, draft.rules.length)],
      sets: draft.sets,
      add: () => addRule(),
      done: () => focusRule(''),
      move: (id, step) => {
        const next = moveRule(draft, id, step)
        if (next !== draft) edit(next)
      },
      pick,
    },
  })
  function describe(id: string) {
    const group = draft.groups?.find((g) => g.id === id)
    if (group)
      return (
        t(`canvas.${group.mode}`) +
        ' · ' +
        t('canvas.groupMemberCount', { count: group.members.length })
      )
    const node = exits.get(id)
    return node
      ? node.type.toUpperCase() +
          ' · ' +
          (node.sources[0]?.subscriptionName ||
            t(node.detached ? 'canvas.detached' : 'canvas.manual'))
      : id === 'action:direct'
        ? 'DIRECT'
        : id === 'action:reject'
          ? 'REJECT'
          : id === 'action:original'
            ? t('canvas.notReady')
            : t(id ? 'canvas.missing_node' : 'canvas.choose')
  }
  ordered.forEach((id) => {
    const group = draft.groups?.find((x) => x.id === id)
    const chain = draft.chains?.find((x) => x.id === id)
    const status = group && doc.groupStatus?.find((x) => x.id === id && !x.chainId)
    const action = id.startsWith('action:')
    const { x, y } = positions[id]
    block(id, x, y, {
      kind: group ? 'group' : chain ? 'chain' : action ? 'action' : 'exit',
      title: name(id),
      label: group
        ? t('canvas.group')
        : chain
          ? t('canvas.hopCount', { count: chain.hops.length })
          : action
            ? t('canvas.action')
            : t('canvas.node'),
      detail:
        issue(id) ||
        (chain
          ? t('canvas.chain')
          : describe(id) + (status?.current ? ' · ' + name(status.current) : '')),
      unused: ![...paths.values()].some((ids) => ids.includes(id)),
      path: chain && {
        hops: chain.hops.map((h, i) => ({
          id: h,
          name: name(h),
          group: h.startsWith('group:'),
          detail: describe(h),
          issue: issue(h),
          open: () => {
            if (!h) return pick(id, undefined, undefined, i)
            setMulti([])
            setEdge('')
            inspect(h)
          },
        })),
        pick,
        folded: chain.hops.length > 0 && !!folded[id],
        toggle: () => setFolded((prev) => ({ ...prev, [id]: !prev[id] })),
      },
    })
  })
  const hiddenBy = new Map<string, string>()
  const lastTarget = Math.max(
    0,
    ...ordered.map((id) => positions[id].y + (sizes.get(id) ?? targetHeight)),
  )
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
        if (
          !external &&
          !hiddenBy.has(id) &&
          !frames.some((x) => x.id !== f.id && x.items.includes(id))
        )
          hiddenBy.set(id, f.id)
      }
    const at = f.collapsed && positions[f.input]
    block(f.id, at ? at.x : targetX, at ? at.y : lastTarget + 24 + 80 * i, {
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
  for (const b of blocks) if (hiddenBy.has(b.id)) b.hidden = true
  const obstacles = blocks
    .filter((b) => !b.hidden)
    .map((b) => ({
      id: b.id,
      ...b.position,
      width: b.measured?.width ?? (mobile ? 340 : b.data.routes ? 388 : 334),
      height: b.measured?.height ?? sizes.get(b.id) ?? targetHeight,
    }))
  for (const w of edges) {
    if (w.data) w.data.obstacles = obstacles
    // Even a legacy frame containing rule IDs leaves the interface's ports intact.
    const mapped = hiddenBy.get(w.target)
    if (mapped) {
      w.target = mapped
      w.targetHandle = 'in'
      w.reconnectable = false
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
  const phoneLayout = mobile && !view.viewport && !Object.keys(view.positions).length
  const phoneZoom = Math.min(1, (window.innerWidth - 38) / (370 + Math.min(6, used.length) * 6))
  const lastCount = useRef(blocks.length)
  useEffect(() => {
    const el = container.current
    if (!el) return
    const added = lastCount.current < blocks.length
    lastCount.current = blocks.length
    if (added && !mobile && !hasViewport && !selected)
      requestAnimationFrame(() => void flow?.fitView(fit))
    const observer = new ResizeObserver(() => {
      const api = flow
      if (!api) return
      if (!selected && !focus) return
      const key = focus || selected
      const index =
        key === 'default' ? draft.rules.length : draft.rules.findIndex((r) => r.id === key)
      const node = api.getNode(index >= 0 ? 'interface' : key)
      if (!node) return
      const { x, y, zoom } = api.getViewport()
      const left = x + node.position.x * zoom
      const top =
        y + (node.position.y + (index < 0 ? 0 : firstPort + (index - 0.5) * rowHeight)) * zoom
      const height = index < 0 ? (node.measured?.height ?? targetHeight) : rowHeight
      const dx =
        Math.max(12 - left, 0) +
        Math.min(el.clientWidth - 12 - left - (node.measured?.width ?? 218) * zoom, 0)
      const dy = Math.max(12 - top, 0) + Math.min(el.clientHeight - 60 - top - height * zoom, 0)
      if (dx || dy) void api.setViewport({ x: x + dx, y: y + dy, zoom })
    })
    observer.observe(el)
    return () => observer.disconnect()
  }, [selected, focus, blocks.length, hasViewport, mobile, flow, draft.rules])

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
          setStarting(outbound(info.nodeId ?? '', info.handleId))
        }}
        onReconnectStart={(_, w) => {
          cancelled.current = false
          setStarting(String(w.data?.originalSource ?? w.source))
        }}
        onReconnectEnd={() => setStarting('')}
        forceColorMode={theme}
        onInit={(api) => {
          setFlow(api)
          setZoom(api.getZoom())
        }}
        fitView={!view.viewport && !phoneLayout}
        fitViewOptions={fit}
        defaultViewport={
          view.viewport ?? (phoneLayout ? { x: 12, y: 15, zoom: phoneZoom } : undefined)
        }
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
                  if (!from && w.target !== c.id) continue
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
                  const aligned =
                    neighbor.position.y + anchor(neighbor.id, !from) - anchor(c.id, from)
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
        isValidConnection={(c) =>
          accepts(outbound(c.source, c.sourceHandle), c.target, c.targetHandle)
        }
        onConnectEnd={(event, state) => {
          setStarting('')
          if (cancelled.current) return
          if (!state.fromNode || state.fromHandle?.type !== 'source' || state.toNode || !flow)
            return
          const pointer = 'changedTouches' in event ? event.changedTouches[0] : event
          if (!pointer) return
          const pane = document.elementFromPoint(pointer.clientX, pointer.clientY)
          if (!pane?.closest('.react-flow__pane') || pane.closest('.react-flow__node')) return
          const point = flow.screenToFlowPosition({ x: pointer.clientX, y: pointer.clientY })
          const source = outbound(state.fromNode.id, state.fromHandle.id)
          if (!source) return
          const hop = draft.chains?.find((c) => c.id === source)?.hops.length
          if (hop === 8) return
          pick(
            source,
            new DOMRect(pointer.clientX, pointer.clientY, 0, 0),
            hop === undefined ? point : undefined,
            hop,
          )
        }}
        onConnect={(c) => {
          setEdge('')
          if (!cancelled.current) attach(outbound(c.source, c.sourceHandle), c.target)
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
      {menu && (
        <CanvasMenu key={String(menu.search)} menu={menu} close={() => showMenu(undefined)} />
      )}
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
