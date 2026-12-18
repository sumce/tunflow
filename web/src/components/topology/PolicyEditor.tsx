import { pathNames } from './paths'
import {
  AlertTriangle,
  Check,
  CheckCheck,
  ChevronDown,
  Globe2,
  ListPlus,
  Layers,
  Link2,
  Network,
  Play,
  Plus,
  Save,
  Undo2,
  X,
} from 'lucide-react'
import { useCallback, useEffect, useRef, useState } from 'react'
import { useI18n } from '../../i18n/useI18n'
import {
  InterfaceApiError,
  startInterface,
  stopInterface,
  type VirtualInterface,
} from '../../lib/interfaces'
import type { ProxyNode } from '../../lib/nodes'
import {
  condition,
  isNode,
  targets,
  type Published,
  policyRequest,
  type Policy,
  type PolicyDocument,
  type Point,
} from '../../lib/policy'
import { CountryList } from './Condition'
import { TargetPicker, type PickerState, type NewObject, type Pick } from './TargetPicker'
import { Inspector } from './Inspector'
import { PolicyFlow } from './PolicyFlow'

type Props = {
  item: VirtualInterface
  library: ProxyNode[]
  items: VirtualInterface[]
  choose: (id: string) => void
  create: () => void
  reload: () => Promise<void>
}

// Preserve unsaved input across navigation in this tab. Always re-read
// runtime state and the authoritative version from the controller.
type Edit = { doc: PolicyDocument; selected: string; dirty: boolean }
const edits = new Map<string, Edit>()
type Status = 'saving' | 'checking' | 'applying' | 'waiting' | ''
const errorCodes = [
  'stale_policy',
  'native_not_ready',
  'invalid_policy',
  'invalid_request',
  'interface_exists',
  'exit_unavailable',
  'core_not_prepared',
  'rollback_failed',
  'apply_failed_restored',
] as const

