/** Localized labels and tones for core download states and errors. */
import type { MessageKey } from '../i18n'
import type {
  CoreDownloadErrorKind,
  CoreDownloadState,
  CoreTaskErrorCode,
} from './core-downloads'

export type CoreDownloadTone = 'neutral' | 'accent' | 'indigo' | 'success' | 'danger'

export const CORE_DOWNLOAD_STATE_META: Record<
  CoreDownloadState,
  { labelKey: MessageKey; tone: CoreDownloadTone }
> = {
  resolving: { labelKey: 'cores.downloads.state.resolving', tone: 'accent' },
  downloading: { labelKey: 'cores.downloads.state.downloading', tone: 'accent' },
  verifying: { labelKey: 'cores.downloads.state.verifying', tone: 'indigo' },
  succeeded: { labelKey: 'cores.downloads.state.succeeded', tone: 'success' },
  failed: { labelKey: 'cores.downloads.state.failed', tone: 'danger' },
  canceled: { labelKey: 'cores.downloads.state.canceled', tone: 'neutral' },
}

export const CORE_DOWNLOAD_ERROR_KEYS: Record<CoreDownloadErrorKind, MessageKey> = {
  invalid_request: 'cores.downloads.error.invalid_request',
  forbidden: 'cores.downloads.error.forbidden',
  download_busy: 'cores.downloads.error.download_busy',
  download_not_found: 'cores.downloads.error.download_not_found',
  not_found: 'cores.downloads.error.not_found',
  internal_error: 'cores.downloads.error.internal_error',
  network: 'cores.downloads.error.network',
  timeout: 'cores.downloads.error.timeout',
  invalid_json: 'cores.downloads.error.invalid_json',
  invalid_response: 'cores.downloads.error.invalid_response',
  http: 'cores.downloads.error.http',
}

export const CORE_TASK_ERROR_KEYS: Record<CoreTaskErrorCode, MessageKey> = {
  interrupted: 'cores.downloads.taskError.interrupted',
  internal_error: 'cores.downloads.taskError.internal_error',
  release_not_found: 'cores.downloads.taskError.release_not_found',
  asset_not_found: 'cores.downloads.taskError.asset_not_found',
  rate_limited: 'cores.downloads.taskError.rate_limited',
  upstream_timeout: 'cores.downloads.taskError.upstream_timeout',
  upstream_error: 'cores.downloads.taskError.upstream_error',
  invalid_metadata: 'cores.downloads.taskError.invalid_metadata',
  archive_too_large: 'cores.downloads.taskError.archive_too_large',
  download_failed: 'cores.downloads.taskError.download_failed',
  size_mismatch: 'cores.downloads.taskError.size_mismatch',
  checksum_mismatch: 'cores.downloads.taskError.checksum_mismatch',
  invalid_gzip: 'cores.downloads.taskError.invalid_gzip',
  decompressed_too_large: 'cores.downloads.taskError.decompressed_too_large',
  disk_full: 'cores.downloads.taskError.disk_full',
  storage_error: 'cores.downloads.taskError.storage_error',
}

/** Map a task error code to a localized message; unknown codes use a fallback. */
export function coreTaskErrorKey(code: string | null): MessageKey {
  if (code !== null && Object.hasOwn(CORE_TASK_ERROR_KEYS, code)) {
    return CORE_TASK_ERROR_KEYS[code as CoreTaskErrorCode]
  }
  return 'cores.downloads.taskError.unknown'
}
