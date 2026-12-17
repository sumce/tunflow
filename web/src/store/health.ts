import { create } from 'zustand'
import { fetchHealth, HealthRequestError, type HealthResponse } from '../lib/api'

export type ControllerStatus = 'checking' | 'online' | 'offline'

export type HealthErrorKind = 'timeout' | 'network' | 'http' | 'invalid' | 'unhealthy'

export type HealthError = {
  kind: HealthErrorKind
  httpStatus?: number
  reportedStatus?: string
}

type HealthState = {
  status: ControllerStatus
  data: HealthResponse | null
  error: HealthError | null
  /** Epoch milliseconds of the last completed check attempt. */
  lastCheckedAt: number | null
  isRefreshing: boolean
  refresh: () => Promise<void>
}

let activeController: AbortController | null = null
let requestSequence = 0

/**
 * Controller health state shared by the top bar, overview card and settings.
 * Only real responses from GET /api/v1/health are stored; there is no
 * placeholder or simulated runtime data.
 */
export const useHealthStore = create<HealthState>()((set) => ({
  status: 'checking',
  data: null,
  error: null,
  lastCheckedAt: null,
  isRefreshing: false,

  refresh: async () => {
    const sequence = ++requestSequence
    activeController?.abort()
    const controller = new AbortController()
    activeController = controller
    set({ isRefreshing: true })

    try {
      const data = await fetchHealth(controller.signal)
      if (sequence !== requestSequence) return

      if (data.name !== 'tunflow') {
        set({
          status: 'offline',
          data: null,
          error: { kind: 'invalid' },
          lastCheckedAt: Date.now(),
          isRefreshing: false,
        })
        return
      }

      if (data.status !== 'ok') {
        set({
          status: 'offline',
          data: null,
          error: { kind: 'unhealthy', reportedStatus: data.status },
          lastCheckedAt: Date.now(),
          isRefreshing: false,
        })
        return
      }

      set({
        status: 'online',
        data,
        error: null,
        lastCheckedAt: Date.now(),
        isRefreshing: false,
      })
    } catch (error) {
      if (sequence !== requestSequence || controller.signal.aborted) return

      const healthError: HealthError =
        error instanceof HealthRequestError
          ? { kind: error.kind, httpStatus: error.httpStatus }
          : { kind: 'network' }

      set({
        status: 'offline',
        data: null,
        error: healthError,
        lastCheckedAt: Date.now(),
        isRefreshing: false,
      })
    } finally {
      if (activeController === controller) activeController = null
    }
  },
}))
