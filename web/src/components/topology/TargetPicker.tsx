import * as Dialog from '@radix-ui/react-dialog'
import {
  Check,
  ArrowRight,
  Globe2,
  Layers,
  Link2,
  Plus,
  Search,
  X,
  Activity,
  ShieldBan,
  Route,
  Unlink,
} from 'lucide-react'
import { useRef, useState } from 'react'
import { useI18n } from '../../i18n/useI18n'
import { testNodeDelay, type ProxyNode } from '../../lib/nodes'
import { origin, pathNames } from './paths'
import { actionIds, type Point, type Policy, type Published } from '../../lib/policy'

export type PickerState = { source: string; anchor?: DOMRect; point?: Point; hop?: number }
export type Pick = (source: string, anchor?: DOMRect, point?: Point, hop?: number) => void
export type NewObject = 'group' | 'chain'
const measurements = new Map<string, number>()
function Delay({ id }: { id: string }) {
  const { t } = useI18n()
  const [value, setValue] = useState<number | 'testing' | 'failed' | undefined>(measurements.get(id))
  return (
    <button
      className="tf-delay"
      title={t('canvas.latency')}
      disabled={value === 'testing'}
      onClick={async () => {
        setValue('testing')
        try {
          const { delayMs } = await testNodeDelay(id)
          measurements.set(id, delayMs)
          setValue(delayMs)
        } catch {
          setValue('failed')
        }
      }}
    >
      {typeof value === 'number' ? value + ' ms' : value ? t(`canvas.${value}`) : t('canvas.latency')}
    </button>
  )
}

