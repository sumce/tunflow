import { pathNames } from './paths'
import { ChevronRight, ArrowUp, ArrowDown, Trash2, Plus, RefreshCw } from 'lucide-react'
import { useState } from 'react'
import { useI18n } from '../../i18n/useI18n'
import {
  modes,
  traceRoute,
  type Group,
  type Chain,
  type PolicyDocument,
  type RouteResult,
  condition,
  isIP,
} from '../../lib/policy'
import type { ProxyNode } from '../../lib/nodes'
import { MemberList, type Pick } from './TargetPicker'

export function GroupFields({
  group,
  library,
  doc,
  patch,
  refresh,
}: {
  group: Group
  library: ProxyNode[]
  doc: PolicyDocument
  patch: (g: Partial<Group>) => void
  refresh: () => void
}) {
  const { t } = useI18n()
  const name = pathNames(doc.draft, library, t)
  const live = doc.groupStatus?.filter((g) => g.id === group.id) ?? []
  const applied = doc.applied?.groups?.find((g) => g.id === group.id)
  const published = doc.published?.filter(
    (x) => x.group.id === group.id && JSON.stringify(x.group) !== JSON.stringify(group),
  )
  return (
    <>
      <label>
        {t('canvas.objectName')}
        <input value={group.name} maxLength={48} onChange={(e) => patch({ name: e.target.value })} />
      </label>
      <label>
        {t('canvas.mode')}
        <select
          value={group.mode}
          onChange={(e) => {
            const mode = e.target.value as Group['mode']
            patch({ mode, selected: mode === 'select' ? group.members[0] : undefined })
          }}
        >
          {modes.map((mode) => (
            <option key={mode} value={mode}>
              {t(`canvas.${mode}`)}
            </option>
          ))}
        </select>
      </label>
      {group.mode === 'select' ? (
        <label>
          {t('canvas.manualChoice')}
          <select value={group.selected ?? ''} onChange={(e) => patch({ selected: e.target.value })}>
            <option value="" disabled>
              {t('canvas.choose')}
            </option>
            {group.members.map((id) => (
              <option value={id} key={id}>
                {name(id)}
              </option>
            ))}
          </select>
        </label>
      ) : (
        <p>
          {group.mode === 'load-balance' && t('canvas.balanceHint')} {t('canvas.probeHint')}
        </p>
      )}
      {!!published?.length && (
        <section>
          <p>{t('canvas.pinned')}</p>
          {published.map((x) => (
            <button key={x.interfaceId} className="tf-tool outlined" onClick={() => patch(x.group)}>
              {x.interfaceName} · v{x.revision} · {t('canvas.updateGroup')}
            </button>
          ))}
        </section>
      )}
      {doc.runningRevision > 0 && applied && (
        <section>
          <div className="tf-inspector-head">
            <h3>{t('canvas.liveRevision', { rev: doc.runningRevision })}</h3>
            <button className="tf-tool" onClick={refresh}>
              <RefreshCw size={14} />
              {t('canvas.refresh')}
            </button>
          </div>
          {!live.length && <p>{t('canvas.unknown')}</p>}
          {live.map((state) => (
            <div key={state.chainId || 'root'}>
              <p>
                {state.chainId && doc.applied?.chains?.find((c) => c.id === state.chainId)?.name + ' · '}
                {t('canvas.current')} ·{' '}
                {state.current
                  ? name(state.current)
                  : t(applied.mode === 'load-balance' ? 'canvas.perConnection' : 'canvas.unknown')}
              </p>
              {applied.members.map((id) => (
                <div className="tf-pair" key={id}>
                  <span>{name(id)}</span>
                  <small>
                    {t(
                      state.availability[id] === undefined
                        ? 'canvas.unknown'
                        : state.availability[id]
                          ? 'canvas.available'
                          : 'canvas.offline',
                    )}
                  </small>
                </div>
              ))}
            </div>
          ))}
        </section>
      )}
      <MemberList
        library={library}
        members={group.members}
        change={(members) =>
          patch({
            members,
            selected:
              group.mode === 'select'
                ? group.selected && members.includes(group.selected)
                  ? group.selected
                  : members[0]
                : undefined,
          })
        }
      />
      {group.mode === 'fallback' &&
        group.members.map((id, i) => (
          <div className="tf-hop" key={id}>
            <span>
              {i + 1} · {name(id)}
            </span>
            <Order items={group.members} i={i} save={(members) => patch({ members })} />
          </div>
        ))}
    </>
  )
}

function Order({ items, i, save }: { items: string[]; i: number; save: (items: string[]) => void }) {
  const { t } = useI18n()
  function move(delta: number) {
    const next = [...items]
    next.splice(i + delta, 0, ...next.splice(i, 1))
    save(next)
  }
  return (
    <>
      <button className="tf-tool" aria-label={t('canvas.up')} disabled={!i} onClick={() => move(-1)}>
        <ArrowUp size={15} />
      </button>
      <button
        className="tf-tool"
        aria-label={t('canvas.down')}
        disabled={i === items.length - 1}
        onClick={() => move(1)}
      >
        <ArrowDown size={15} />
      </button>
    </>
  )
}

