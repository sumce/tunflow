import {
  AlertTriangle,
  Check,
  CheckCheck,
  ChevronDown,
  Globe2,
  ListPlus,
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
import { policyRequest, type Policy, type PolicyDocument, type Point } from '../../lib/policy'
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
  const names = new Map(library.map((n) => [n.id, n.name]))
  const exitName = (nodeId: string) => names.get(nodeId) || t('canvas.disconnected')
  const invalid = issues.find((v) => v.code !== 'shadowed')
  const issue = (object: string) => {
    const v = issues.find((x) => x.object === object)
    return v && t(`canvas.${v.code}`, { index: draft.rules.findIndex((r) => r.id === v.shadowedBy) + 1 })
  }
  const edit = (next: Policy, nextLayout = layout) => {
    if (locked.current) return
    setDoc({ ...doc, draft: next, layout: nextLayout, issues: [] })
    setMessage('')
    setDirty(true)
  }
  const connect = (source: string, target: string) => {
    const next =
      source === 'interface' || source === 'default'
        ? { ...draft, defaultNodeId: target }
        : { ...draft, rules: draft.rules.map((r) => (r.id === source ? { ...r, nodeId: target } : r)) }
    const nodes = target && !layout.nodes.includes(target) ? [...layout.nodes, target] : layout.nodes
    edit(next, { ...layout, nodes })
  }
  const pin = (nodeId: string, point?: Point) => {
    const nodes = layout.nodes.includes(nodeId) ? layout.nodes : [...layout.nodes, nodeId]
    const positions = point ? { ...layout.positions, [nodeId]: point } : layout.positions
    edit(draft, { ...layout, nodes, positions })
    inspect(point ? '' : 'library')
  }
  const remove = () => {
    const count =
      draft.rules.filter((r) => r.nodeId === selected).length + Number(draft.defaultNodeId === selected)
    if (count && !window.confirm(t('canvas.removeHint', { count }))) return
    const positions = { ...layout.positions }
    delete positions[selected]
    edit(
      {
        ...draft,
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
    inspect(key)
  }
  const submit = (action: 'save' | 'validate' | 'apply') => {
    void run(action === 'validate' ? 'checking' : 'saving', async () => {
      const next =
        action === 'validate'
          ? await policyRequest(id, 'validate', doc)
          : await policyRequest(id, 'save', doc)
      if (action === 'validate') setDoc(next)
      else replace(next)
      const error = next.issues.find((v) => v.code !== 'shadowed')
      if (error) {
        inspect(error.object)
        return
      }
      if (action === 'apply') {
        setBusy('applying')
        replace(await policyRequest(id, 'apply', next))
        await reload()
      } else if (action === 'validate') setMessage(t('canvas.valid'))
      else if (!pending) setMessage(t('canvas.layout'))
    })
  }
  const discard = () => {
    if (!window.confirm(t('canvas.confirmDiscard'))) return
    void run('saving', async () => {
      const next = applied ?? { name: item.name, rules: [], defaultNodeId: '' }
      const nodes = Array.from(
        new Set([...next.rules.map((r) => r.nodeId), next.defaultNodeId].filter(Boolean)),
      )
      replace(await policyRequest(id, 'save', { ...doc, draft: next, layout: { nodes, positions: {} } }))
      inspect('')
    })
  }
  const toggle = () =>
    void run('waiting', async () => {
      if (item.state === 'running') await stopInterface(id)
      else await startInterface(id)
      const fresh = await policyRequest(id, 'read')
      setDoc({ ...doc, runningRevision: fresh.runningRevision, enabled: fresh.enabled })
      await reload()
    })
  const changes: string[] = []
  if (draft.name !== applied?.name) changes.push(draft.name)
  draft.rules.forEach((r, i) => {
    const old = applied?.rules.find((x) => x.id === r.id)
    if (JSON.stringify(old) !== JSON.stringify(r) || applied?.rules[i]?.id !== r.id)
      changes.push(
        `${i + 1} · ${t(r.direction === 'source' ? 'canvas.source' : 'canvas.destination')} ${r.cidr} · ${old ? exitName(old.nodeId) + ' → ' : ''}${exitName(r.nodeId)}`,
      )
  })
  for (const prev of applied?.rules ?? [])
    if (!draft.rules.some((r) => r.id === prev.id)) changes.push(t('canvas.removed') + ' · ' + prev.cidr)
  if (draft.defaultNodeId !== applied?.defaultNodeId)
    changes.push(t('canvas.default') + ' · ' + exitName(draft.defaultNodeId))

  const liveRevision = item.state === 'running' ? doc.runningRevision : 0
  const status = busy
    ? t(`canvas.${busy}`)
    : dirty
      ? t('canvas.local')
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
            <button className="tf-tool primary" onClick={() => submit('apply')}>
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
            {pending && <ChevronDown size={13} />}
          </button>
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
        {review && pending && (
          <div className="tf-review">
            <button
              className="tf-tool float-right"
              aria-label={t('canvas.close')}
              onClick={() => setReview(false)}
            >
              <X size={16} />
            </button>
            <strong>{t('canvas.summary')}</strong>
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
          <PolicyFlow
            {...{ doc, selected, library, inspect, connect, issue }}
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
      {selected && (
        <div className="tf-rail" inert={!!busy}>
          <Inspector
            {...{ selected, item, doc, library, issue, inspect, connect, pin, remove, toggle }}
            change={(p) => edit(p)}
          />
        </div>
      )}
    </>
  )
}
