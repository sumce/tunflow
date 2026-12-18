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

/** Format a positive byte count using binary units. */
export function formatBytes(bytes: number, locale: string): string {
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB']
  let unit = 0
  let size = bytes
  while (size >= 1024 && unit < units.length - 1) {
    size /= 1024
    unit++
  }
  const value = new Intl.NumberFormat(locale, { maximumFractionDigits: 2 }).format(size)
  return `${value} ${units[unit]}`
}

/** Format a byte-per-second value, keeping missing observations explicit. */
export function formatRate(value: number | null | undefined, locale: string): string {
  if (value === null || value === undefined || !Number.isFinite(value) || value < 0) return '—'
  return `${formatBytes(value, locale)}/s`
}
