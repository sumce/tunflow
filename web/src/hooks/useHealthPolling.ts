import { useEffect } from 'react'
import { useHealthStore } from '../store/health'

export const HEALTH_POLL_INTERVAL_MS = 15000

/**
 * Polls the Controller health endpoint on mount, on an interval while the page
 * is visible, when the tab becomes visible again, and when the browser comes
 * back online.
 */
export function useHealthPolling(): void {
  const refresh = useHealthStore((state) => state.refresh)

  useEffect(() => {
    void refresh()

    const intervalId = window.setInterval(() => {
      if (document.visibilityState === 'visible') void refresh()
    }, HEALTH_POLL_INTERVAL_MS)

    const handleVisibilityChange = () => {
      if (document.visibilityState === 'visible') void refresh()
    }
    const handleOnline = () => {
      void refresh()
    }

    document.addEventListener('visibilitychange', handleVisibilityChange)
    window.addEventListener('online', handleOnline)

    return () => {
      window.clearInterval(intervalId)
      document.removeEventListener('visibilitychange', handleVisibilityChange)
      window.removeEventListener('online', handleOnline)
    }
  }, [refresh])
}
