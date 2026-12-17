import { useCallback } from 'react'
import { translate, type Locale, type MessageKey, type TranslateVars } from './index'
import { usePreferencesStore } from '../store/preferences'

export type Translate = (key: MessageKey, vars?: TranslateVars) => string

export function useI18n(): { locale: Locale; t: Translate } {
  const locale = usePreferencesStore((state) => state.locale)
  const t = useCallback<Translate>((key, vars) => translate(locale, key, vars), [locale])
  return { locale, t }
}