type Props = {
  policy: Policy
  library: ProxyNode[]
  published?: Published[]
  picker: PickerState
  close: () => void
  select: (id: string, reuse?: Published) => void
  create: (kind: NewObject) => void
}
export function TargetPicker({ policy, library, published, picker, close, select, create }: Props) {
  const { t } = useI18n()
  const [query, search] = useState('')
  const list = useRef<HTMLDivElement>(null)
  const { source, hop, anchor } = picker
  const nodesOnly = source.startsWith('replace/') || source.startsWith('member/')
  const hopOnly = hop !== undefined
  const current = policy.chains?.find((c) => c.id === source.replace('insert/', ''))
  const members = (id: string) => policy.groups?.find((g) => g.id === id)?.members ?? [id]
  const used = new Set(
    current?.hops.filter((_, i) => i !== hop || source.startsWith('insert/')).flatMap(members),
  )
  const compatible = (id: string) => {
    if (source.startsWith('member/'))
      return !policy.groups?.find((g) => g.id === source.slice(7))?.members.includes(id)
    if (!hopOnly) return true
    return members(id).every(
      (x) =>
        !used.has(x) &&
        (!hop || !['hysteria2', 'tuic'].includes(library.find((n) => n.id === x)?.type ?? '')),
    )
  }
  const selected = hopOnly
    ? policy.chains?.find((c) => c.id === source)?.hops[hop]
    : source === 'default' || source === 'interface'
      ? policy.defaultNodeId
      : policy.rules.find((r) => r.id === source)?.nodeId
  const name = pathNames(policy, library, t)
  const matches = (...parts: string[]) =>
    parts.join(' ').toLowerCase().includes(query.trim().toLowerCase())
  const options = [
    ...(hopOnly
      ? []
      : actionIds.map((id, i) => ({
          id,
          Icon: [ArrowRight, ShieldBan, Route][i],
          detail: t((['canvas.directHint', 'canvas.rejectHint', 'canvas.originalHint'] as const)[i]),
          node: false,
        }))),
    ...(policy.groups ?? []).map((g) => ({
      id: g.id,
      Icon: Layers,
      detail: t(`canvas.${g.mode}`) + ' · ' + g.members.map(name).join(' / '),
      node: false,
    })),
    ...(hopOnly
      ? []
      : (policy.chains ?? []).map((c) => ({
          id: c.id,
          Icon: Link2,
          detail: c.hops.map(name).join(' → '),
          node: false,
        }))),
    ...library.map((n) => ({ id: n.id, Icon: Globe2, detail: origin(n, t), node: true })),
  ].filter((o) => compatible(o.id) && (!nodesOnly || o.node) && matches(name(o.id), o.detail))
  const imports = nodesOnly
    ? []
    : published?.filter(
        (x) =>
          matches(x.interfaceName, x.group.name, t(`canvas.${x.group.mode}`)) &&
          !policy.groups?.some((g) => g.id === x.group.id),
      )
  const left = anchor ? Math.min(window.innerWidth - 416, Math.max(12, anchor.left)) : undefined
  const top = anchor
    ? Math.min(
        window.innerHeight - Math.min(window.innerHeight * 0.78, 520) - 12,
        Math.max(12, anchor.bottom + 6),
      )
    : undefined
  const trigger = useRef(document.activeElement)
  return (
    <Dialog.Root
      open
      onOpenChange={(v) => {
        if (!v) close()
      }}
    >
      <Dialog.Portal>
        <Dialog.Overlay className="tf-dim" />
        <Dialog.Content
          aria-describedby={undefined}
          style={{ left, top }}
          className={'tf-targets' + (anchor ? ' anchored' : '')}
          onCloseAutoFocus={(e) => {
            e.preventDefault()
            if (trigger.current instanceof HTMLElement) trigger.current.focus({ preventScroll: true })
          }}
          onKeyDown={(e) => {
            e.stopPropagation()
            if (e.key === 'Escape') close()
            if (!['ArrowDown', 'ArrowUp', 'Enter'].includes(e.key)) return
            const choices = Array.from(
              list.current?.querySelectorAll<HTMLButtonElement>('[data-choice]') ?? [],
            )
            if (e.key === 'Enter') {
              if (e.target instanceof HTMLInputElement) {
                e.preventDefault()
                choices[0]?.click()
              }
              return
            }
            e.preventDefault()
            const idx = choices.indexOf(document.activeElement as HTMLButtonElement)
            choices[
              (idx + (e.key === 'ArrowUp' ? (idx === -1 ? 0 : -1) : 1) + choices.length) % choices.length
            ]?.focus()
          }}
        >
          <div className="tf-inspector-head">
            <Dialog.Title>{t(hopOnly ? 'canvas.addHop' : 'canvas.pick')}</Dialog.Title>
            <Dialog.Close className="tf-tool" aria-label={t('canvas.close')}>
              <X size={16} />
            </Dialog.Close>
          </div>
          <label className="tf-find">
            <Search size={16} />
            <input
              type="search"
              autoFocus
              value={query}
              placeholder={t('canvas.find')}
              onChange={(e) => search(e.target.value)}
            />
          </label>
          <div className="tf-picker" ref={list}>
            {options.map(({ id, Icon, detail, node }) => (
              <div className="tf-choice" key={id}>
                <button
                  data-choice
                  type="button"
                  aria-pressed={id === selected}
                  onClick={() => select(id)}
                >
                  <Icon size={16} />
                  <span>
                    <strong>{name(id)}</strong>
                    <small title={detail}>{detail}</small>
                  </span>
                  {id === selected && <Check size={15} />}
                </button>
                {node && <Delay id={id} />}
              </div>
            ))}
            {!!imports?.length && (
              <>
                <p>{t('canvas.reuse')}</p>
                {imports.map((x) => (
                  <button
                    key={x.interfaceId + x.group.id}
                    data-choice
                    onClick={() => select(x.group.id, x)}
                  >
                    <Layers size={16} />
                    <span>
                      <strong>{x.group.name}</strong>
                      <small>
                        {x.interfaceName} · v{x.revision} · {t(`canvas.${x.group.mode}`)}
                      </small>
                    </span>
                    <Plus size={16} />
                  </button>
                ))}
                <small>{t('canvas.pinned')}</small>
              </>
            )}
            {!options.length && !imports?.length && <p>{t('canvas.noMatches')}</p>}
          </div>
          <div className="tf-target-actions">
            <button
              hidden={nodesOnly}
              disabled={nodesOnly}
              className="tf-tool"
              onClick={() => create('group')}
            >
              <Layers size={15} />
              {t('canvas.addGroup')}
            </button>
            {!nodesOnly && !hopOnly && (
              <button className="tf-tool" onClick={() => create('chain')}>
                <Link2 size={15} />
                {t('canvas.addChain')}
              </button>
            )}
            {selected && !hopOnly && (
              <button className="tf-tool" aria-label={t('canvas.disconnect')} onClick={() => select('')}>
                <Unlink size={16} />
              </button>
            )}
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  )
}

export function MemberList({
  members,
  library,
  change,
}: {
  members: string[]
  library: ProxyNode[]
  change: (next: string[]) => void
}) {
  const { t } = useI18n()
  const [q, set] = useState('')
  const results = library.filter((n) =>
    (n.name + ' ' + origin(n, t)).toLowerCase().includes(q.trim().toLowerCase()),
  )
  return (
    <section>
      <h3>
        <Activity size={16} />
        {t('canvas.members')} · {members.length}
      </h3>
      <input
        type="search"
        placeholder={t('canvas.find')}
        value={q}
        onChange={(e) => set(e.target.value)}
      />
      <div className="tf-picker">
        {results.map((n) => (
          <div key={n.id} className="tf-choice">
            <label>
              <input
                type="checkbox"
                checked={members.includes(n.id)}
                onChange={(e) =>
                  change(e.target.checked ? [...members, n.id] : members.filter((id) => id !== n.id))
                }
              />
              <span>
                <strong>{n.name}</strong>
                <small>{origin(n, t)}</small>
              </span>
            </label>
            <Delay id={n.id} />
          </div>
        ))}
        {!results.length && <p>{t('canvas.noMatches')}</p>}
      </div>
    </section>
  )
}
