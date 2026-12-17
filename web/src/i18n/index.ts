import { enUS } from './messages/en-US'
import { zhCN, type MessageKey } from './messages/zh-CN'

export const LOCALES = ['zh-CN', 'en-US'] as const
export type Locale = (typeof LOCALES)[number]

export const DEFAULT_LOCALE: Locale = 'zh-CN'

const dictionaries: Record<Locale, Record<MessageKey, string>> = {
  'zh-CN': zhCN,
  'en-US': enUS,
}

export type TranslateVars = Record<string, string | number>

/**
 * Interpolates `{name}` placeholders with the supplied variables.
 * Unknown placeholders are left untouched so missing variables stay visible.
 */
export function translate(locale: Locale, key: MessageKey, vars?: TranslateVars): string {
  const template = dictionaries[locale][key] ?? zhCN[key]
  if (!vars) return template
  return template.replace(/\{(\w+)\}/g, (match, name: string) =>
    name in vars ? String(vars[name]) : match,
  )
}

export type { MessageKey }
