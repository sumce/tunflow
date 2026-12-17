import * as Dialog from '@radix-ui/react-dialog'
import { X } from 'lucide-react'
import { useI18n } from '../../i18n/useI18n'
import { WEBUI_VERSION } from '../../lib/app-meta'
import { buttonStyles } from '../ui/buttonStyles'
import { BrandMark } from './BrandMark'
import { SidebarNav } from './SidebarNav'

type MobileNavProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
}

/** Mobile navigation drawer built on the Radix Dialog primitive (focus trap + Esc to close). */
export function MobileNav({ open, onOpenChange }: MobileNavProps) {
  const { t } = useI18n()

  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 z-50 bg-slate-950/60 backdrop-blur-sm data-[state=open]:animate-overlay-in" />
        <Dialog.Content
          className="fixed inset-y-0 left-0 z-50 flex w-72 max-w-[86vw] flex-col border-r border-border bg-surface shadow-2xl outline-none data-[state=open]:animate-drawer-in"
          onCloseAutoFocus={(event) => {
            // Return focus to the hamburger button that opened the drawer.
            const trigger = document.getElementById('nav-menu-button')
            if (trigger) {
              event.preventDefault()
              trigger.focus()
            }
          }}
        >
          <div className="flex h-16 shrink-0 items-center justify-between gap-3 border-b border-border/70 px-4">
            <Dialog.Title className="flex min-w-0 items-center gap-3 text-left">
              <BrandMark className="h-8 w-8" />
              <span className="flex min-w-0 flex-col">
                <span className="text-sm font-semibold leading-none tracking-tight text-foreground">
                  {t('app.name')}
                </span>
                <span className="mt-1.5 truncate text-[11px] leading-none text-faint">
                  {t('app.tagline')}
                </span>
              </span>
            </Dialog.Title>
            <Dialog.Description className="sr-only">
              {t('nav.drawerDescription')}
            </Dialog.Description>
            <Dialog.Close asChild>
              <button
                type="button"
                aria-label={t('nav.closeLabel')}
                title={t('nav.closeLabel')}
                className={buttonStyles({ variant: 'ghost', size: 'icon' })}
              >
                <X className="h-[18px] w-[18px]" aria-hidden="true" />
              </button>
            </Dialog.Close>
          </div>

          <div className="min-h-0 flex-1 overflow-y-auto px-3 py-5">
            <SidebarNav onNavigate={() => onOpenChange(false)} />
          </div>

          <div className="shrink-0 border-t border-border/70 px-4 py-4">
            <div className="flex items-center justify-between gap-2">
              <span className="text-xs font-medium text-foreground">
                {t('sidebar.footer.title')}
              </span>
              <span className="font-mono text-[10px] text-faint">
                {t('sidebar.footer.version', { version: WEBUI_VERSION })}
              </span>
            </div>
            <p className="mt-1.5 text-[11px] leading-5 text-faint">
              {t('sidebar.footer.description')}
            </p>
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  )
}
