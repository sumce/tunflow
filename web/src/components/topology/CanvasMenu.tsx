import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { useI18n } from '../../i18n/useI18n'
import type { Point } from '../../lib/policy'

export type Choice = {
  label: string
  run: () => void
  disabled?: boolean
  danger?: boolean
  key?: string
}
export type Menu = { at: Point; choices: Choice[]; search?: boolean }
export function CanvasMenu({ menu, close }: { menu: Menu; close: () => void }) {
  const { t } = useI18n()
  const panel = useRef<HTMLDivElement>(null)
  const [query, search] = useState('')
  const visible = menu.choices.filter((x) => x.label.toLowerCase().includes(query.trim().toLowerCase()))
  const trigger = useRef(document.activeElement)
  useLayoutEffect(() => {
    const el = panel.current!
    const original = trigger.current
    el.style.left = Math.max(8, Math.min(menu.at.x, innerWidth - el.offsetWidth - 8)) + 'px'
    el.style.top = Math.max(8, Math.min(menu.at.y, innerHeight - el.offsetHeight - 8)) + 'px'
    el.querySelector<HTMLElement>('input,button:enabled')?.focus({ preventScroll: true })
    return () => {
      if (original instanceof HTMLElement) original.focus({ preventScroll: true })
    }
  }, [menu])
  useEffect(() => {
    const outside = (e: PointerEvent) => {
      if (!panel.current?.contains(e.target as Node)) close()
    }
    document.addEventListener('pointerdown', outside, true)
    return () => document.removeEventListener('pointerdown', outside, true)
  }, [close])
  return createPortal(
    <div
      className="tf-cmenu"
      role="menu"
      ref={panel}
      onContextMenu={(e) => e.preventDefault()}
      onKeyDown={(e) => {
        e.stopPropagation()
        if (e.key === 'Escape' || e.key === 'Tab') {
          e.preventDefault()
          close()
          return
        }
        const items = Array.from(panel.current!.querySelectorAll<HTMLButtonElement>('button:enabled'))
        if (e.key === 'Enter' && e.target instanceof HTMLInputElement) {
          e.preventDefault()
          items[0]?.click()
        }
        if (!items.length || !['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(e.key)) return
        e.preventDefault()
        const index = items.indexOf(document.activeElement as HTMLButtonElement)
        const next =
          e.key === 'Home'
            ? 0
            : e.key === 'End'
              ? items.length - 1
              : e.key === 'ArrowDown'
                ? index + 1
                : index < 0
                  ? -1
                  : index - 1
        items[(next + items.length) % items.length].focus()
      }}
    >
      {menu.search && (
        <input
          type="search"
          placeholder={t('canvas.cards')}
          aria-label={t('canvas.cards')}
          value={query}
          onChange={(e) => search(e.target.value)}
        />
      )}
      {visible.map(({ label, run, disabled, danger, key }, i) => (
        <button
          role="menuitem"
          key={i}
          disabled={disabled}
          className={danger ? 'destructive' : ''}
          onClick={() => {
            close()
            run()
          }}
        >
          <span>{label}</span>
          {key && <kbd aria-hidden="true">{key}</kbd>}
        </button>
      ))}
      {!visible.length && <small>{t('canvas.noMatches')}</small>}
    </div>,
    document.body,
  )
}
