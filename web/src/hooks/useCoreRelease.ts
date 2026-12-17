import { useEffect, useRef, useState } from 'react'
import {
  CoreReleaseError,
  resolveCoreRelease,
  type CoreRelease,
  type CoreReleaseErrorKind,
  type CoreReleaseQuery,
} from '../lib/api'

export type ReleaseState =
  | { status: 'idle' }
  | { status: 'loading' }
  | { status: 'success'; release: CoreRelease }
  | { status: 'error'; kind: CoreReleaseErrorKind }

export function useCoreRelease() {
  const [state, setState] = useState<ReleaseState>({ status: 'idle' })
  const active = useRef<AbortController | null>(null)

  useEffect(() => () => active.current?.abort(), [])

  function reset() {
    active.current?.abort()
    active.current = null
    setState({ status: 'idle' })
  }

  async function check(query: CoreReleaseQuery) {
    if (active.current) return
    const controller = new AbortController()
    active.current = controller
    setState({ status: 'loading' })
    try {
      const release = await resolveCoreRelease(query, controller.signal)
      if (!controller.signal.aborted) setState({ status: 'success', release })
    } catch (error) {
      if (controller.signal.aborted) return
      const kind = error instanceof CoreReleaseError ? error.kind : 'network'
      setState({ status: 'error', kind })
    } finally {
      // A change of query can start a new check before the old one settles.
      if (active.current === controller) active.current = null
    }
  }

  return { state, reset, check }
}
