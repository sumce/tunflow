import { create } from 'zustand'
import { persist } from 'zustand/middleware'
import type { Locale } from '../i18n'
import { PREFERENCES_STORAGE_KEY } from '../lib/preferences'
import type { ThemePreference } from '../lib/theme'

type PreferencesState = {
  theme: ThemePreference
  locale: Locale
  setTheme: (theme: ThemePreference) => void
  setLocale: (locale: Locale) => void
}

/**
 * UI preferences persisted to localStorage. Dark is the default to match the
 * dark-first network-tool visual language; Chinese is the default locale.
 */
export const usePreferencesStore = create<PreferencesState>()(
  persist(
    (set) => ({
      theme: 'dark',
      locale: 'zh-CN',
      setTheme: (theme) => set({ theme }),
      setLocale: (locale) => set({ locale }),
    }),
    {
      name: PREFERENCES_STORAGE_KEY,
      version: 1,
      partialize: (state) => ({ theme: state.theme, locale: state.locale }),
    },
  ),
)
