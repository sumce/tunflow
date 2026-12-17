import { useEffect } from 'react'
import { useLocation } from 'react-router-dom'
import { useI18n } from '../i18n/useI18n'
import { findNavItem } from '../lib/navigation'

/** Keeps `<html lang>` and the document title in sync with locale and route. */
export function useDocumentMeta(): void {
  const { pathname } = useLocation()
  const { t, locale } = useI18n()

  useEffect(() => {
    document.documentElement.lang = locale
  }, [locale])

  useEffect(() => {
    const navItem = findNavItem(pathname)
    const pageTitle = navItem ? t(navItem.labelKey) : t('notFound.title')
    document.title = `${pageTitle} · ${t('app.name')}`
  }, [pathname, t])
}
