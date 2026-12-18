import { useCallback, useEffect, useRef, useState } from 'react'
import {
  DashboardRequestError,
  fetchDashboard,
  type DashboardRange,
  type DashboardResponse,
} from '../lib/monitor'

export type DashboardState = {
  data: DashboardResponse | null
  error: DashboardRequestError | null
  loading: boolean
  reload: () => void
}

const POLL_INTERVAL_MS = 2000

/**
 * Loads one dashboard snapshot at a time. Hidden tabs pause the poll; older
 * responses are discarded; an error keeps the last good snapshot visible so the
 * page can show it as stale instead of blanking the whole dashboard.
 */
export function useDashboard(range: DashboardRange, interfaceId: string): DashboardState {
  const [data, setData] = useState<DashboardResponse | null>(null)
  const [error, setError] = useState<DashboardRequestError | null>(null)
  const [nonce, setNonce] = useState(0)
  const sequence = useRef(0)
  const reload = useCallback(() => setNonce((value) => value + 1), [])

  useEffect(() => {
    const current = ++sequence.current
    const controller = new AbortController()
    let timer: number | undefined
    let disposed = false

    const load = async () => {
      window.clearTimeout(timer)
      if (document.hidden) return
      try {
        const next = await fetchDashboard(range, interfaceId, controller.signal)
        if (disposed || current !== sequence.current) return
        setData(next)
        setError(null)
      } catch (caught) {
        if (disposed || current !== sequence.current) return
        if (caught instanceof DashboardRequestError && caught.kind === 'aborted') return
        setError(caught instanceof DashboardRequestError ? caught : new DashboardRequestError('network'))
      } finally {
        if (!disposed && current === sequence.current) {
          timer = window.setTimeout(() => void load(), POLL_INTERVAL_MS)
        }
      }
    }

    const onVisibility = () => {
      if (!document.hidden) {
        window.clearTimeout(timer)
        void load()
      }
    }
    void load()
    document.addEventListener('visibilitychange', onVisibility)
    return () => {
      disposed = true
      window.clearTimeout(timer)
      document.removeEventListener('visibilitychange', onVisibility)
      controller.abort()
    }
  }, [range, interfaceId, nonce])

  // Loading means no snapshot and no terminal error yet. A range/filter switch
  // or a manual refresh keeps the last snapshot visible instead of flashing a
  // full-page skeleton.
  return { data, error, loading: data === null && error === null, reload }
}