export function PolicyEditor({ item, items, library, choose, create, reload }: Props) {
  const { t } = useI18n()
  const { id } = item
  const [doc, setDoc] = useState<PolicyDocument>()
  const [picker, setPicker] = useState<PickerState>()
  const [focus, focusRule] = useState('')
  const [selected, inspect] = useState('')
  const [busy, setBusy] = useState<Status>('')
  const [failure, setFailure] = useState('')
  const [message, setMessage] = useState('')
  const [review, setReview] = useState(false)
  const [dirty, setDirty] = useState(false)
  const locked = useRef(false)
  const errorText = useCallback(
    (e: unknown) => {
      const code = e instanceof InterfaceApiError && errorCodes.find((c) => c === e.kind)
      return code ? t(`canvas.${code}`) : t('canvas.error')
    },
    [t],
  )

  useEffect(() => {
    let ignore = false
    policyRequest(id, 'read')
      .then((fresh) => {
        if (ignore) return
        const cached = edits.get(id)
        if (cached?.dirty && cached.doc.version !== fresh.version) setFailure(t('canvas.stale_policy'))
        if (cached) inspect(cached.selected)
        setDirty(cached?.dirty ?? false)
        if (cached?.dirty) {
          setDoc({ ...cached.doc, runningRevision: fresh.runningRevision, enabled: fresh.enabled })
        } else {
          if (cached?.doc.version === fresh.version && cached.doc.layout.viewport)
            fresh.layout.viewport = cached.doc.layout.viewport
          setDoc(fresh)
        }
      })
      .catch((e) => {
        if (!ignore) setFailure(errorText(e))
      })
    return () => {
      ignore = true
    }
  }, [id, t, errorText])

  useEffect(() => {
    if (doc) edits.set(id, { doc, selected, dirty })
    if (!dirty) return
    const warn = (e: BeforeUnloadEvent) => {
      e.preventDefault()
      e.returnValue = true
    }
    window.addEventListener('beforeunload', warn)
    return () => window.removeEventListener('beforeunload', warn)
  }, [doc, dirty, id, selected])

  useEffect(() => {
    const close = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        inspect('')
        setReview(false)
      }
    }
    window.addEventListener('keydown', close)
    return () => window.removeEventListener('keydown', close)
  }, [])

  const run = async (stage: Status, work: () => Promise<void>) => {
    if (locked.current) return
    locked.current = true
    setMessage('')
    setFailure('')
    setBusy(stage)
    try {
      await work()
    } catch (e) {
      setFailure(errorText(e))
      await reload()
      // A rejected candidate stays editable. Never infer runtime success from
      // a draft save, including after a failed rollback or a lost response.
      try {
        const fresh = await policyRequest(id, 'read')
        setDoc(
          (prev) => prev && { ...prev, runningRevision: fresh.runningRevision, enabled: fresh.enabled },
        )
      } catch {
        /* keep local input */
      }
    } finally {
      locked.current = false
      setBusy('')
    }
  }
  const replace = (next: PolicyDocument) => {
    setDoc(next)
    setDirty(false)
    setReview(false)
  }
  const retry = () => {
    if (dirty && !window.confirm(t('canvas.unsavedHint'))) return
    void run('waiting', async () => {
      replace(await policyRequest(id, 'read'))
      inspect('')
      await reload()
    })
  }
  if (!doc)
    return (
      <div className="tf-board tf-empty">
        {failure || t('common.loading')}
        {failure && (
          <button className="tf-tool" onClick={retry}>
            {t('canvas.retry')}
          </button>
        )}
      </div>
    )

  const { draft, applied, layout, issues } = doc
  const pending = JSON.stringify(draft) !== JSON.stringify(applied)
  const exitName = pathNames(draft, library, t)
  const oldName = pathNames(applied ?? draft, library, t)
  const livePath = (target: string) => {
    const hops = applied?.chains?.find((c) => c.id === target)?.hops ?? [target]
    return hops
      .map((h) => {
        const group = applied?.groups?.find((g) => g.id === h)
        if (!group) return oldName(h)
        return (
          group.name + ' · ' + (group.selected ? oldName(group.selected) : t(`canvas.${group.mode}`))
        )
      })
      .join(' → ')
  }
  const refresh = async () => {
    try {
      const fresh = await policyRequest(id, 'read')
      setDoc((prev) =>
        prev && prev.version === fresh.version
          ? {
              ...prev,
              groupStatus: fresh.groupStatus,
              published: fresh.published,
              runningRevision: fresh.runningRevision,
              enabled: fresh.enabled,
            }
          : prev,
      )
    } catch (e) {
      setFailure(errorText(e))
    }
  }
  const pick: Pick = (source, anchor, point, hop) => setPicker({ source, anchor, point, hop })

  const invalid = issues.find((v) => v.code !== 'shadowed')
  const issue = (object: string) => {
    const v = issues.find((x) => x.object === object)
    return (
      v &&
      t(`canvas.${v.code}`, {
        hop: v.hop ?? 0,
        index: draft.rules.findIndex((r) => r.id === v.shadowedBy) + 1,
      })
    )
  }
  const edit = (next: Policy, nextLayout = layout) => {
    if (locked.current) return
    setDoc({ ...doc, draft: next, layout: nextLayout, issues: [] })
    setMessage('')
    setDirty(true)
  }
  function assign(base: Policy, source: string, target: string, hop?: number, point?: Point) {
    const next =
      hop !== undefined
        ? {
            ...base,
            chains: base.chains?.map((c) => {
              if (c.id !== source) return c
              const hops = c.hops.slice()
              hops[hop] = target
              return { ...c, hops }
            }),
          }
        : source === 'interface' || source === 'default'
          ? { ...base, defaultNodeId: target }
          : { ...base, rules: base.rules.map((r) => (r.id === source ? { ...r, nodeId: target } : r)) }
    const nodes =
      hop === undefined && isNode(target) && !layout.nodes.includes(target)
        ? [...layout.nodes, target]
        : layout.nodes
    const positions =
      point && target && !layout.positions[target] && !targets(draft).includes(target)
        ? { ...layout.positions, [target]: point }
        : layout.positions
    edit(next, { ...layout, nodes, positions })
  }
  const connect = (source: string, target: string) => assign(draft, source, target)
  const select = (target: string, reuse?: Published) => {
    if (!picker) return
    const base = reuse ? { ...draft, groups: [...(draft.groups ?? []), reuse.group] } : draft
    assign(base, picker.source, target, picker.hop, picker.point)
    setPicker(undefined)
  }
  const addObject = (kind: NewObject) => {
    const key = kind + ':' + crypto.getRandomValues(new Uint32Array(2)).join('_')
    const base: Policy =
      kind === 'group'
        ? {
            ...draft,
            groups: [
              ...(draft.groups ?? []),
              {
                id: key,
                name: t('canvas.group') + ' ' + ((draft.groups?.length ?? 0) + 1),
                mode: 'select',
                members: [],
              },
            ],
          }
        : {
            ...draft,
            chains: [
              ...(draft.chains ?? []),
              { id: key, name: t('canvas.chain') + ' ' + ((draft.chains?.length ?? 0) + 1), hops: [] },
            ],
          }
    if (picker) assign(base, picker.source, key, picker.hop, picker.point)
    else edit(base)
    setPicker(undefined)
    inspect(key)
  }
  const patchRule = (key: string, next: Partial<Policy['rules'][number]>) =>
    edit({ ...draft, rules: draft.rules.map((r) => (r.id === key ? { ...r, ...next } : r)) })
  const pin = (nodeId: string, point?: Point) => {
    const nodes = layout.nodes.includes(nodeId) ? layout.nodes : [...layout.nodes, nodeId]
    const positions = point ? { ...layout.positions, [nodeId]: point } : layout.positions
    edit(draft, { ...layout, nodes, positions })
    inspect(point ? '' : 'library')
  }
  const remove = () => {
    const count =
      draft.rules.filter((r) => r.nodeId === selected).length +
      Number(draft.defaultNodeId === selected) +
      (draft.chains?.filter((c) => c.hops.includes(selected)).length ?? 0)
    if (count && !window.confirm(t('canvas.removeHint', { count }))) return
    const positions = { ...layout.positions }
    delete positions[selected]
    edit(
      {
        ...draft,
        groups: draft.groups?.filter((g) => g.id !== selected),
        chains: draft.chains
          ?.filter((c) => c.id !== selected)
          .map((c) =>
            c.hops.includes(selected) ? { ...c, hops: c.hops.map((h) => (h === selected ? '' : h)) } : c,
          ),
        rules: draft.rules
          .filter((r) => r.id !== selected)
          .map((r) => (r.nodeId === selected ? { ...r, nodeId: '' } : r)),
        defaultNodeId: draft.defaultNodeId === selected ? '' : draft.defaultNodeId,
      },
      { ...layout, positions, nodes: layout.nodes.filter((n) => n !== selected) },
    )
    inspect('')
  }
  const addRule = () => {
    const key = 'r_' + crypto.getRandomValues(new Uint32Array(2)).join('_')
    edit({ ...draft, rules: [...draft.rules, { id: key, direction: 'source', cidr: '', nodeId: '' }] })
    inspect('')
    focusRule(key)
  }
  const submit = (action: 'save' | 'validate' | 'apply') => {
    void run(action === 'validate' ? 'checking' : 'saving', async () => {
      const next =
        action === 'validate'
          ? await policyRequest(id, 'validate', doc)
          : await policyRequest(id, 'save', doc)
      next.published = doc.published
      next.groupStatus = doc.groupStatus
      if (action === 'validate') setDoc(next)
      else replace(next)
      const error = next.issues.find((v) => v.code !== 'shadowed')
      if (error) {
        inspect(error.object)
        return
      }
      if (action === 'apply') {
        setBusy('applying')
        const committed = await policyRequest(id, 'apply', next)
        replace({ ...committed, published: doc.published })
        await refresh()
        await reload()
      } else if (action === 'validate') setMessage(t('canvas.valid'))
      else if (!pending) setMessage(t('canvas.layout'))
    })
  }
  const discard = () => {
    if (!window.confirm(t('canvas.confirmDiscard'))) return
    void run('saving', async () => {
      const next = applied ?? { name: item.name, rules: [], defaultNodeId: '' }
      const nodes = Array.from(new Set(targets(next).filter(isNode)))
      const keep = new Set([
        'interface',
        'default',
        ...targets(next),
        ...next.rules.map((r) => r.id),
        ...(next.groups ?? []).map((g) => g.id),
        ...(next.chains ?? []).map((c) => c.id),
      ])
      const positions = Object.fromEntries(
        Object.entries(layout.positions).filter(([key]) => keep.has(key)),
      )
      replace({
        ...(await policyRequest(id, 'save', {
          ...doc,
          draft: next,
          layout: { ...layout, nodes, positions },
        })),
        published: doc.published,
        groupStatus: doc.groupStatus,
      })
      inspect('')
    })
  }
  const toggle = () =>
    void run('waiting', async () => {
      if (item.state === 'running') await stopInterface(id)
      else await startInterface(id)
      const fresh = await policyRequest(id, 'read')
      setDoc({
        ...doc,
        runningRevision: fresh.runningRevision,
        enabled: fresh.enabled,
        groupStatus: fresh.groupStatus,
      })
      await reload()
    })
  const changes: string[] = []
  if (draft.name !== applied?.name) changes.push(draft.name)
  draft.rules.forEach((r, i) => {
    const old = applied?.rules.find((x) => x.id === r.id)
    if (JSON.stringify(old) !== JSON.stringify(r) || applied?.rules[i]?.id !== r.id)
      changes.push(
        `${i + 1} · ${t(`canvas.${r.direction}`)} ${condition(r)} · ${old ? oldName(old.nodeId) + ' → ' : ''}${exitName(r.nodeId)}`,
      )
  })
  for (const prev of applied?.rules ?? [])
    if (!draft.rules.some((r) => r.id === prev.id))
      changes.push(t('canvas.removed') + ' · ' + condition(prev))
  if (draft.defaultNodeId !== applied?.defaultNodeId)
    changes.push(
      t('canvas.default') +
        ' · ' +
        (applied ? oldName(applied.defaultNodeId) + ' → ' : '') +
        exitName(draft.defaultNodeId),
    )
  for (const item of [...(draft.groups ?? []), ...(draft.chains ?? [])]) {
    const old = [...(applied?.groups ?? []), ...(applied?.chains ?? [])].find((x) => x.id === item.id)
    if (JSON.stringify(old) !== JSON.stringify(item))
      changes.push(
        item.name +
          ' · ' +
          ('members' in item
            ? t(`canvas.${item.mode}`) +
              ' · ' +
              item.members.map(exitName).join(' / ') +
              (item.selected ? ' → ' + exitName(item.selected) : '')
            : item.hops.map(exitName).join(' → ')),
      )
  }
  for (const old of [...(applied?.groups ?? []), ...(applied?.chains ?? [])])
    if (![...(draft.groups ?? []), ...(draft.chains ?? [])].some((x) => x.id === old.id))
      changes.push(t('canvas.removed') + ' · ' + old.name)

  const liveRevision = item.state === 'running' ? doc.runningRevision : 0
  const status = busy
    ? t(`canvas.${busy}`)
    : dirty
      ? t(pending ? 'canvas.local' : 'canvas.layoutOnly')
      : pending
        ? t('canvas.saved')
        : t('canvas.applied')
  return (
    <>
      <div className="tf-board" aria-busy={!!busy}>
        <div className="tf-toolbar" inert={!!busy}>
          <div className="tf-tools">
            <div className="tf-select">
              <Network size={17} />
              <select
                aria-label={t('canvas.chooseInterface')}
                value={id}
                onChange={(e) => choose(e.target.value)}
              >
                {items.map((i) => (
                  <option key={i.id} value={i.id}>
                    {i.name}
                  </option>
                ))}
              </select>
              <ChevronDown size={14} />
            </div>
            <button className="tf-tool" data-new-interface title={t('canvas.new')} onClick={create}>
              <Plus size={17} />
            </button>
            <i />
            <button className="tf-tool" onClick={addRule} title={t('canvas.addRule')}>
              <ListPlus size={18} />
              <span>{t('canvas.addRule')}</span>
            </button>
            <button
              className="tf-tool"
              onClick={() => inspect(selected === 'library' ? '' : 'library')}
              title={t('canvas.addNode')}
            >
              <Globe2 size={16} />
              <span>{t('canvas.addNode')}</span>
            </button>
            <button
              className="tf-tool"
              title={t('canvas.addGroup')}
              aria-label={t('canvas.addGroup')}
              onClick={() => addObject('group')}
            >
              <Layers size={17} />
              <span>{t('canvas.group')}</span>
            </button>
            <button
              className="tf-tool"
              title={t('canvas.addChain')}
              aria-label={t('canvas.addChain')}
              onClick={() => addObject('chain')}
            >
              <Link2 size={17} />
              <span>{t('canvas.chain')}</span>
            </button>
          </div>
          <div className="tf-tools commands">
            <button className="tf-tool" title={t('canvas.check')} onClick={() => submit('validate')}>
              <CheckCheck size={17} />
              <span>{t('canvas.check')}</span>
            </button>
            <button className="tf-tool outlined" onClick={() => submit('save')}>
              <Save size={15} />
              {t('canvas.save')}
            </button>
            <button
              className="tf-tool primary"
              disabled={
                (dirty && !pending) ||
                !!invalid ||
                !draft.defaultNodeId ||
                draft.rules.some((r) => !condition(r).trim() || !r.nodeId)
              }
              onClick={() => submit('apply')}
            >
              <Check size={16} />
              {t('canvas.apply')}
            </button>
          </div>
        </div>
        <div className="tf-meta">
          <button onClick={() => inspect('interface')} title={t('canvas.details')}>
            <i className={item.state} />
            {t(`interfaces.state.${item.state}`)}
          </button>
          <span>
            {liveRevision
              ? t('canvas.liveRevision', { rev: liveRevision })
              : doc.revision
                ? t('canvas.savedRevision', { rev: doc.revision })
                : t('canvas.unapplied')}
          </span>
          <button
            className={dirty || pending ? 'pending' : ''}
            title={t('canvas.summary')}
            onClick={() => setReview(!review)}
          >
            <span role="status">{status}</span>
            {(pending || applied) && <ChevronDown size={13} />}
          </button>
          {targets(draft).includes('action:original') && (
            <button className="pending" onClick={() => inspect('action:original')}>
              {t('canvas.notReady')}
            </button>
          )}
          {(pending || dirty) && (
            <button disabled={!!busy} onClick={discard} title={t('canvas.discard')}>
              <Undo2 size={15} />
            </button>
          )}
          {item.state !== 'running' && !!doc.revision && (
            <button className="tf-start" disabled={!!busy} onClick={toggle}>
              <Play size={13} />
              {t('interfaces.action.start')}
            </button>
          )}
        </div>
        {review && (pending || applied) && (
          <div className="tf-review">
            <button
              className="tf-tool float-right"
              aria-label={t('canvas.close')}
              onClick={() => setReview(false)}
            >
              <X size={16} />
            </button>
            {applied && (
              <>
                <strong>
                  {t(liveRevision ? 'canvas.activePath' : 'canvas.commit')} · v{doc.revision}
                </strong>
                {applied.rules.map((r, i) => (
                  <p key={r.id}>
                    {i + 1} · {condition(r)} → {livePath(r.nodeId)}
                  </p>
                ))}
                <p>
                  {t('canvas.default')} → {livePath(applied.defaultNodeId)}
                </p>
              </>
            )}
            {pending && <strong>{t('canvas.summary')}</strong>}
            {changes.map((line, i) => (
              <p key={i}>{line}</p>
            ))}
          </div>
        )}
        {(failure || issues.length > 0 || message) && (
          <div
            className={message && !failure && !issues.length ? 'tf-alert success' : 'tf-alert'}
            role="status"
          >
            {failure ? (
              <>
                <AlertTriangle size={15} />
                <span>{failure}</span>
                <button onClick={retry}>{t('canvas.retry')}</button>
              </>
            ) : issues.length ? (
              <button onClick={() => inspect((invalid ?? issues[0]).object)}>
                <AlertTriangle size={15} />
                {issue((invalid ?? issues[0]).object)}
              </button>
            ) : (
              message
            )}
            <button
              aria-label={t('canvas.close')}
              onClick={() => {
                setFailure('')
                setMessage('')
                setDoc({ ...doc, issues: [] })
              }}
            >
              <X size={14} />
            </button>
          </div>
        )}
        <div className="tf-stage" inert={!!busy}>
          <CountryList />
          <PolicyFlow
            {...{ doc, selected, library, inspect, connect, issue, pick, patchRule, focus, focusRule }}
            dropNode={pin}
            layout={(next, moved = true) => {
              if (!locked.current) {
                setDoc((prev) => prev && { ...prev, layout: next })
                if (moved) setDirty(true)
              }
            }}
          />
        </div>
      </div>
      {picker && (
        <TargetPicker
          {...{ picker, library, select }}
          published={doc.published}
          policy={draft}
          close={() => setPicker(undefined)}
          create={addObject}
        />
      )}
      {selected && (
        <div className="tf-rail" inert={!!busy}>
          <Inspector
            {...{
              selected,
              item,
              doc,
              library,
              issue,
              inspect,
              connect,
              pin,
              remove,
              toggle,
              pick,
              refresh,
            }}
            change={(p) => edit(p)}
          />
        </div>
      )}
    </>
  )
}
