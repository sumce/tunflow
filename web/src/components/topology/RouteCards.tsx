import { Handle, Position, useUpdateNodeInternals } from '@xyflow/react'
import { useLayoutEffect, useState, type MouseEvent } from 'react'
import {
  AlertCircle,
  ChevronDown,
  ChevronUp,
  CornerDownRight,
  Ellipsis,
  Globe2,
  GripVertical,
  Layers,
  Link2,
  Network,
  Plus,
  ArrowRight,
  ChevronRight,
} from 'lucide-react'
import { useI18n } from '../../i18n/useI18n'
import type { MatchSet, Point, Rule } from '../../lib/policy'
import { Condition } from './Condition'
import type { Pick } from './TargetPicker'
import { hopHeight, rowHeight } from './canvasLayout'
import './routeCards.css'

type MenuAction = (at: Point) => void
export type RouteRow = {
  id: string
  rule?: Rule
  title: string
  label: string
  target: string
  detail: string
  issue?: string
  previous?: string
  pending?: boolean
  active: boolean
  inspect: (multi: boolean) => void
  more: MenuAction
  edit?: () => void
  patch?: (next: Partial<Rule>) => void
  editing?: boolean
}
export type RouteList = {
  rows: RouteRow[]
  sets?: MatchSet[]
  add: () => void
  done: () => void
  move: (id: string, step: number) => void
  pick: Pick
}
export type HopList = {
  hops: {
    id: string
    group: boolean
    name: string
    detail: string
    issue?: string
    open: () => void
  }[]
  folded: boolean
  toggle: () => void
  pick: Pick
}
export function More({ open, label }: { open?: MenuAction; label: string }) {
  const { t } = useI18n()
  return (
    <button
      type="button"
      className="tf-dots nodrag"
      title={t('canvas.more')}
      aria-label={label + ' · ' + t('canvas.more')}
      onClick={(e) => {
        e.stopPropagation()
        const rect = e.currentTarget.getBoundingClientRect()
        open?.({ x: rect.left, y: rect.bottom })
      }}
    >
      <Ellipsis size={17} />
    </button>
  )
}

type CardProps = {
  id: string
  title: string
  detail: string
  label: string
  inspect: () => void
  more?: MenuAction
  issue?: string
}

export function InterfaceCard({
  id,
  title,
  label,
  detail,
  more,
  inspect,
  routes,
}: CardProps & { routes: RouteList }) {
  const { t } = useI18n()
  const { rows, sets, add, done, move, pick } = routes
  const update = useUpdateNodeInternals()
  const order = JSON.stringify(rows.map((row) => row.id))
  // A reorder changes the handle positions without resizing the parent node.
  useLayoutEffect(() => {
    update(id)
  }, [id, order, update])
  const [drag, setDrag] = useState<{ from: number; to: number }>()
  const count = rows.length - 1
  return (
    <>
      <div className="tf-iface-head">
        <span className="tf-symbol">
          <Network size={22} />
        </span>
        <button className="tf-iface-name" onClick={inspect} title={t('canvas.details')}>
          <span>
            <strong title={title}>{title}</strong>
            <em>{label}</em>
          </span>
          <code>{detail}</code>
        </button>
        <More open={more} label={title} />
      </div>
      <div className="tf-rule-bar nodrag">
        <span>
          {t('canvas.rule')} <b>{count}</b>
        </span>
        <button onClick={add}>
          <Plus size={15} />
          {t('canvas.addRule')}
        </button>
      </div>
      {rows.map((row, i) => {
        const { rule } = row
        const number = String(i + 1).padStart(2, '0')
        const name = (rule ? number + ' · ' : '') + row.label + ' · ' + row.title
        const select = (e: MouseEvent) => row.inspect(e.ctrlKey || e.metaKey || e.shiftKey)
        return (
          <div
            key={row.id}
            data-route={row.id}
            style={{ height: rowHeight }}
            className={[
              'tf-port-row nodrag nopan',
              !rule && 'fallback',
              row.active && 'current',
              drag && drag.to === i && drag.from !== i && (i < drag.from ? 'before' : 'after'),
            ]
              .filter(Boolean)
              .join(' ')}
            onContextMenu={(e) => {
              e.preventDefault()
              e.stopPropagation()
              row.more({ x: e.clientX, y: e.clientY })
            }}
          >
            {rule ? (
              <button
                className="tf-rule-index"
                title={t('canvas.priority')}
                aria-label={t('canvas.priority') + ' ' + number}
                onKeyDown={(e) => {
                  if (e.key === 'ArrowUp' || e.key === 'ArrowDown') {
                    e.preventDefault()
                    e.stopPropagation()
                    move(row.id, e.key === 'ArrowDown' ? 1 : -1)
                  }
                }}
                onPointerDown={(e) => {
                  if (e.button || count < 2) return
                  e.currentTarget.setPointerCapture(e.pointerId)
                  setDrag({ from: i, to: i })
                }}
                onPointerMove={(e) => {
                  if (!e.currentTarget.hasPointerCapture(e.pointerId)) return
                  const rect = e.currentTarget.parentElement!.getBoundingClientRect()
                  const to = Math.max(
                    0,
                    Math.min(count - 1, i + Math.floor((e.clientY - rect.top) / rect.height)),
                  )
                  if (drag?.to !== to) setDrag({ from: i, to })
                }}
                onPointerUp={() => {
                  if (drag && drag.to !== i) move(row.id, drag.to - i)
                  setDrag(undefined)
                }}
                onLostPointerCapture={() => setDrag(undefined)}
              >
                <span>{number}</span>
                <GripVertical size={16} />
              </button>
            ) : (
              <CornerDownRight size={18} />
            )}
            {row.editing && rule && row.patch ? (
              <Condition sets={sets} compact focus rule={rule} patch={row.patch} done={done} />
            ) : (
              <>
                <div className="tf-condition">
                  <button title={row.issue || t('canvas.inspect')} onClick={select}>
                    <span>{row.label}</span>
                    {row.issue ? (
                      <AlertCircle size={13} />
                    ) : row.pending ? (
                      <i title={t('canvas.candidate')} aria-label={t('canvas.candidate')} />
                    ) : null}
                  </button>
                  <button title={row.title} onClick={rule && row.edit ? row.edit : select}>
                    {row.title}
                  </button>
                </div>
                <button
                  className={'tf-pick-route' + (row.target ? '' : ' empty')}
                  title={row.previous ? row.detail + '\n' + row.previous : row.detail}
                  aria-label={name + ' · ' + t('canvas.choose') + ' · ' + row.detail}
                  onClick={(e) => pick(row.id, e.currentTarget.getBoundingClientRect())}
                >
                  <span>{row.detail}</span>
                  <ChevronDown size={14} />
                </button>
              </>
            )}
            <More open={row.more} label={name} />
            <Handle
              id={row.id}
              title={name + ' → ' + row.detail}
              className={row.target ? 'tf-bound' : 'tf-open'}
              type="source"
              position={Position.Right}
            />
          </div>
        )
      })}
    </>
  )
}

