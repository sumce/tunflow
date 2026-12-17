import * as Tooltip from '@radix-ui/react-tooltip'
import { LoaderCircle } from 'lucide-react'
import { lazy, Suspense } from 'react'
import { BrowserRouter, Route, Routes } from 'react-router-dom'
import { AppShell } from './components/layout/AppShell'
import { useHealthPolling } from './hooks/useHealthPolling'
import { useThemeEffect } from './hooks/useTheme'
import { useI18n } from './i18n/useI18n'
import { CoresPage } from './pages/CoresPage'
import { DiagnosticsPage } from './pages/DiagnosticsPage'
import { InterfacesPage } from './pages/InterfacesPage'
import { NodesPage } from './pages/NodesPage'
import { NotFoundPage } from './pages/NotFoundPage'
import { OverviewPage } from './pages/OverviewPage'
import { SettingsPage } from './pages/SettingsPage'
import { SubscriptionsPage } from './pages/SubscriptionsPage'

// React Flow is only needed on the topology page, so keep it out of the initial bundle.
const TopologyPage = lazy(() =>
  import('./pages/TopologyPage').then((module) => ({ default: module.TopologyPage })),
)

function PageLoading() {
  const { t } = useI18n()
  return (
    <div
      role="status"
      aria-live="polite"
      className="flex min-h-[42vh] items-center justify-center gap-2.5 text-sm text-muted"
    >
      <LoaderCircle className="h-4 w-4 animate-spin text-accent" aria-hidden="true" />
      {t('common.loading')}
    </div>
  )
}

export default function App() {
  useThemeEffect()
  useHealthPolling()

  return (
    <Tooltip.Provider delayDuration={150} skipDelayDuration={300}>
      <BrowserRouter>
        <Routes>
          <Route element={<AppShell />}>
            <Route index element={<OverviewPage />} />
            <Route path="interfaces" element={<InterfacesPage />} />
            <Route path="subscriptions" element={<SubscriptionsPage />} />
            <Route path="nodes" element={<NodesPage />} />
            <Route
              path="topology"
              element={
                <Suspense fallback={<PageLoading />}>
                  <TopologyPage />
                </Suspense>
              }
            />
            <Route path="diagnostics" element={<DiagnosticsPage />} />
            <Route path="cores" element={<CoresPage />} />
            <Route path="settings" element={<SettingsPage />} />
            <Route path="*" element={<NotFoundPage />} />
          </Route>
        </Routes>
      </BrowserRouter>
    </Tooltip.Provider>
  )
}
