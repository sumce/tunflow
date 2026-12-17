import { ArrowLeft, Compass } from 'lucide-react'
import { Link } from 'react-router-dom'
import { buttonStyles } from '../components/ui/buttonStyles'
import { IconTile } from '../components/ui/IconTile'
import { useI18n } from '../i18n/useI18n'

export function NotFoundPage() {
  const { t } = useI18n()

  return (
    <div className="animate-fade-in flex min-h-[62vh] flex-col items-center justify-center gap-5 text-center">
      <IconTile icon={Compass} tone="accent" size="lg" />
      <div className="space-y-2">
        <p className="eyebrow">404</p>
        <h1 className="text-2xl font-semibold tracking-tight text-foreground sm:text-[28px] sm:leading-9">
          {t('notFound.title')}
        </h1>
        <p className="mx-auto max-w-md text-sm leading-6 text-muted">{t('notFound.description')}</p>
      </div>
      <Link to="/" className={buttonStyles({ variant: 'secondary', size: 'sm' })}>
        <ArrowLeft className="h-4 w-4" aria-hidden="true" />
        {t('notFound.action')}
      </Link>
    </div>
  )
}
