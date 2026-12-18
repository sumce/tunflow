import { setKinds, type SetKind } from '../../lib/policy'
import { uid } from './editing'
import { pathNames } from './paths'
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
import { Condition } from './Condition'
import { GroupFields, ChainFields, Ingress } from './PathInspector'
import { type Pick } from './TargetPicker'
import { targets, condition, dependencies } from '../../lib/policy'
import { transferType } from './PolicyFlow'

type Props = {
  pick: Pick
  refresh: () => void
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
  pick,
  refresh,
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
  const [activeSet, chooseSet] = useState('')
  const [kind, chooseKind] = useState<SetKind>('domain-set')
  const { draft, layout } = doc
  const i = draft.rules.findIndex((r) => r.id === selected)
  const rule = draft.rules[i]
  const node = library.find((n) => n.id === selected)
  const picker = selected === 'library'
  const choices = library.filter((n) =>
    (n.name + ' ' + n.type).toLowerCase().includes(query.toLowerCase()),
  )
  const group = draft.groups?.find((g) => g.id === selected)
  const chain = draft.chains?.find((c) => c.id === selected)
  const action = selected.startsWith('action:')
  const name = pathNames(draft, library, t)
  const title = group
    ? t('canvas.group')
    : chain
      ? t('canvas.chain')
      : action
        ? name(selected)
        : picker
          ? t('canvas.library')
          : rule
            ? t('canvas.rule')
            : node
              ? t('canvas.node')
              : selected === 'default'
                ? t('canvas.default')
                : t('canvas.details')
  const target = rule ? rule.nodeId : draft.defaultNodeId
  const refs = draft.rules.filter((r) => dependencies(draft, r.nodeId).includes(selected))
  const problem = issue(rule ? rule.id : 'interface')
  const patch = (props: Partial<Rule>) =>
    change({ ...draft, rules: draft.rules.map((r) => (r.id === selected ? { ...r, ...props } : r)) })
  const move = (step: number) => {
    const rules = draft.rules.slice()
    rules.splice(i, 1)
    rules.splice(i + step, 0, rule)
    change({ ...draft, rules })
  }
  const set = draft.sets?.find((x) => x.id === (rule?.value ?? activeSet))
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
      ) : group || chain || action ? (
        <>
          {issue(selected) && (
            <p className="text-warning" role="alert">
              {issue(selected)}
            </p>
          )}
          {group && (
            <GroupFields
              {...{ doc, group, library, refresh }}
              patch={(next) =>
                change({
                  ...draft,
                  groups: draft.groups?.map((g) => (g.id === selected ? { ...g, ...next } : g)),
                })
              }
            />
          )}
          {chain && (
            <ChainFields
              {...{ doc, chain, library, pick, inspect }}
              patch={(next) =>
                change({
                  ...draft,
                  chains: draft.chains?.map((c) => (c.id === selected ? { ...c, ...next } : c)),
                })
              }
            />
          )}
          {action && (
            <p>
              {t(
                selected === 'action:direct'
                  ? 'canvas.directHint'
                  : selected === 'action:reject'
                    ? 'canvas.rejectHint'
                    : 'canvas.originalHint',
              )}
            </p>
          )}
          {selected === 'action:original' && <Ingress doc={doc} id={item.id} />}
          <section>
            <h3>{t('canvas.references')}</h3>
            {refs.map((r) => (
              <button className="tf-tool" key={r.id} onClick={() => inspect(r.id)}>
                {condition(r)}
              </button>
            ))}
            {dependencies(draft, draft.defaultNodeId).includes(selected) && (
              <button className="tf-tool" onClick={() => inspect('default')}>
                {t('canvas.default')}
              </button>
            )}
            {draft.chains
              ?.filter((c) => c.hops.includes(selected))
              .map((c) => (
                <button className="tf-tool" onClick={() => inspect(c.id)} key={c.id}>
                  {c.name}
                </button>
              ))}
          </section>
          {!action && (
            <button className="tf-tool destructive" onClick={remove}>
              <Trash2 size={16} />
              {t('canvas.remove')}
            </button>
          )}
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
                {condition(r) || t('canvas.newRule')}
              </button>
            ))}
            {dependencies(draft, draft.defaultNodeId).includes(selected) && (
              <button className="tf-tool" onClick={() => inspect('default')}>
                {t('canvas.default')}
              </button>
            )}
            {!refs.length && !dependencies(draft, draft.defaultNodeId).includes(selected) && (
              <p>{t('canvas.unreferenced')}</p>
            )}
          </section>
          <button className="tf-tool destructive" onClick={remove}>
            <Trash2 size={16} />
            {t('canvas.remove')}
          </button>
        </>
      ) : (
        <>
          {rule ? (
            <Condition rule={rule} sets={draft.sets} patch={patch} />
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
          <section>
            <h3>{t(rule ? 'canvas.target' : 'canvas.default')}</h3>
            <button
              className="tf-tool outlined"
              onClick={(e) => pick(selected, e.currentTarget.getBoundingClientRect())}
            >
              {name(target)}
            </button>
            {target && (
              <button className="tf-member-link" onClick={() => inspect(target)}>
                {t('canvas.inspect')} ↗
              </button>
            )}
          </section>
          {(target === 'action:original' ||
            (selected === 'interface' && targets(draft).includes('action:original'))) && (
            <Ingress doc={doc} id={item.id} />
          )}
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
          {rule && setKinds.includes(rule.direction as SetKind) && (
            <section className="tf-fields">
              {set && <SetFields set={set} draft={draft} change={change} />}
              <button
                className="tf-tool outlined"
                onClick={() => {
                  const id = uid('set:')
                  change({
                    ...draft,
                    sets: [
                      ...(draft.sets ?? []),
                      {
                        id,
                        name: t('canvas.newSet') + ' ' + ((draft.sets?.length ?? 0) + 1),
                        kind: rule.direction as SetKind,
                        entries: [],
                      },
                    ],
                    rules: draft.rules.map((r) => (r === rule ? { ...r, value: id } : r)),
                  })
                }}
              >
                {t('canvas.newSet')}
              </button>
            </section>
          )}
          {selected === 'interface' && (
            <>
              <dl>
                <dt>{t('canvas.logical')}</dt>
                <dd>{doc.logicalName}</dd>
                <dt>{t('canvas.device')}</dt>
                <dd>{item.device}</dd>
                <dt>{item.state === 'stopped' ? t('interfaces.address.reserved') : 'TUN IPv4'}</dt>
                <dd className="wrap-anywhere">
                  {item.state === 'stopped' ? item.configuredIPv4 || '—' : item.tunIPv4 || '—'}
                </dd>
                {item.tunIPv6 && (
                  <>
                    <dt>TUN IPv6</dt>
                    <dd className="wrap-anywhere">{item.tunIPv6}</dd>
                  </>
                )}
                <dt>{t('canvas.state')}</dt>
                <dd>{doc.revision ? 'v' + doc.revision : t('canvas.unapplied')}</dd>
                <dt>{t('canvas.runtime')}</dt>
                <dd>{t(`interfaces.state.${item.state}`)}</dd>
              </dl>
              <button className="tf-tool outlined" disabled={!doc.revision} onClick={toggle}>
                {item.state === 'running' ? <Square size={15} /> : <Play size={15} />}
                {t(item.state === 'running' ? 'interfaces.action.stop' : 'interfaces.action.start')}
              </button>
              <section className="tf-fields">
                <h3>{t('canvas.protocols')}</h3>
                {(['udp', 'ipv6'] as const).map((k) => (
                  <label key={k}>
                    <input
                      type="checkbox"
                      checked={!!draft[k]}
                      onChange={(e) => change({ ...draft, [k]: e.target.checked })}
                    />
                    {k === 'udp' ? 'UDP / QUIC' : 'IPv6'}
                  </label>
                ))}
                <label>
                  <input
                    type="checkbox"
                    checked={!!draft.dedicated || !!draft.dns?.length}
                    disabled={!!draft.dns?.length}
                    onChange={(e) => change({ ...draft, dedicated: e.target.checked })}
                  />
                  {t('canvas.dedicated')}
                </label>
                <label>
                  {t('canvas.dns')}
                  <textarea
                    rows={2}
                    value={draft.dns?.join('\n') ?? ''}
                    onChange={(e) =>
                      change({
                        ...draft,
                        dedicated: true,
                        dns: e.target.value ? e.target.value.split('\n') : undefined,
                      })
                    }
                  />
                </label>
                <p>{t('canvas.dnsHelp')}</p>
                <p>{t('canvas.protocolHelp')}</p>
              </section>
              <section className="tf-fields">
                <h3>{t('canvas.collections')}</h3>
                <select
                  aria-label={t('canvas.collections')}
                  value={set?.id ?? ''}
                  onChange={(e) => chooseSet(e.target.value)}
                >
                  <option value="">{t('canvas.newSet')}</option>
                  {draft.sets?.map((s) => (
                    <option value={s.id} key={s.id}>
                      {s.name} · {t(s.kind === 'device' ? 'canvas.deviceSet' : `canvas.${s.kind}`)}
                    </option>
                  ))}
                </select>
                {set ? (
                  <>
                    <SetFields set={set} draft={draft} change={change} />
                    {issue(set.id) && <p role="alert">{issue(set.id)}</p>}
                    <p>
                      {t('canvas.references')} · {draft.rules.filter((r) => r.value === set.id).length}
                    </p>
                    {draft.rules.map((r, i) =>
                      r.value === set.id ? (
                        <button key={r.id} className="tf-member-link" onClick={() => inspect(r.id)}>
                          {t('canvas.rule')} {i + 1} → {name(r.nodeId)}
                        </button>
                      ) : null,
                    )}
                  </>
                ) : (
                  <>
                    <select
                      value={kind}
                      aria-label={t('canvas.setType')}
                      onChange={(e) => chooseKind(e.target.value as SetKind)}
                    >
                      {setKinds.map((k) => (
                        <option key={k} value={k}>
                          {t(k === 'device' ? 'canvas.deviceSet' : `canvas.${k}`)}
                        </option>
                      ))}
                    </select>
                    <button
                      className="tf-tool outlined"
                      onClick={() => {
                        const id = uid('set:')
                        change({
                          ...draft,
                          sets: [
                            ...(draft.sets ?? []),
                            {
                              id,
                              kind,
                              name: t('canvas.newSet') + ' ' + ((draft.sets?.length ?? 0) + 1),
                              entries: [],
                            },
                          ],
                        })
                        chooseSet(id)
                      }}
                    >
                      {t('canvas.newSet')}
                    </button>
                  </>
                )}
              </section>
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

function SetFields({
  set,
  draft,
  change,
}: {
  set: NonNullable<Policy['sets']>[number]
  draft: Policy
  change: Props['change']
}) {
  const { t } = useI18n()
  return (
    <>
      <input
        aria-label={t('canvas.newSet')}
        value={set.name}
        maxLength={48}
        onChange={(e) =>
          change({
            ...draft,
            sets: draft.sets?.map((s) => (s === set ? { ...s, name: e.target.value } : s)),
          })
        }
      />
      <label>
        {t('canvas.setEntries')}
        <textarea
          rows={6}
          spellCheck={false}
          value={set.entries.join('\n')}
          onChange={(e) =>
            change({
              ...draft,
              sets: draft.sets?.map((s) =>
                s === set ? { ...s, entries: e.target.value.split('\n') } : s,
              ),
            })
          }
        />
      </label>
      <p>{t('canvas.setHelp')}</p>
      <button
        className="tf-tool destructive"
        onClick={() => {
          if (
            window.confirm(
              t('canvas.removeSet') +
                ' · ' +
                set.name +
                ' (' +
                draft.rules.filter((r) => r.value === set.id).length +
                ')',
            )
          )
            change({
              ...draft,
              sets: draft.sets?.filter((s) => s !== set),
              rules: draft.rules.map((r) => (r.value === set.id ? { ...r, value: '' } : r)),
            })
        }}
      >
        {t('canvas.removeSet')}
      </button>
    </>
  )
}
