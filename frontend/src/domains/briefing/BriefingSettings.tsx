import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { briefings, type Preferences, type SettingsView } from './api'
import { useBriefingSettings } from './hooks'
import { button } from './BriefingCard'

const days = ['mon','tue','wed','thu','fri','sat','sun']
const sources = { responsibilities: 'Responsibilities', calendar: 'Calendar', gmail: 'Important emails', activity: 'Argus activity', suggestions: 'Suggestions' }
function toggle(xs: string[] | null, x: string) { return xs?.includes(x) ? xs.filter(i => i !== x) : [...(xs ?? []), x] }
function Form({ data, connect, tenant }: { data: SettingsView; connect: (id: string) => void; tenant: string }) {
  const [p, edit] = useState<Preferences>(data.preferences)
  const qc = useQueryClient()
  const save = useMutation({ mutationFn: () => Promise.resolve(briefings.SaveSettings(p)), onSuccess: () => qc.invalidateQueries({ queryKey: ['briefing', tenant] }) })
  return <form className="max-w-xl space-y-5 p-6" onSubmit={e => { e.preventDefault(); save.mutate() }}><h1 className="text-xl font-medium">Daily briefing</h1>
    <label className="block"><input type="checkbox" checked={p.enabled} onChange={e => edit({ ...p, enabled: e.target.checked })} /> Morning briefing in chat</label>
    <label className="block">Local time <input className={button} type="time" required value={p.time} onChange={e => edit({ ...p, time: e.target.value })} /> · {data.timezone}</label>
    <fieldset><legend>Days</legend><div className="mt-1 flex flex-wrap gap-1">{days.map(d => <button type="button" key={d} aria-pressed={p.days?.includes(d) ?? false} className={`${button} capitalize ${p.days?.includes(d) ? 'bg-accent text-accent-foreground' : ''}`} onClick={() => edit({ ...p, days: toggle(p.days,d) })}>{d}</button>)}</div></fieldset>
    <fieldset><legend>What to include</legend>{Object.entries(sources).map(([id,label]) => { const server = id === 'calendar' ? 'google-calendar' : id === 'gmail' ? id : ''; return <div key={id} className="mt-1 flex items-center gap-3"><label><input type="checkbox" checked={p.sources?.includes(id) ?? false} onChange={() => edit({ ...p, sources: toggle(p.sources,id) })} /> {label}</label>{server && !data.connected?.includes(server) && <button type="button" className="text-sm underline" onClick={() => connect(server)}>Connect</button>}</div> })}</fieldset>
    <label className="block">When nothing needs your attention <select className={button} value={p.when_empty} onChange={e => edit({ ...p, when_empty:e.target.value })}><option value="skip">Skip</option><option value="nothing_urgent">Nothing urgent today</option></select></label>
    <fieldset><legend>Delivery</legend><label><input type="radio" checked readOnly /> In chat</label> · <span className="text-secondary">Email and Phone — coming soon</span></fieldset>
    <button className={button} disabled={save.isPending}>Save settings</button>
    {data.next_at > 0 && <p className="text-sm">Next briefing: {new Date(data.next_at).toLocaleString(undefined, { timeZone: data.timezone === 'Local' ? undefined : data.timezone })}</p>}
    {save.error && <p role="alert">{String(save.error)}</p>}{save.isSuccess && <p role="status">Settings saved.</p>}
  </form>
}
export default function BriefingSettings({ tenant, connect }: { tenant: string; connect: (id: string) => void }) {
  const settings = useBriefingSettings(tenant)
  return <div className="min-h-0 flex-1 overflow-y-auto">{settings.data && <Form key={tenant} data={settings.data} tenant={tenant} connect={connect} />}{settings.error && <p role="alert">{String(settings.error)}</p>}</div>
}
