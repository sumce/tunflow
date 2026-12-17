import { useCallback, useEffect, useSyncExternalStore, useState } from 'react'
import {
  cancelCoreDownload,
  createCoreDownload,
  fetchCoreArtifacts,
  fetchCoreDownload,
  fetchCoreDownloads,
  type CoreArch,
  type CoreDownloadTask,
} from '../lib/core-downloads'
import {
  CoreDownloadsController,
  type CoreDownloadsSnapshot,
  type CoreDownloadsTransport,
} from '../lib/core-downloads-controller'

export type CoreDownloads = CoreDownloadsSnapshot & {
  start: (arch: CoreArch, version: string) => Promise<void>
  cancel: (id: string) => Promise<void>
  retry: (task: Pick<CoreDownloadTask, 'arch' | 'version'>) => Promise<void>
  refresh: () => Promise<void>
}

function createTransport(): CoreDownloadsTransport {
  return {
    list: (signal) => fetchCoreDownloads(signal),
    get: (id, signal) => fetchCoreDownload(id, signal),
    create: (request, signal) => createCoreDownload(request, signal),
    cancel: (id, signal) => cancelCoreDownload(id, signal),
    artifacts: (signal) => fetchCoreArtifacts(signal),
  }
}

/**
 * Core download task state for the `/cores` page. Restores tasks and
 * artifacts when the page is shown, polls only while an active task exists
 * (and only while the page is visible), and aborts everything on unmount.
 */
export function useCoreDownloads(): CoreDownloads {
  const [controller] = useState(() => new CoreDownloadsController(createTransport()))
  const subscribe = useCallback(
    (listener: () => void) => controller.subscribe(listener),
    [controller],
  )
  const getSnapshot = useCallback(() => controller.getSnapshot(), [controller])
  const snapshot = useSyncExternalStore(subscribe, getSnapshot)

  useEffect(() => {
    const syncVisibility = () => {
      controller.setVisible(document.visibilityState === 'visible')
    }
    syncVisibility()
    void controller.activate()
    document.addEventListener('visibilitychange', syncVisibility)
    return () => {
      document.removeEventListener('visibilitychange', syncVisibility)
      controller.deactivate()
    }
  }, [controller])

  const start = useCallback(
    (arch: CoreArch, version: string) => controller.start(arch, version),
    [controller],
  )
  const cancel = useCallback((id: string) => controller.cancel(id), [controller])
  const retry = useCallback(
    (task: Pick<CoreDownloadTask, 'arch' | 'version'>) => controller.retry(task),
    [controller],
  )
  const refresh = useCallback(() => controller.refresh(), [controller])

  return { ...snapshot, start, cancel, retry, refresh }
}
