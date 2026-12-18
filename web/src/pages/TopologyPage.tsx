import * as Dialog from '@radix-ui/react-dialog'
import { Network, Plus, X } from 'lucide-react'
import { useCallback, useEffect, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { PolicyEditor } from '../components/topology/PolicyEditor'
import { useI18n } from '../i18n/useI18n'
import {
  createInterface,
  fetchInterfaces,
  InterfaceApiError,
  type VirtualInterface,
} from '../lib/interfaces'
import { fetchNodes, type ProxyNode } from '../lib/nodes'

let lastInterface = ''

export function TopologyPage() {
  const { t } = useI18n()
  const [params, setParams] = useSearchParams()
  const [items, setItems] = useState<VirtualInterface[]>([])
  const [library, setLibrary] = useState<ProxyNode[]>([])
  const [loading, setLoading] = useState(true)
  const [failed, setFailed] = useState(false)
  const [creating, setCreating] = useState(params.has('create'))
  const [name, setName] = useState('')
  const [address, setAddress] = useState('')
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const reload = useCallback(async () => {
    try {
      const [interfaces, nodes] = await Promise.all([fetchInterfaces(), fetchNodes()])
      setItems(interfaces.filter((i) => i.exitMode === 'policy'))
      setLibrary(nodes)
      setFailed(false)
    } catch {
      setFailed(true)
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    const timer = window.setTimeout(reload, 0)
    return () => window.clearTimeout(timer)
  }, [reload])
  const item = items.find((i) => i.id === (params.get('interface') || lastInterface)) ?? items[0]
  const choose = (id: string) => {
    lastInterface = id
    setParams({ interface: id }, { replace: true })
  }

  const create = async () => {
    setSaving(true)
    setError('')
    try {
      const next = await createInterface({
        name: name.trim(),
        exitMode: 'policy',
        tunIPv4: address.trim() || undefined,
      })
      setItems((list) => [...list, next])
      choose(next.id)
      setCreating(false)
      setName('')
      setAddress('')
    } catch (e) {
      if (e instanceof InterfaceApiError && e.kind === 'invalid_tun_address') {
        setError(t('interfaces.address.invalid'))
        return
      }
      if (e instanceof InterfaceApiError && e.kind === 'tun_address_in_use') {
        setError(t('interfaces.address.conflict'))
        return
      }
      setError(
        t(
          e instanceof InterfaceApiError && e.kind === 'interface_exists'
            ? 'canvas.duplicate_name'
            : e instanceof InterfaceApiError && e.kind === 'invalid_request'
              ? 'canvas.invalid_name'
              : 'canvas.error',
        ),
      )
    } finally {
      setSaving(false)
    }
  }
  const open = () => {
    setError('')
    setCreating(true)
  }
  return (
    <>
      {item ? (
        <PolicyEditor key={item.id} {...{ item, library, items, choose, reload }} create={open} />
      ) : (
        <div className="tf-board tf-empty">
          {loading ? (
            t('common.loading')
          ) : failed ? (
            <>
              <p role="alert">{t('canvas.error')}</p>
              <button className="tf-tool" onClick={reload}>
                {t('canvas.retry')}
              </button>
            </>
          ) : (
            <>
              <Network size={36} strokeWidth={1.5} />
              <h2>{t('canvas.empty')}</h2>
              <p>{t('canvas.emptyHint')}</p>
              <button className="tf-tool primary" onClick={open}>
                <Plus size={16} />
                {t('canvas.new')}
              </button>
              {!library.length && <Link to="/nodes">{t('canvas.addNode')}</Link>}
            </>
          )}
        </div>
      )}
      <Dialog.Root
        open={creating}
        onOpenChange={(v) => {
          if (!saving) {
            setCreating(v)
            if (!v) setAddress('')
            if (!v && params.has('create')) setParams({}, { replace: true })
          }
        }}
      >
        <Dialog.Portal>
          <Dialog.Overlay className="fixed inset-0 z-50 bg-slate-950/35" />
          <Dialog.Content
            className="tf-create"
            onCloseAutoFocus={(e) => {
              e.preventDefault()
              document
                .querySelector<HTMLButtonElement>('[data-new-interface], .tf-empty button')
                ?.focus()
            }}
          >
            <div className="flex items-center justify-between">
              <Dialog.Title>{t('canvas.new')}</Dialog.Title>
              <Dialog.Close className="tf-tool" aria-label={t('canvas.close')}>
                <X size={18} />
              </Dialog.Close>
            </div>
            <Dialog.Description>{t('canvas.emptyHint')}</Dialog.Description>
            <form
              onSubmit={(e) => {
                e.preventDefault()
                void create()
              }}
            >
              <label>
                {t('interfaces.name')}
                <input
                  autoFocus
                  required
                  maxLength={48}
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                />
              </label>
              <details>
                <summary className="cursor-pointer text-sm">{t('interfaces.address.advanced')}</summary>
                <label className="mt-2">
                  TUN IPv4
                  <input
                    value={address}
                    placeholder={t('interfaces.address.auto')}
                    autoComplete="off"
                    maxLength={18}
                    onChange={(e) => setAddress(e.target.value)}
                  />
                </label>
                <p className="mt-2 text-xs">{t('interfaces.address.help')}</p>
              </details>
              {error && (
                <p role="alert" className="text-danger">
                  {error}
                </p>
              )}
              <div className="flex justify-end gap-2">
                <Dialog.Close className="tf-tool" type="button">
                  {t('canvas.cancel')}
                </Dialog.Close>
                <button className="tf-tool primary" type="submit" disabled={!name.trim() || saving}>
                  {t('canvas.create')}
                </button>
              </div>
            </form>
          </Dialog.Content>
        </Dialog.Portal>
      </Dialog.Root>
    </>
  )
}
