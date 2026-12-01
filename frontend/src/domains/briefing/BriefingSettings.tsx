import { useEffect, useRef, useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { IoChevronDown } from 'react-icons/io5'
import { briefings, type Preferences, type SettingsView } from './api'
import { useBriefingSettings } from './hooks'

const days = ['mon', 'tue', 'wed', 'thu', 'fri', 'sat', 'sun']
const sources = { responsibilities: 'Responsibilities', calendar: 'Calendar', gmail: 'Important emails', activity: 'Argus activity', suggestions: 'Suggestions' }
const sourceEntries = Object.entries(sources)
const emptyOptions = [
  { value: 'skip', label: 'Skip' },
  { value: 'nothing_urgent', label: 'Nothing urgent today' },
]

function toggle(xs: string[] | null, x: string) { return xs?.includes(x) ? xs.filter(i => i !== x) : [...(xs ?? []), x] }

function Toggle({ checked, onChange, label, disabled = false }: { checked: boolean; onChange: (next: boolean) => void; label: string; disabled?: boolean }) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      aria-label={label}
      disabled={disabled}
      onClick={() => onChange(!checked)}
      className={`relative inline-flex h-5 w-9 shrink-0 cursor-pointer items-center rounded-full border transition-colors disabled:cursor-not-allowed disabled:opacity-50 ${
        checked ? 'border-accent bg-accent' : 'border-secondary bg-secondary'
      }`}
    >
      <span className={`h-3.5 w-3.5 rounded-full bg-accent-foreground transition-transform ${checked ? 'translate-x-[18px]' : 'translate-x-0.5'}`} />
    </button>
  )
}

function Dropdown({ value, options, onChange, label }: { value: string; options: { value: string; label: string }[]; onChange: (next: string) => void; label: string }) {
  const [open, setOpen] = useState(false)
  const ref = useRef<HTMLDivElement | null>(null)
  useEffect(() => {
    if (!open) return
    const onPointerDown = (e: MouseEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node)) setOpen(false)
    }
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setOpen(false)
    }
    document.addEventListener('mousedown', onPointerDown)
    document.addEventListener('keydown', onKeyDown)
    return () => {
      document.removeEventListener('mousedown', onPointerDown)
      document.removeEventListener('keydown', onKeyDown)
    }
  }, [open])
  const selected = options.find((option) => option.value === value)?.label ?? value
  return (
    <div ref={ref} className="relative">
      <button
        type="button"
        aria-haspopup="listbox"
        aria-expanded={open}
        onClick={() => setOpen((v) => !v)}
        className="flex cursor-pointer items-center gap-1 rounded-full border border-secondary px-3 py-1.5 text-sm text-primary transition-colors hover:bg-hover-secondary"
      >
        <span>{selected}</span>
        <IoChevronDown size={14} className={`text-secondary transition-transform ${open ? 'rotate-180' : ''}`} />
      </button>
      {open && (
        <div role="listbox" aria-label={label} className="absolute right-0 z-20 mt-1 min-w-[12rem] rounded-xl border border-primary bg-primary p-1 shadow-lg">
          {options.map((option) => (
            <button
              key={option.value}
              type="button"
              role="option"
              aria-selected={value === option.value}
              onClick={() => { onChange(option.value); setOpen(false) }}
              className={`flex w-full cursor-pointer items-center rounded-lg px-2.5 py-1.5 text-left text-sm transition-colors ${
                value === option.value ? 'bg-secondary text-primary' : 'text-secondary hover:bg-hover-primary hover:text-primary'
              }`}
            >
              {option.label}
            </button>
          ))}
        </div>
      )}
    </div>
  )
}

