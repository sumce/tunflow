import { useEffect, useSyncExternalStore } from 'react'
import { applyTheme, getSystemTheme, resolveTheme, type ResolvedTheme } from '../lib/theme'
import { usePreferencesStore } from '../store/preferences'

const DARK_MEDIA_QUERY = '(prefers-color-scheme: dark)'

function subscribeToSystemTheme(onChange: () => void): () => void {
  const media = window.matchMedia(DARK_MEDIA_QUERY)
  media.addEventListener('change', onChange)
  return () => media.removeEventListener('change', onChange)
}

/** Resolves `system` against the current OS color scheme and tracks changes. */
export function useResolvedTheme(): ResolvedTheme {
  const preference = usePreferencesStore((state) => state.theme)
  const systemTheme = useSyncExternalStore<ResolvedTheme>(
    subscribeToSystemTheme,
    getSystemTheme,
    () => 'dark',
  )
  return preference === 'system' ? systemTheme : preference
}

/** Keeps the `<html>` classes and color scheme in sync with the stored preference. */
export function useThemeEffect(): void {
  const theme = usePreferencesStore((state) => state.theme)

  useEffect(() => {
    applyTheme(resolveTheme(theme))
    if (theme !== 'system') return

    const media = window.matchMedia(DARK_MEDIA_QUERY)
    const handleChange = () => applyTheme(getSystemTheme())
    media.addEventListener('change', handleChange)
    return () => media.removeEventListener('change', handleChange)
  }, [theme])
}
