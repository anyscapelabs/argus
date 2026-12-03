import { GoArrowUpRight, GoSync } from 'react-icons/go'
import { FALLBACK_VERSION } from '../domains/updater/api'
import {
  useAutoUpdate,
  useCheckForUpdate,
  useInstallUpdate,
  useSetAutoUpdate,
  useUpdateStatus,
} from '../domains/updater/hooks'

export default function Updates() {
  const { data: status } = useUpdateStatus()
  const check = useCheckForUpdate()
  const update = useInstallUpdate()
  const auto = useAutoUpdate()
  const setAuto = useSetAutoUpdate()
  const version = status?.current || FALLBACK_VERSION
  const hasUpdate = status?.available ?? false
  const restarting = update.isSuccess && update.data?.state === 'restarting'
  const updateBusy = update.isPending || restarting
  const updateLabel = update.isPending ? 'Updating…' : restarting ? 'Restarting…' : 'Update'

  return (
    <div className="flex min-h-0 flex-1 flex-col overflow-y-auto p-6">
      <div className="mx-auto w-full max-w-3xl">
        <h1 className="text-2xl font-medium text-primary">This App</h1>
        <p className="mt-2 text-sm text-secondary">Updates and help for this app</p>
        <h2 className="mt-6 text-lg text-primary">Updates</h2>
        <div className="mt-2 flex items-center justify-between gap-4 rounded-lg border border-primary p-4">
          <div className="min-w-0">
            <p className="text-sm font-medium text-primary">Argus Agent {version}</p>
            <p className="mt-0.5 text-xs text-secondary">
              {hasUpdate ? 'Updates available' : 'You are on the latest version known'}
            </p>
          </div>
          {hasUpdate ? (
            <button
              type="button"
              disabled={updateBusy}
              className="flex shrink-0 items-center gap-1.5 rounded-full bg-accent px-4 py-1.5 text-sm text-accent-foreground transition-opacity hover:opacity-90 disabled:cursor-not-allowed disabled:opacity-60"
              onClick={() => update.mutate()}
            >
              {updateBusy && <GoSync size={14} className="animate-spin" aria-hidden="true" />}
              {updateLabel}
            </button>
          ) : (
            <button
              type="button"
              disabled={check.isPending}
              className="flex shrink-0 items-center gap-1.5 rounded-full bg-accent px-4 py-1.5 text-sm text-accent-foreground transition-opacity hover:opacity-90 disabled:cursor-not-allowed disabled:opacity-60"
              onClick={() => check.mutate()}
            >
              {check.isPending && <GoSync size={14} className="animate-spin" aria-hidden="true" />}
              {check.isPending ? 'Checking…' : 'Check for update'}
            </button>
          )}
        </div>
        {(update.error || check.error) && (
          <p role="alert" className="mt-2 text-sm text-danger">
            {update.error?.message || check.error?.message}
          </p>
        )}
        <div className="mt-2 flex items-center justify-between gap-4 rounded-lg border border-primary p-4">
          <div className="min-w-0">
            <p className="text-sm font-medium text-primary">Install updates automatically</p>
            <p className="mt-0.5 text-xs text-secondary">
              New versions install and restart Argus when no agent is running.
            </p>
          </div>
          <button
            type="button"
            role="switch"
            aria-checked={auto.data ?? true}
            aria-label="Install updates automatically"
            disabled={auto.isLoading || setAuto.isPending}
            onClick={() => setAuto.mutate(!(auto.data ?? true))}
            className={`relative h-6 w-11 shrink-0 rounded-full transition-colors disabled:cursor-not-allowed disabled:opacity-60 ${
              (auto.data ?? true) ? 'bg-accent' : 'bg-neutral-300 dark:bg-neutral-700'
            }`}
          >
            <span
              className={`absolute left-0.5 top-0.5 h-5 w-5 rounded-full bg-white transition-transform ${
                (auto.data ?? true) ? 'translate-x-5' : 'translate-x-0.5'
              }`}
            />
          </button>
        </div>
        <h2 className="mt-6 text-lg text-primary">Help</h2>
        <div className="mt-2 overflow-hidden rounded-lg border border-primary">
          <button type="button" className="flex w-full items-center justify-between px-4 py-3 text-left text-sm text-primary hover:bg-hover-primary">
            <span>Help Center</span>
            <GoArrowUpRight size={16} className="text-secondary" />
          </button>
          <div className="border-t border-primary" />
          <button type="button" className="flex w-full items-center justify-between px-4 py-3 text-left text-sm text-primary hover:bg-hover-primary">
            <span>Send feedback</span>
            <GoArrowUpRight size={16} className="text-secondary" />
          </button>
          <div className="border-t border-primary" />
          <div className="flex w-full items-center justify-between gap-3 px-4 py-3 text-left text-sm text-primary hover:bg-hover-primary">
            <div className="min-w-0">
              <div>Logs and Diagnostics</div>
              <div className="mt-0.5 text-xs text-secondary">View logs and run diagnostics</div>
            </div>
            <button
              type="button"
              className="shrink-0 rounded-full border border-primary px-3 py-1.5 text-sm text-primary hover:bg-hover-primary"
              onClick={() => {
                // TODO: fetch logs from DB and download as JSON
              }}
            >
              Export
            </button>
          </div>
          <div className="border-t border-primary" />
          <button type="button" className="flex w-full items-center justify-between px-4 py-3 text-left text-sm text-primary hover:bg-hover-primary">
            <span>About Argus Agent</span>
            <GoArrowUpRight size={16} className="text-secondary" />
          </button>
        </div>
      </div>
    </div>
  )
}
