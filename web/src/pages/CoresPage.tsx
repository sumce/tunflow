import { Link } from 'react-router-dom'
import { Cpu, LoaderCircle, Search } from 'lucide-react'
import { useState } from 'react'
import { DownloadTasks } from '../components/cores/DownloadTasks'
import { ReleaseDetails } from '../components/cores/ReleaseDetails'
import { RuntimePreparePanel } from '../components/cores/RuntimePreparePanel'
import { Button } from '../components/ui/Button'
import { IconTile } from '../components/ui/IconTile'
import { PageHeader } from '../components/ui/PageHeader'
import { Panel } from '../components/ui/Panel'
import { useCoreDownloads } from '../hooks/useCoreDownloads'
import { useCoreRelease } from '../hooks/useCoreRelease'
import { useI18n } from '../i18n/useI18n'
import { isCoreVersion, type CoreArch } from '../lib/api'
import { cn } from '../lib/cn'

type QueryMode = 'latest' | 'specific'

type OptionsProps<T extends string> = {
  name: string
  label: string
  options: readonly { value: T; label: string }[]
  value: T
  onChange: (value: T) => void
}

function Options<T extends string>({ name, label, options, value, onChange }: OptionsProps<T>) {
  return (
    <fieldset className="min-w-0">
      <legend className="mb-2 text-sm font-medium">{label}</legend>
      <div className="grid grid-cols-2 gap-1 rounded-lg border border-border bg-surface-2/60 p-1">
        {options.map((option) => (
          <label
            key={option.value}
            className={cn(
              'flex min-h-8 cursor-pointer items-center justify-center rounded-md border px-1 text-center text-xs font-medium transition-colors has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-accent xl:text-[13px]',
              value === option.value
                ? 'border-accent/40 bg-accent-soft text-accent-strong'
                : 'border-transparent text-muted hover:bg-surface-3/60 hover:text-foreground',
            )}
          >
            <input
              type="radio"
              className="sr-only"
              name={name}
              value={option.value}
              checked={value === option.value}
              onChange={() => onChange(option.value)}
            />
            {option.label}
          </label>
        ))}
      </div>
    </fieldset>
  )
}

export function CoresPage() {
  const { t } = useI18n()
  const [arch, setArch] = useState<CoreArch>('amd64')
  const [mode, setMode] = useState<QueryMode>('latest')
  const [version, setVersion] = useState('')
  const { state, check, reset } = useCoreRelease()
  const downloads = useCoreDownloads()
  const loading = state.status === 'loading'
  const invalid = mode === 'specific' && !isCoreVersion(version)

  return (
    <div className="animate-fade-in space-y-6 sm:space-y-8">
      <PageHeader
        eyebrow={t('nav.group.operations')}
        title={t('nav.cores')}
        description={t('cores.description')}
      />
      <Link className="focus-ring inline-flex text-sm font-medium text-accent hover:underline" to="/settings">{t('canvas.ops')} →</Link>

      <Panel className="px-4 sm:px-6">
        <div className="flex items-center justify-between gap-3 border-b border-border/70 py-5">
          <div className="flex items-center gap-3">
            <IconTile icon={Cpu} />
            <h2 className="text-lg font-semibold tracking-tight">Mihomo</h2>
          </div>
          <p className="flex flex-wrap justify-end gap-x-2 text-sm text-muted">
            {t('cores.os')}
            <span className="font-medium text-foreground">Linux</span>
          </p>
        </div>

        <form
          className="grid items-start gap-5 py-6 sm:grid-cols-2 lg:grid-cols-[1.1fr_1fr_auto] lg:gap-4 xl:gap-6"
          onSubmit={(event) => {
            event.preventDefault()
            if (loading || invalid) return
            void check(mode === 'specific' ? { arch, version } : { arch })
          }}
        >
          <div className="min-w-0 space-y-2">
            <Options
              name="arch"
              label={t('cores.arch')}
              value={arch}
              options={[
                { value: 'amd64', label: 'amd64 (x86_64)' },
                { value: 'arm64', label: 'arm64 (ARM64)' },
              ]}
              onChange={(value) => {
                reset()
                setArch(value)
              }}
            />
            <p className="text-xs leading-5 text-muted">{t('cores.archHint')}</p>
          </div>

          <div className="min-w-0 space-y-3">
            <Options
              name="mode"
              label={t('cores.mode')}
              value={mode}
              options={[
                { value: 'latest', label: t('cores.latest') },
                { value: 'specific', label: t('cores.specific') },
              ]}
              onChange={(value) => {
                reset()
                setMode(value)
              }}
            />
            {mode === 'specific' ? (
              <div className="space-y-1.5">
                <label htmlFor="core-version" className="sr-only">
                  {t('cores.version')}
                </label>
                <input
                  id="core-version"
                  value={version}
                  required
                  autoComplete="off"
                  autoCapitalize="none"
                  spellCheck={false}
                  placeholder="v1.2.3"
                  aria-invalid={invalid && version.length > 0}
                  aria-describedby="core-version-hint"
                  onChange={(event) => {
                    reset()
                    setVersion(event.target.value)
                  }}
                  className="focus-ring h-10 w-full rounded-lg border border-border-strong bg-surface px-3 font-mono text-base placeholder:text-faint aria-invalid:border-danger sm:text-sm"
                />
                <p
                  id="core-version-hint"
                  className={cn(
                    'text-xs leading-5 text-muted',
                    invalid && version.length > 0 && 'text-danger',
                  )}
                >
                  {t('cores.versionHint')}
                </p>
              </div>
            ) : null}
          </div>

          <Button
            type="submit"
            variant="primary"
            disabled={loading || invalid}
            aria-busy={loading}
            className="sm:col-span-2 sm:justify-self-end lg:col-span-1 lg:mt-7 lg:h-[42px]"
          >
            {loading ? (
              <LoaderCircle className="h-4 w-4 animate-spin" aria-hidden="true" />
            ) : (
              <Search className="h-4 w-4" aria-hidden="true" />
            )}
            {t(loading ? 'cores.checking' : 'cores.check')}
          </Button>
        </form>

        <ReleaseDetails
          state={state}
          downloads={{
            starting: downloads.starting,
            active: downloads.active,
            artifacts: downloads.artifacts,
            onDownload: (release) => {
              void downloads.start(release.arch, release.version)
            },
          }}
        />
      </Panel>

      <RuntimePreparePanel
        artifacts={downloads.artifacts}
        artifactsLoaded={downloads.artifactsLoaded}
        onRefreshArtifacts={downloads.refresh}
      />

      <DownloadTasks downloads={downloads} />
    </div>
  )
}