function Form({ data, connect, tenant }: { data: SettingsView; connect: (id: string) => void; tenant: string }) {
  const [p, setP] = useState<Preferences>(data.preferences)
  const qc = useQueryClient()
  const save = useMutation({ mutationFn: (next: Preferences) => Promise.resolve(briefings.SaveSettings(next)), onSuccess: () => qc.invalidateQueries({ queryKey: ['briefing', tenant] }) })
  const edit = (next: Preferences) => { setP(next); save.mutate(next) }
  const connected = new Set(data.connected ?? [])
  return (
    <div className="mx-auto flex w-full max-w-3xl flex-1 flex-col gap-6 px-6 pb-8">
      <header className="flex flex-col gap-1">
        <h1 className="text-xl font-medium text-primary">Daily briefing</h1>
        <p className="text-sm text-secondary">Set the schedule and sources for your morning briefing.</p>
      </header>

      <section className="rounded-xl border border-primary">
        <div className="flex items-center justify-between gap-4 px-3 py-2">
          <div className="flex flex-col gap-1">
            <span className="text-sm font-medium text-primary">Morning briefing in chat</span>
            <span className="text-sm text-secondary">Start your day with a short summary in chat.</span>
          </div>
          <Toggle checked={p.enabled} onChange={enabled => edit({ ...p, enabled })} label="Morning briefing in chat" />
        </div>
      </section>

      <div className="flex flex-col gap-2">
        <h2 className="text-sm font-medium text-primary">Schedule</h2>
        <div className="rounded-xl border border-primary">
          <div className="flex flex-col gap-4 p-4 sm:flex-row sm:items-center sm:justify-between">
            <div className="flex flex-col gap-1">
              <span className="text-sm font-medium text-primary">Local time</span>
              <span className="text-sm text-secondary">Timezone: {data.timezone}</span>
            </div>
            <input
              type="time"
              required
              value={p.time}
              onChange={e => edit({ ...p, time: e.target.value })}
              className="cursor-pointer rounded-lg border border-secondary bg-primary px-2 py-2 text-sm text-primary outline-none focus:border-tertiary"
            />
          </div>
          <div className="mx-3 border-t border-primary" />
          <div className="flex flex-col gap-4 p-4 sm:flex-row sm:items-center sm:justify-between">
            <div className="flex flex-col gap-1">
              <span className="text-sm font-medium text-primary">Days</span>
              <span className="text-sm text-secondary">Which days Argus should send a briefing.</span>
            </div>
            <div role="group" aria-label="Briefing days" className="flex w-fit max-w-full flex-wrap items-center gap-1 rounded-full border border-secondary p-1">
              {days.map(d => (
                <button
                  key={d}
                  type="button"
                  aria-pressed={p.days?.includes(d) ?? false}
                  onClick={() => edit({ ...p, days: toggle(p.days, d) })}
                  className={`cursor-pointer rounded-full px-2.5 py-1 text-xs font-medium capitalize transition-colors ${
                    p.days?.includes(d) ? 'bg-secondary text-primary' : 'text-secondary hover:text-primary'
                  }`}
                >
                  {d}
                </button>
              ))}
            </div>
          </div>
          <div className="mx-3 border-t border-primary" />
          <div className="flex flex-col gap-4 p-4 sm:flex-row sm:items-center sm:justify-between">
            <div className="flex flex-col gap-1">
              <span className="text-sm font-medium text-primary">When nothing needs your attention</span>
              <span className="text-sm text-secondary">Choose what to send on a quiet day.</span>
            </div>
            <Dropdown label="When nothing needs your attention" value={p.when_empty} options={emptyOptions} onChange={when_empty => edit({ ...p, when_empty })} />
          </div>
        </div>
      </div>

      <div className="flex flex-col gap-2">
        <h2 className="text-sm font-medium text-primary">What to include</h2>
        <div className="rounded-xl border border-primary">
          {sourceEntries.map(([id, label], i) => {
            const server = id === 'calendar' ? 'google-calendar' : id === 'gmail' ? id : ''
            const disconnected = !!server && !connected.has(server)
            const calendarLocked = id === 'calendar' && disconnected
            return (
              <div key={id}>
                <div className="flex items-center justify-between gap-4 px-3 py-2">
                  <div className="flex flex-col gap-1">
                    <span className="text-sm font-medium text-primary">{label}</span>
                    {calendarLocked && <span className="text-sm text-secondary">Connect Google Calendar in Integrations to include it.</span>}
                    {server === 'gmail' && disconnected && (
                      <button
                        type="button"
                        onClick={() => connect(server)}
                        className="w-fit cursor-pointer rounded-full border border-secondary px-2.5 py-0.5 text-xs font-medium text-primary transition-colors hover:bg-hover-primary"
                      >
                        Connect
                      </button>
                    )}
                  </div>
                  <Toggle checked={p.sources?.includes(id) ?? false} onChange={() => edit({ ...p, sources: toggle(p.sources, id) })} label={label} disabled={calendarLocked} />
                </div>
                {i < sourceEntries.length - 1 && <div className="mx-3 border-b border-primary" />}
              </div>
            )
          })}
        </div>
      </div>

      <div className="flex flex-col gap-2">
        <h2 className="text-sm font-medium text-primary">Delivery</h2>
        <div className="rounded-xl border border-primary">
          <div className="flex items-center justify-between gap-4 px-3 py-2">
            <div className="flex flex-col gap-1">
              <span className="text-sm font-medium text-primary">In chat</span>
              <span className="text-sm text-secondary">Your briefing arrives as a chat message.</span>
            </div>
            <span className="inline-flex shrink-0 items-center rounded-full border border-secondary bg-secondary px-2.5 py-0.5 text-xs font-medium text-primary">Active</span>
          </div>
          <div className="mx-3 border-b border-primary" />
          <div className="flex items-center justify-between gap-4 px-3 py-2">
            <div className="flex flex-col gap-1">
              <span className="text-sm font-medium text-secondary">Email and Phone</span>
              <span className="text-sm text-secondary">Coming soon</span>
            </div>
          </div>
        </div>
      </div>

      {save.error && <p role="alert" className="text-sm text-danger">Could not save these settings. Try again.</p>}
    </div>
  )
}

export default function BriefingSettings({ tenant, connect }: { tenant: string; connect: (id: string) => void }) {
  const settings = useBriefingSettings(tenant)
  return (
    <div className="flex min-h-0 flex-1 flex-col overflow-y-auto bg-primary">
      {settings.data && <Form key={tenant} data={settings.data} tenant={tenant} connect={connect} />}
      {settings.error && <p role="alert" className="p-6 text-sm text-danger">{String(settings.error)}</p>}
    </div>
  )
}
