import {
  ArrowDown,
  ArrowUp,
  Check,
  Globe2,
  GripVertical,
  Play,
  Plus,
  Square,
  Trash2,
  Unlink,
  X,
} from 'lucide-react'
import { useState } from 'react'
import { Link } from 'react-router-dom'
import { useI18n } from '../../i18n/useI18n'
import type { VirtualInterface } from '../../lib/interfaces'
import type { ProxyNode } from '../../lib/nodes'
import type { Policy, PolicyDocument, Rule } from '../../lib/policy'
import { transferType } from './PolicyFlow'

type Props = {
  selected: string
  item: VirtualInterface
  doc: PolicyDocument
  library: ProxyNode[]
  issue: (id: string) => string | undefined
  inspect: (id: string) => void
  connect: (source: string, target: string) => void
  change: (next: Policy) => void
  pin: (id: string) => void
  remove: () => void
  toggle: () => void
}

export function Inspector({
  selected,
  item,
  doc,
  library,
  issue,
  inspect,
  connect,
  change,
  pin,
  remove,
  toggle,
}: Props) {
  const { t } = useI18n()
  const [query, setQuery] = useState('')
  const { draft, layout } = doc
  const i = draft.rules.findIndex((r) => r.id === selected)
  const rule = draft.rules[i]
  const node = library.find((n) => n.id === selected)
  const picker = selected === 'library'
  const choices = library.filter((n) =>
    (n.name + ' ' + n.type).toLowerCase().includes(query.toLowerCase()),
  )
  const title = picker
    ? t('canvas.library')
    : rule
      ? t('canvas.rule')
      : node
        ? t('canvas.node')
        : selected === 'default'
          ? t('canvas.default')
          : t('canvas.details')
  const target = rule ? rule.nodeId : draft.defaultNodeId
  const refs = draft.rules.filter((r) => r.nodeId === selected)
  const problem = issue(rule ? rule.id : 'interface')
  const patch = (props: Partial<Rule>) =>
    change({ ...draft, rules: draft.rules.map((r) => (r.id === selected ? { ...r, ...props } : r)) })
  const move = (step: number) => {
    const rules = draft.rules.slice()
    rules.splice(i, 1)
    rules.splice(i + step, 0, rule)
    change({ ...draft, rules })
  }
  const sourceLinks = (
    <>
      <Link to="/nodes">{t('canvas.addNode')}</Link>
      <Link to="/subscriptions">{t('nav.subscriptions')}</Link>
    </>
  )
  return (
    <aside className="tf-inspector" aria-label={title}>
      <div className="tf-inspector-head">
        <h2>
          {title}
          {rule && ' · ' + String(i + 1).padStart(2, '0')}
        </h2>
        <button className="tf-tool" onClick={() => inspect('')} aria-label={t('canvas.close')}>
          <X size={18} />
        </button>
      </div>
      {picker ? (
        <>
          <input
            type="search"
            placeholder={t('canvas.search')}
            aria-label={t('canvas.search')}
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
          <div className="tf-picker">
            {choices.map((n) => {
              const added = layout.nodes.includes(n.id)
              return (
                <button
                  key={n.id}
                  draggable
                  onDragStart={(e) => e.dataTransfer.setData(transferType, n.id)}
                  onClick={() => (added ? inspect(n.id) : pin(n.id))}
                  title={t(added ? 'canvas.onCanvas' : 'canvas.pin')}
                >
                  <GripVertical size={15} />
                  <span>
                    <strong>{n.name}</strong>
                    <small>
                      {n.type.toUpperCase()} ·{' '}
                      {n.sources[0]?.subscriptionName ||
                        t(n.detached ? 'canvas.detached' : 'canvas.manual')}
                    </small>
                  </span>
                  {added ? <Check size={16} /> : <Plus size={16} />}
                </button>
              )
            })}
            {!choices.length && <p>{t(library.length ? 'canvas.noMatches' : 'canvas.emptyNodes')}</p>}
          </div>
          <div className="flex gap-4">{sourceLinks}</div>
        </>
      ) : node ? (
        <>
          <h3>
            <Globe2 size={18} />
            {node.name}
          </h3>
          <dl>
            <dt>{t('canvas.protocol')}</dt>
            <dd>{node.type.toUpperCase()}</dd>
            <dt>{t('canvas.from')}</dt>
            <dd>
              {node.sources.map((s) => s.subscriptionName || t('canvas.manual')).join(' · ') ||
                t('canvas.detached')}
            </dd>
          </dl>
          <section>
            <h3>{t('canvas.references')}</h3>
            {refs.map((r) => (
              <button className="tf-tool" key={r.id} onClick={() => inspect(r.id)}>
                {r.cidr || t('canvas.newRule')}
              </button>
            ))}
            {draft.defaultNodeId === selected && (
              <button className="tf-tool" onClick={() => inspect('default')}>
                {t('canvas.default')}
              </button>
            )}
            {!refs.length && draft.defaultNodeId !== selected && <p>{t('canvas.unreferenced')}</p>}
          </section>
          <button className="tf-tool destructive" onClick={remove}>
            <Trash2 size={16} />
            {t('canvas.remove')}
          </button>
        </>
      ) : (
        <>
          {rule ? (
            <>
              <label>
                {t('canvas.match')}
                <select
                  value={rule.direction}
                  onChange={(e) => patch({ direction: e.target.value as Rule['direction'] })}
                >
                  <option value="source">{t('canvas.source')}</option>
                  <option value="destination">{t('canvas.destination')}</option>
                </select>
              </label>
              <label>
                {t('canvas.address')}
                <input
                  spellCheck={false}
                  maxLength={64}
                  value={rule.cidr}
                  onChange={(e) => patch({ cidr: e.target.value })}
                />
              </label>
            </>
          ) : (
            selected === 'interface' && (
              <label>
                {t('interfaces.name')}
                <input
                  maxLength={48}
                  value={draft.name}
                  onChange={(e) => change({ ...draft, name: e.target.value })}
                />
              </label>
            )
          )}
          <label>
            {t(rule ? 'canvas.target' : 'canvas.default')}
            <select value={target} onChange={(e) => connect(selected, e.target.value)}>
              <option value="">{t('canvas.choose')}</option>
              {library.map((n) => (
                <option key={n.id} value={n.id}>
                  {n.name} · {n.type.toUpperCase()}
                </option>
              ))}
            </select>
          </label>
          {!library.length && <div className="flex gap-4">{sourceLinks}</div>}
          {problem && (
            <p className="text-warning" role="alert">
              {problem}
            </p>
          )}
          {rule && (
            <section>
              <h3>{t('canvas.priority')}</h3>
              <div className="tf-priority">
                <span>
                  {i + 1} / {draft.rules.length}
                </span>
                <button className="tf-tool" disabled={i === 0} onClick={() => move(-1)}>
                  <ArrowUp size={16} />
                  {t('canvas.up')}
                </button>
                <button
                  className="tf-tool"
                  disabled={i === draft.rules.length - 1}
                  onClick={() => move(1)}
                >
                  <ArrowDown size={16} />
                  {t('canvas.down')}
                </button>
              </div>
              <p>{t('canvas.firstMatch')}</p>
            </section>
          )}
          {selected === 'interface' && (
            <>
              <dl>
                <dt>{t('canvas.logical')}</dt>
                <dd>{doc.logicalName}</dd>
                <dt>{t('canvas.device')}</dt>
                <dd>{item.device}</dd>
                <dt>{t('canvas.state')}</dt>
                <dd>{doc.revision ? 'v' + doc.revision : t('canvas.unapplied')}</dd>
                <dt>{t('canvas.runtime')}</dt>
                <dd>{t(`interfaces.state.${item.state}`)}</dd>
              </dl>
              <button className="tf-tool outlined" disabled={!doc.revision} onClick={toggle}>
                {item.state === 'running' ? <Square size={15} /> : <Play size={15} />}
                {t(item.state === 'running' ? 'interfaces.action.stop' : 'interfaces.action.start')}
              </button>
              <p>{t('canvas.scope')}</p>
              <Link to="/interfaces">{t('nav.interfaces')}</Link>
            </>
          )}
          <div className="tf-inspector-end">
            {target && (
              <button className="tf-tool" onClick={() => connect(selected, '')}>
                <Unlink size={15} />
                {t('canvas.disconnect')}
              </button>
            )}
            {rule && (
              <button className="tf-tool destructive" onClick={remove}>
                <Trash2 size={15} />
                {t('canvas.delete')}
              </button>
            )}
          </div>
        </>
      )}
    </aside>
  )
}
