import { bindingConflict, missingBindings, repairBindings } from './subgraphs'
import type { ProxyNode } from '../../lib/nodes'

import * as Dialog from '@radix-ui/react-dialog'
import { useState } from 'react'
import { useI18n } from '../../i18n/useI18n'
import type { Frame, Template } from '../../lib/policy'

export function FrameDialog({
  initial,
  inputs,
  outputs,
  name,
  save,
  close,
}: {
  initial: Frame
  inputs: string[]
  outputs: string[]
  name: (id: string) => string
  save: (f: Frame) => void
  close: () => void
}) {
  const { t } = useI18n()
  const [value, update] = useState(initial)
  const valid = [value.name, value.inLabel, value.outLabel].every((v) =>
    /^[\p{L}\p{N}][\p{L}\p{N} _.-]{0,47}$/u.test(v),
  )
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
          className="tf-targets tf-frame-dialog"
          aria-describedby={undefined}
          onKeyDown={(e) => e.stopPropagation()}
        >
          <Dialog.Title>{t('canvas.frame')}</Dialog.Title>
          <form
            className="tf-fields"
            onSubmit={(e) => {
              e.preventDefault()
              if (valid) save(value)
            }}
          >
            <label>
              {t('canvas.frameName')}
              <input
                autoFocus
                maxLength={48}
                value={value.name}
                onChange={(e) => update({ ...value, name: e.target.value })}
              />
            </label>
            {(['input', 'output'] as const).map((side) => {
              const key = side === 'input' ? 'inLabel' : 'outLabel'
              return (
                <label key={side}>
                  {t(side === 'input' ? 'canvas.inputPort' : 'canvas.outputPort')}
                  <input
                    maxLength={48}
                    value={value[key]}
                    onChange={(e) => update({ ...value, [key]: e.target.value })}
                  />
                  <select
                    value={value[side]}
                    onChange={(e) => update({ ...value, [side]: e.target.value })}
                  >
                    <option value="">—</option>
                    {(side === 'input' ? inputs : outputs).map((id) => (
                      <option key={id} value={id}>
                        {name(id)}
                      </option>
                    ))}
                  </select>
                </label>
              )
            })}
            {!valid && <p role="alert">{t('canvas.invalidFrame')}</p>}
            <div className="flex gap-2 justify-end">
              <button type="button" className="tf-tool" onClick={close}>
                {t('canvas.close')}
              </button>
              <button className="tf-tool primary" disabled={!valid}>
                {t('canvas.frame')}
              </button>
            </div>
          </form>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  )
}

export function RepairDialog({
  template,
  library,
  close,
  insert,
}: {
  template: Template
  library: ReadonlyMap<string, ProxyNode>
  close: () => void
  insert: (t: Template) => void
}) {
  const { t } = useI18n()
  const [choices, choose] = useState(new Map<string, string>())
  const missing = missingBindings(template, library)
  const value = repairBindings(template, choices)
  const ready = [...missing.keys()].every((id) => library.has(choices.get(id) ?? ''))
  const error = ready ? bindingConflict(value, library) : undefined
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
          className="tf-targets tf-frame-dialog tf-repair"
          onKeyDown={(e) => e.stopPropagation()}
        >
          <Dialog.Title>{template.frame.name}</Dialog.Title>
          <Dialog.Description>{t('canvas.missingRef')}</Dialog.Description>
          <form
            className="tf-fields"
            onSubmit={(e) => {
              e.preventDefault()
              if (ready && !error) insert(value)
            }}
          >
            {[...missing].map(([id, where]) => (
              <label key={id}>
                {[...where].join(' / ')}
                <select
                  value={choices.get(id) ?? ''}
                  onChange={(e) => choose(new Map(choices).set(id, e.target.value))}
                >
                  <option value="">{t('canvas.choose')}</option>
                  {[...library.values()].map((n) => (
                    <option key={n.id} value={n.id}>
                      {n.name} · {n.type.toUpperCase()}
                    </option>
                  ))}
                </select>
              </label>
            ))}
            {error && <p role="alert">{t(error.code, { hop: error.hop })}</p>}
            <div className="flex gap-2 justify-end">
              <button type="button" className="tf-tool" onClick={close}>
                {t('canvas.close')}
              </button>
              <button className="tf-tool primary" disabled={!ready || !!error}>
                {t('canvas.template')}
              </button>
            </div>
          </form>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  )
}
