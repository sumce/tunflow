import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
// React Flow's full theme first so Tailwind utilities win when both target the same element.
import '@xyflow/react/dist/style.css'
import './index.css'
import './workspace.css'
import App from './App'
import { applyTheme, resolveTheme } from './lib/theme'
import { usePreferencesStore } from './store/preferences'

// Apply the persisted theme before the first React render. Zustand's persist
// middleware hydrates synchronously from localStorage when the store is created.
applyTheme(resolveTheme(usePreferencesStore.getState().theme))

const rootElement = document.getElementById('root')
if (!rootElement) {
  throw new Error('TunFlow WebUI root element #root was not found')
}

createRoot(rootElement).render(
  <StrictMode>
    <App />
  </StrictMode>,
)
