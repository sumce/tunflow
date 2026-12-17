import type { MessageKey } from '../i18n'
import type { ControllerStatus, HealthErrorKind } from '../store/health'

export type ControllerStatusTone = 'accent' | 'success' | 'danger'

type ControllerStatusMeta = {
  /** Short label used in pills and badges. */
  labelKey: MessageKey
  titleKey: MessageKey
  descriptionKey: MessageKey
  tone: ControllerStatusTone
  dotClass: string
}

export const CONTROLLER_STATUS_META: Record<ControllerStatus, ControllerStatusMeta> = {
  checking: {
    labelKey: 'topbar.controllerChecking',
    titleKey: 'health.state.checking.title',
    descriptionKey: 'health.state.checking.description',
    tone: 'accent',
    dotClass: 'bg-accent animate-pulse',
  },
  online: {
    labelKey: 'topbar.controllerOnline',
    titleKey: 'health.state.online.title',
    descriptionKey: 'health.state.online.description',
    tone: 'success',
    dotClass: 'bg-success',
  },
  offline: {
    labelKey: 'topbar.controllerOffline',
    titleKey: 'health.state.offline.title',
    descriptionKey: 'health.state.offline.description',
    tone: 'danger',
    dotClass: 'bg-danger',
  },
}

export const HEALTH_ERROR_KEYS: Record<HealthErrorKind, MessageKey> = {
  timeout: 'health.error.timeout',
  network: 'health.error.network',
  http: 'health.error.http',
  invalid: 'health.error.invalid',
  unhealthy: 'health.error.unhealthy',
}