export function ChainFields({
  chain,
  library,
  doc,
  patch,
  pick,
  inspect,
}: {
  chain: Chain
  library: ProxyNode[]
  doc: PolicyDocument
  patch: (c: Partial<Chain>) => void
  pick: Pick
  inspect: (id: string) => void
}) {
  const { t } = useI18n()
  const name = pathNames(doc.draft, library, t)
  return (
    <>
      <label>
        {t('canvas.objectName')}
        <input maxLength={48} value={chain.name} onChange={(e) => patch({ name: e.target.value })} />
      </label>
      <p>{t('canvas.chainHint')}</p>
      <section>
        <h3>{t('canvas.client')}</h3>
        {chain.hops.map((id, i) => {
          const group = doc.draft.groups?.find((g) => g.id === id)
          return (
            <div key={i} className="tf-hop-row">
              <small>
                {i + 1} ·{' '}
                {t(!i ? 'canvas.entry' : i === chain.hops.length - 1 ? 'canvas.exit' : 'canvas.relay')}
              </small>
              <div className="tf-hop">
                <button
                  className="tf-tool outlined"
                  onClick={(e) => pick(chain.id, e.currentTarget.getBoundingClientRect(), undefined, i)}
                >
                  <span>{name(id)}</span>
                  <ChevronRight size={14} />
                </button>
                <Order items={chain.hops} i={i} save={(hops) => patch({ hops })} />
                <button
                  className="tf-tool destructive"
                  aria-label={t('canvas.remove')}
                  onClick={() => patch({ hops: chain.hops.filter((_, idx) => i !== idx) })}
                >
                  <Trash2 size={14} />
                </button>
              </div>
              {group && (
                <button className="tf-member-link" onClick={() => inspect(group.id)}>
                  {t(`canvas.${group.mode}`)} · {group.members.map(name).join(' / ')} ↗
                </button>
              )}
            </div>
          )
        })}
        <button
          className="tf-tool outlined"
          disabled={chain.hops.length >= 8}
          onClick={(e) =>
            pick(chain.id, e.currentTarget.getBoundingClientRect(), undefined, chain.hops.length)
          }
        >
          <Plus size={16} />
          {t('canvas.addHop')}
        </button>
      </section>
    </>
  )
}

export function Ingress({ doc, id }: { doc: PolicyDocument; id: string }) {
  const { t } = useI18n()
  const [src, source] = useState('')
  const [dst, destination] = useState('')
  const [dev, ingress] = useState('')
  const [result, set] = useState<RouteResult | 'error' | 'busy'>()
  const [checked, sample] = useState('')
  const { draft: p } = doc
  const index = p.rules.findIndex((r) => !isIP(r))
  const last = index === -1 ? p.defaultNodeId : 'tun'
  const key = JSON.stringify([src, dst, dev, doc.runningRevision])
  const describe = (id: string) => (id === 'action:original' ? t('canvas.original') : doc.logicalName)
  return (
    <section className="tf-ingress">
      <h3>{t('canvas.ingressPlan')}</h3>
      <p>{t('canvas.planHint')}</p>
      {p.rules.slice(0, index === -1 ? p.rules.length : index).map((r, i) => (
        <div className="tf-pair" key={r.id}>
          <span>
            {i + 1} · {t(`canvas.${r.direction}`)} {condition(r)}
          </span>
          <small>{describe(r.nodeId)}</small>
        </div>
      ))}
      <div className="tf-pair">
        <span>{t('canvas.other')}</span>
        <small>{describe(last)}</small>
      </div>
      <p>{t('canvas.traceHint')}</p>
      {doc.runningRevision > 0 && (
        <>
          <label>
            {t('canvas.iif')}
            <input placeholder="br-lan" value={dev} onChange={(e) => ingress(e.target.value)} />
          </label>
          <label>
            {t('canvas.source')}
            <input placeholder="192.0.2.10" value={src} onChange={(e) => source(e.target.value)} />
          </label>
          <label>
            {t('canvas.destination')}
            <input
              placeholder="203.0.113.80"
              value={dst}
              onChange={(e) => destination(e.target.value)}
            />
          </label>
          <button
            className="tf-tool outlined"
            disabled={!dev || !src || !dst || result === 'busy'}
            onClick={async () => {
              sample(key)
              set('busy')
              try {
                set(await traceRoute(id, src, dst, dev))
              } catch {
                set('error')
              }
            }}
          >
            {t('canvas.trace')}
          </button>
          {result && checked === key && (
            <p role="status">
              {typeof result === 'string'
                ? t(result === 'busy' ? 'canvas.checking' : 'canvas.traceError')
                : `v${result.revision} · ${result.device} · ${t(result.match ? 'canvas.matches' : 'canvas.mismatch')}`}
            </p>
          )}
        </>
      )}
    </section>
  )
}
