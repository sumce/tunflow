import { Check, Copy } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useI18n } from '../../i18n/useI18n'
import { cn } from '../../lib/cn'
import { Button } from '../ui/Button'

/** SHA-256 value with a copy action; selection works when the Clipboard API is unavailable. */
export function Digest({ sha256, className }: { sha256: string; className?: string }) {
  const { t } = useI18n()
  const [feedback, setFeedback] = useState<'idle' | 'copied' | 'failed'>('idle')

  useEffect(() => {
    if (feedback !== 'copied') return
    const timer = window.setTimeout(() => setFeedback('idle'), 2500)
    return () => window.clearTimeout(timer)
  }, [feedback])

  async function copy() {
    try {
      await navigator.clipboard.writeText(sha256)
      setFeedback('copied')
    } catch {
      // The Clipboard API may be unavailable on a router served over HTTP.
      setFeedback('failed')
    }
  }

  return (
    <div
      className={cn(
        'col-span-full grid min-w-0 grid-cols-[1fr_auto] items-center gap-x-3 gap-y-1 sm:grid-cols-[8rem_1fr_auto]',
        className,
      )}
    >
      <dt className="text-xs font-medium text-muted">SHA-256</dt>
      <dd className="col-span-2 min-w-0 sm:col-span-1">
        <code className="select-all break-all font-mono text-[13px] leading-6">{sha256}</code>
      </dd>
      <dd className="col-start-2 row-start-1 sm:col-start-3">
        <Button
          size="sm"
          variant="ghost"
          aria-label={t('cores.copyAria')}
          onClick={() => void copy()}
          className="px-2"
        >
          {feedback === 'copied' ? (
            <Check className="h-4 w-4 text-success" aria-hidden="true" />
          ) : (
            <Copy className="h-4 w-4" aria-hidden="true" />
          )}
          {t(feedback === 'copied' ? 'cores.copied' : 'cores.copy')}
        </Button>
      </dd>
      <dd
        role="status"
        className={feedback === 'failed' ? 'col-span-full text-xs leading-5 text-danger' : 'sr-only'}
      >
        {feedback === 'failed' && t('cores.copyFailed')}
        {feedback === 'copied' && t('cores.copied')}
      </dd>
    </div>
  )
}
