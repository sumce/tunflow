/**
 * Formats an epoch timestamp or an ISO date string for the active locale.
 * Unparseable string values (for example a non-ISO server time) are returned
 * verbatim instead of being replaced by a made-up date.
 */
export function formatDateTime(value: number | string, locale: string): string {
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) {
    return typeof value === 'string' && value.length > 0 ? value : '—'
  }
  return new Intl.DateTimeFormat(locale, { dateStyle: 'medium', timeStyle: 'medium' }).format(date)
}