export function ChainCard({
  id,
  title,
  label,
  inspect,
  more,
  issue,
  path,
}: CardProps & { path: HopList }) {
  const { t } = useI18n()
  const { hops, folded, toggle, pick } = path
  const size = hops.length
  const add = (anchor: Element) => pick(id, anchor.getBoundingClientRect(), undefined, size)
  const foldTitle = t(folded ? 'canvas.showHops' : 'canvas.hideHops')
  return (
    <>
      <div className="tf-chain-head">
        <span className="tf-symbol" title={t('canvas.chain')}>
          <Link2 size={19} />
        </span>
        <button className="tf-chain-title" onClick={inspect} title={issue || title}>
          <strong>{title}</strong>
          {issue && <AlertCircle size={15} />}
        </button>
        <span className="tf-hop-count">{label}</span>
        {size < 8 && (
          <Handle
            id="out"
            type="source"
            position={Position.Right}
            isConnectableEnd={false}
            className="tf-dots tf-append"
            role="button"
            tabIndex={0}
            title={t('canvas.addHop')}
            aria-label={t('canvas.addHop')}
            onClick={(e) => add(e.currentTarget)}
            onKeyDown={(e) => {
              if (e.key === 'Enter' || e.key === ' ') {
                e.preventDefault()
                add(e.currentTarget)
              }
            }}
          >
            <Plus size={16} />
          </Handle>
        )}
        {size > 0 && (
          <button
            className="tf-dots nodrag"
            onClick={toggle}
            title={foldTitle}
            aria-label={foldTitle}
            aria-expanded={!folded}
          >
            {folded ? <ChevronDown size={17} /> : <ChevronUp size={17} />}
          </button>
        )}
        <More open={more} label={title} />
      </div>
      {folded && size > 0 ? (
        <button
          className="tf-chain-summary nodrag"
          onClick={toggle}
          title={hops.map((h) => h.name).join(' → ')}
        >
          <span>{hops[0].name}</span>
          {size > 1 && (
            <>
              <ArrowRight size={16} />
              {size > 2 && (
                <>
                  …<ArrowRight size={16} />
                </>
              )}
              <span>{hops[size - 1].name}</span>
            </>
          )}
        </button>
      ) : (
        <div className="tf-hop-list nodrag">
          {hops.map((hop, i) => {
            const last = i === size - 1
            const role = t(!i ? 'canvas.entry' : last ? 'canvas.exit' : 'canvas.relay')
            const Icon = hop.group ? Layers : Globe2
            return (
              <div
                className={'tf-chain-stop' + (last && i ? ' final' : '')}
                style={{ height: hopHeight }}
                key={i}
              >
                <span className="tf-step">{i + 1}</span>
                <button
                  className="tf-hop-name"
                  onClick={hop.open}
                  title={hop.issue || hop.name + ' · ' + hop.detail}
                >
                  <span>
                    <Icon size={15} />
                    <strong>{hop.name}</strong>
                  </span>
                  <small>{hop.issue || hop.detail}</small>
                </button>
                <span className="tf-stop-role">{role}</span>
                <button
                  className="tf-dots"
                  title={t('canvas.replaceNode')}
                  aria-label={role + ' · ' + t('canvas.replaceNode')}
                  onClick={(e) => pick(id, e.currentTarget.getBoundingClientRect(), undefined, i)}
                >
                  <ChevronRight size={16} />
                </button>
                {!last && size < 8 && (
                  <button
                    className="tf-in-between"
                    title={t('canvas.insertHop')}
                    aria-label={t('canvas.insertHop') + ' · ' + (i + 1)}
                    onClick={(e) =>
                      pick(
                        'insert/' + id,
                        e.currentTarget.getBoundingClientRect(),
                        undefined,
                        i + 1,
                      )
                    }
                  >
                    <Plus size={13} />
                  </button>
                )}
              </div>
            )
          })}
          {!size && (
            <button
              className="tf-first-hop"
              style={{ height: hopHeight }}
              onClick={(e) => add(e.currentTarget)}
            >
              <Plus size={15} />
              {t('canvas.addHop')}
            </button>
          )}
        </div>
      )}
    </>
  )
}
